package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/semconv"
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
	srv := &api.Server{Core: &app.Core{P: p, Receivers: r, Config: config.Default()}}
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
	ts := httptest.NewServer((&api.Server{Core: &app.Core{Config: config.Default()}, UI: ui}).Handler())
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

// The headless roles serve only the health endpoints and the metrics.
func TestOpsHandler(t *testing.T) {
	fwd, err := forwarder.NewManager("primary", nil)
	if err != nil {
		t.Fatal(err)
	}
	p := pipeline.New(stats.NewRegistry(), capture.NewManager(10, ""), fwd, 10, 1)
	t.Cleanup(func() { p.Close(); fwd.Close() })
	cfg := config.DefaultFor(config.RoleIngestor)
	srv := &api.Server{Core: &app.Core{P: p, Receivers: receiver.New(p), Config: cfg}}
	ts := httptest.NewServer(srv.OpsHandler("/metrics"))
	t.Cleanup(ts.Close)
	for path, want := range map[string]int{
		"/livez": http.StatusOK, "/readyz": http.StatusOK, "/metrics": http.StatusOK,
		"/api/v1/stats/overview": http.StatusNotFound, "/": http.StatusNotFound,
	} {
		if code, _ := probe(t, ts.URL+path); code != want {
			t.Errorf("%s: %d, want %d", path, code, want)
		}
	}
	res, err := http.Get(ts.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(body), `otel_swissknife_role{role="ingestor"} 1`) {
		t.Errorf("no role metric in %.300s", body)
	}
	off := httptest.NewServer(srv.OpsHandler(""))
	t.Cleanup(off.Close)
	if code, _ := probe(t, off.URL+"/metrics"); code != http.StatusNotFound {
		t.Errorf("metrics off: %d", code)
	}
}

// A reload cannot change the role; the --role flag stays over the file.
func TestReloadKeepsRole(t *testing.T) {
	fwd, err := forwarder.NewManager("primary", nil)
	if err != nil {
		t.Fatal(err)
	}
	p := pipeline.New(stats.NewRegistry(), capture.NewManager(10, ""), fwd, 10, 1)
	r := receiver.New(p)
	t.Cleanup(func() { r.Close(context.Background()); p.Close(); fwd.Close() })
	path := filepath.Join(t.TempDir(), "config.yaml")
	write := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("receivers: {grpc: {listen: ''}, http: {listen: ''}}\n")
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	file := config.NewFile(path)
	srv := &api.Server{Core: &app.Core{P: p, Receivers: r, Config: cfg, File: file, Registry: &semconv.Store{}}}
	srv.Handler() // sets the defaults
	if err := srv.Reload(); err != nil {
		t.Fatalf("same role: %v", err)
	}
	write("runtime: {role: main}\nshared_storage: {type: file, dir: /tmp/x}\n")
	if err := srv.Reload(); err == nil || !strings.Contains(err.Error(), "restart") {
		t.Errorf("role change: %v", err)
	}
	// With --role main, the file of a main is fine, also without
	// runtime.role.
	write("shared_storage: {type: file, dir: /tmp/x}\n")
	main, err := config.LoadWith(path, config.Flags{Role: config.RoleMain})
	if err != nil || main.Runtime.Role != config.RoleMain {
		t.Fatalf("--role main: %v", err)
	}
	file.SetFlags(config.Flags{Role: config.RoleMain})
	srv.Config = main
	if err := srv.Reload(); err != nil {
		t.Errorf("reload with --role: %v", err)
	}
}
