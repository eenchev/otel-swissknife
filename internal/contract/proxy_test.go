package contract

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/bundle"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/model"
	tu "github.com/eenchev/otel-swissknife/internal/testutil"
)

// An https proxy with mTLS and basic auth, as ui.tls.client_ca_file and
// ui.auth.basic set it up.
func TestMainProxyMTLS(t *testing.T) {
	certs := tu.NewCerts(t)
	m := capture.NewManager(10, "")
	model.Walk(tu.Traces("checkout", server("GET")), func(v *model.View) { m.Offer(v, nil) })
	sess, _ := m.Session(capture.TailID(model.Traces))
	b, err := bundle.Make(sess, bundle.Options{})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, pw, _ := r.BasicAuth(); u != "ci" || pw != "s3cret" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		if err := json.NewEncoder(w).Encode(b); err != nil {
			t.Error(err)
		}
	}))
	pem, _ := os.ReadFile(certs.CA)
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	cert, err := tls.LoadX509KeyPair(certs.ServerCert, certs.ServerKey)
	if err != nil {
		t.Fatal(err)
	}
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert}
	srv.StartTLS()
	defer srv.Close()

	pwFile := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(pwFile, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := example + "checkout.yaml"
	base := []string{"check", "-contract", c, "-proxy", srv.URL, "-capture", "tail-traces", "-ca-file", certs.CA}
	mtls := append(append([]string{}, base...), "-cert-file", certs.ClientCert, "-key-file", certs.ClientKey)

	code, out, errs := run(t, "", append(mtls, "-username", "ci", "-password-file", pwFile)...)
	if code != ExitFail || !strings.Contains(out, "capture tail-traces") {
		t.Fatalf("mTLS + password file: %d\n%s%s", code, out, errs)
	}
	t.Setenv(PasswordEnv, "s3cret")
	if code, _, errs := run(t, "", append(mtls, "-username", "ci")...); code != ExitFail {
		t.Errorf("mTLS + env password: %d %s", code, errs)
	}
	if code, _, errs := run(t, "", append(base, "-username", "ci")...); code != ExitUsage || !strings.Contains(errs, "certificate") {
		t.Errorf("no client certificate: %d %s", code, errs)
	}
	t.Setenv(PasswordEnv, "wrong")
	if code, _, errs := run(t, "", append(mtls, "-username", "ci")...); code != ExitUsage || !strings.Contains(errs, "401") {
		t.Errorf("wrong password: %d %s", code, errs)
	}
}

func TestProxyFlagErrors(t *testing.T) {
	c := example + "checkout.yaml"
	in := example + "fixtures/traces.json"
	p := []string{"-proxy", "https://127.0.0.1:1", "-capture", "tail-traces"}
	for _, args := range [][]string{
		{"-username", "ci", in},
		{"-ca-file", "x", in},
		append([]string{"-cert-file", "x"}, p...),
		append([]string{"-password-file", "x"}, p...),
		append([]string{"-username", "ci", "-password-file", "/nope"}, p...),
		append([]string{"-ca-file", "/nope"}, p...),
	} {
		if code, _, _ := run(t, "", append([]string{"check", "-contract", c}, args...)...); code != ExitUsage {
			t.Errorf("%v: exit %d", args, code)
		}
	}
	os.Unsetenv(PasswordEnv)
	if code, _, errs := run(t, "", append([]string{"check", "-contract", c, "-username", "ci"}, p...)...); code != ExitUsage ||
		!strings.Contains(errs, PasswordEnv) {
		t.Errorf("no password: %d %s", code, errs)
	}
}
