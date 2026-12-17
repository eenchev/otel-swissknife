package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

type readyBody struct {
	Ready  bool   `json:"ready"`
	Reason string `json:"reason"`
}

func probe(t *testing.T, url string) (int, readyBody) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var b readyBody
	if res.Header.Get("Content-Type") == "application/json" {
		if err := json.NewDecoder(res.Body).Decode(&b); err != nil {
			t.Fatal(err)
		}
	}
	return res.StatusCode, b
}

func TestHealthEndpoints(t *testing.T) {
	fwd, err := forwarder.NewManager("primary", nil)
	if err != nil {
		t.Fatal(err)
	}
	p := pipeline.New(stats.NewRegistry(), capture.NewManager(10, ""), fwd, 10, 1)
	r := receiver.New(p)
	if err := r.Apply(receiver.GRPC, config.Listener{Listen: "127.0.0.1:0"}); err != nil {
		t.Fatal(err)
	}
	// HTTP receiver disabled: not required for readiness.
	if err := r.Apply(receiver.HTTP, config.Listener{Disabled: true}); err != nil {
		t.Fatal(err)
	}
	srv := &api.Server{P: p, Receivers: r, Config: config.Default()}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		r.Close(context.Background())
		p.Close()
		fwd.Close()
	})

	for _, path := range []string{"/livez"} {
		if code, _ := probe(t, ts.URL+path); code != http.StatusOK {
			t.Fatalf("%s = %d, want 200", path, code)
		}
	}
	if code, b := probe(t, ts.URL+"/readyz"); code != http.StatusOK || !b.Ready {
		t.Fatalf("/readyz = %d %+v, want 200 ready", code, b)
	}

	// An enabled receiver that cannot bind makes the process not ready.
	busy := r.Status()[0].Address
	if err := r.Apply(receiver.HTTP, config.Listener{Listen: busy}); err == nil {
		t.Fatal("binding a busy address succeeded")
	}
	if code, b := probe(t, ts.URL+"/readyz"); code != http.StatusServiceUnavailable || b.Reason == "" {
		t.Fatalf("/readyz with a failed receiver = %d %+v, want 503 with a reason", code, b)
	}
	if err := r.Apply(receiver.HTTP, config.Listener{Disabled: true}); err != nil {
		t.Fatal(err)
	}

	// Draining: not ready, still live.
	srv.SetDraining()
	if code, b := probe(t, ts.URL+"/readyz"); code != http.StatusServiceUnavailable || b.Reason != "shutting down" {
		t.Fatalf("/readyz while draining = %d %+v, want 503 shutting down", code, b)
	}
	if code, _ := probe(t, ts.URL+"/livez"); code != http.StatusOK {
		t.Fatalf("/livez while draining = %d, want 200", code)
	}
}

// TestUnknownPath checks that a path that is not a UI file or a route is a
// 404: a probe on a wrong path must fail.
func TestUnknownPath(t *testing.T) {
	ui := fstest.MapFS{"index.html": {Data: []byte("<html></html>")}, "logo.svg": {Data: []byte("<svg/>")}}
	ts := httptest.NewServer((&api.Server{Config: config.Default(), UI: ui}).Handler())
	t.Cleanup(ts.Close)
	for path, want := range map[string]int{"/": http.StatusOK, "/logo.svg": http.StatusOK, "/healthz": http.StatusNotFound} {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, ts.URL+path, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%s: %d, want %d", path, resp.StatusCode, want)
		}
	}
}
