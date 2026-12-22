package leader

import (
	"context"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPodLabel(t *testing.T) {
	type call struct{ method, path, auth, kind, body string }
	calls := make(chan call, 10)
	refuse := make(chan struct{}, 1)
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-refuse:
			http.Error(w, "no right to patch", http.StatusForbidden)
			return
		default:
		}
		body, _ := io.ReadAll(r.Body)
		calls <- call{r.Method, r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Content-Type"), string(body)}
	}))
	defer api.Close()

	dir := t.TempDir()
	write := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	if _, err := NewPodLabel("example.com/leader", dir); err == nil {
		t.Error("a label outside Kubernetes")
	}
	host, port, _ := net.SplitHostPort(api.Listener.Addr().String())
	t.Setenv("KUBERNETES_SERVICE_HOST", host)
	t.Setenv("KUBERNETES_SERVICE_PORT", port)
	t.Setenv("POD_NAME", "main-1")
	for name, data := range map[string][]byte{
		"namespace": []byte("obs\n"),
		"ca.crt":    pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.Certificate().Raw}),
	} {
		if _, err := NewPodLabel("example.com/leader", dir); err == nil {
			t.Errorf("a label without %s", name)
		}
		write(name, data)
	}
	p, err := NewPodLabel("example.com/leader", dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	write("token", []byte("t1\n"))
	go p.Run(ctx)
	next := func(want string, limit time.Duration) {
		t.Helper()
		select {
		case c := <-calls:
			if c.method != http.MethodPatch || c.path != "/api/v1/namespaces/obs/pods/main-1" ||
				c.auth != "Bearer t1" || c.kind != "application/merge-patch+json" || c.body != want {
				t.Errorf("call: %+v", c)
			}
		case <-time.After(limit):
			t.Fatalf("no call with %s", want)
		}
	}
	p.Set(true)
	next(`{"metadata":{"labels":{"example.com/leader":"true"}}}`, 5*time.Second)
	refuse <- struct{}{} // then it tries again
	p.Set(false)
	next(`{"metadata":{"labels":{"example.com/leader":null}}}`, 3*labelRetry)

	(*PodLabel)(nil).Set(true) // no pod label: nothing to do
}
