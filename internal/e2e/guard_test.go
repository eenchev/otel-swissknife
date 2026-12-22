package e2e

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/confval"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

const themeScript = "\n      document.documentElement.dataset.theme = 'dark';\n    "

func guarded(t *testing.T, allowed ...string) *httptest.Server {
	t.Helper()
	fwd, err := forwarder.NewManager("primary", nil)
	if err != nil {
		t.Fatal(err)
	}
	p := pipeline.New(stats.NewRegistry(), capture.NewManager(10, ""), fwd, 10, 1)
	ui := fstest.MapFS{"index.html": {Data: []byte("<html><script>" + themeScript + "</script></html>")}}
	srv := &api.Server{Core: &app.Core{P: p, Config: config.Default()}, UI: ui}
	ts := httptest.NewServer(api.Protect(srv.Handler(), ui, allowed))
	t.Cleanup(func() { ts.Close(); p.Close(); fwd.Close() })
	return ts
}

func send(t *testing.T, method, url string, set func(*http.Request)) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	if set != nil {
		set(req)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	return res
}

func TestGuardDNSRebinding(t *testing.T) {
	ts := guarded(t)
	for host, want := range map[string]int{
		"evil.example": http.StatusForbidden, "evil.example:8080": http.StatusForbidden,
		"10.0.0.1:8080": http.StatusForbidden, "localhost:8080": http.StatusOK,
		"app.localhost": http.StatusOK, "[::1]:8080": http.StatusOK, "": http.StatusOK,
	} {
		res := send(t, http.MethodGet, ts.URL+"/", func(r *http.Request) {
			if host != "" {
				r.Host = host
			}
		})
		if res.StatusCode != want {
			t.Errorf("Host %q: %d, want %d", host, res.StatusCode, want)
		}
	}
}

// ui.allowed_hosts: on a listener that is not loopback, only these names
// (and IP addresses) are accepted.
func TestGuardAllowedHosts(t *testing.T) {
	ts := guarded(t, "osk.example.com")
	// httptest listens on 127.0.0.1: loopback names pass, others do not.
	for host, want := range map[string]int{"localhost": http.StatusOK, "osk.example.com": http.StatusForbidden} {
		res := send(t, http.MethodGet, ts.URL+"/", func(r *http.Request) { r.Host = host })
		if res.StatusCode != want {
			t.Errorf("Host %q: %d, want %d", host, res.StatusCode, want)
		}
	}
	if err := confval.ValidateHosts("ui.allowed_hosts", []string{"osk.example.com:8080"}); err == nil {
		t.Error("a port in allowed_hosts is accepted")
	}
}

func TestGuardCrossSite(t *testing.T) {
	ts := guarded(t)
	url := ts.URL + "/api/v1/stats/traces/reset"
	cases := []struct {
		name string
		set  func(*http.Request)
		want int
	}{
		{"curl", nil, http.StatusOK},
		{"same origin", func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			r.Header.Set("Origin", ts.URL)
		}, http.StatusOK},
		{"other site", func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Site", "cross-site")
			r.Header.Set("Origin", "https://evil.example")
		}, http.StatusForbidden},
		{"other origin, old browser", func(r *http.Request) {
			r.Header.Set("Origin", "https://evil.example")
		}, http.StatusForbidden},
	}
	for _, c := range cases {
		if res := send(t, http.MethodPost, url, c.set); res.StatusCode != c.want {
			t.Errorf("%s: %d, want %d", c.name, res.StatusCode, c.want)
		}
	}
	// A cross-site GET only reads, and the browser does not show the answer.
	res := send(t, http.MethodGet, ts.URL+"/api/v1/captures", cases[2].set)
	if res.StatusCode != http.StatusOK {
		t.Errorf("cross-site GET: %d", res.StatusCode)
	}
}

func TestGuardHeaders(t *testing.T) {
	ts := guarded(t)
	res := send(t, http.MethodGet, ts.URL+"/", nil)
	sum := sha256.Sum256([]byte(themeScript))
	csp := res.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self' 'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'") ||
		!strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("CSP: %s", csp)
	}
	for k, v := range map[string]string{"X-Frame-Options": "DENY", "X-Content-Type-Options": "nosniff"} {
		if res.Header.Get(k) != v {
			t.Errorf("%s: %q", k, res.Header.Get(k))
		}
	}
}

// A request that arrives while the proxy shuts down must not panic.
func TestHandleAfterClose(t *testing.T) {
	fwd, err := forwarder.NewManager("primary", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer fwd.Close()
	p := pipeline.New(stats.NewRegistry(), capture.NewManager(10, ""), fwd, 10, 1)
	p.Close()
	p.Close()
	msg := sampleTraces()
	raw, err := proto.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	p.Handle(model.Traces, msg, raw, pipeline.Meta{Transport: "test"})
}
