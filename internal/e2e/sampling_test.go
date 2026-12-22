package e2e

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/mcpserver"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
)

// localReceivers keeps a reload of the test file off the default ports.
const localReceivers = "receivers:\n  grpc: {listen: \"127.0.0.1:0\"}\n  http: {listen: \"127.0.0.1:0\"}\n"

func backendSpans(n *node) uint64 { return n.p.Stats.Get(model.Traces).Summary().Items }

// Head sampling drops traces before forwarding; tail sampling holds them
// for the decision wait and forwards the kept ones as a new request.
func TestSamplingForward(t *testing.T) {
	backend := start(t, "async")
	proxy := start(t, "primary", grpcDest("main", backend.grpcAddr))
	url := proxy.api.URL + "/api/v1/sampling"
	if code, out := putJSON(t, url, map[string]any{"head": map[string]any{"sampling_percentage": 0}}); code != http.StatusOK {
		t.Fatalf("head: %d %s", code, out)
	}
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the proxy counts the spans", func() bool {
		return proxy.p.Stats.Get(model.Traces).Summary().Items == 2
	})
	if n := backendSpans(backend); n != 0 {
		t.Errorf("head 0%% forwarded %d spans", n)
	}

	body := map[string]any{"tail": map[string]any{"decision_wait": "50ms", "policies_yaml": errorPolicy}}
	if code, out := putJSON(t, url, body); code != http.StatusOK {
		t.Fatalf("tail: %d %s", code, out)
	}
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the kept trace at the backend", func() bool { return backendSpans(backend) == 2 })
	var got struct {
		Tail struct {
			PoliciesYAML string `json:"policies_yaml"`
		} `json:"tail"`
		Stats struct {
			TailKeptTraces int `json:"tail_kept_traces"`
		} `json:"stats"`
	}
	getJSON(t, url, &got)
	if got.Stats.TailKeptTraces != 1 || !strings.Contains(got.Tail.PoliciesYAML, "status_code") {
		t.Errorf("sampling %+v", got)
	}
	if reqs := get(t, proxy.api.URL+"/api/v1/requests/traces"); !strings.Contains(reqs, pipeline.TransportTailSampling) {
		t.Errorf("no tail_sampling request in %s", reqs)
	}
	bad := map[string]any{"tail": map[string]any{"policies_yaml": "- {name: r, type: rate_limiting}"}}
	if code, _ := putJSON(t, url, bad); code != http.StatusBadRequest {
		t.Errorf("rate_limiting: %d", code)
	}
	if code, _ := putJSON(t, url, map[string]any{}); code != http.StatusOK || proxy.p.Sampler().Active() {
		t.Error("an empty body must turn sampling off")
	}
}

// Sampling set in the UI is saved to the file; a reload reads it back.
func TestSamplingSaveReloadAndMCP(t *testing.T) {
	path := filepath.Join(t.TempDir(), "osk.yaml")
	if err := os.WriteFile(path, []byte(localReceivers+"sampling:\n  head: {sampling_percentage: 50}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	n := start(t, "async")
	if err := n.p.SetSampling(cfg.Sampling); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer((&api.Server{Core: &app.Core{
		P: n.p, Receivers: n.recv, Config: cfg, Composer: &compose.Sender{P: n.p},
		File: config.NewFile(path),
	}}).Handler())
	t.Cleanup(srv.Close)

	hs, _ := mcpServer(t, func(c *mcpserver.Config) { c.Proxy.URL = srv.URL })
	cs := mcpSession(t, hs.URL)
	body := map[string]any{"tail": map[string]any{"policies_yaml": errorPolicy}}
	if out, isErr := callText(t, cs, "set_sampling", map[string]any{"body": body}); isErr {
		t.Fatalf("set_sampling: %s", out)
	}
	if out, isErr := callText(t, cs, "get_sampling", nil); isErr || !strings.Contains(out, "errors") {
		t.Errorf("get_sampling: %v %s", isErr, out)
	}
	if code, out := postJSON(t, srv.URL+"/api/v1/config/save", map[string]any{}); code != http.StatusOK {
		t.Fatalf("save: %d %s", code, out)
	}
	saved, _ := os.ReadFile(path)
	again, err := config.Load(path)
	if err != nil || again.Sampling.Head != nil || again.Sampling.Tail == nil || len(again.Sampling.Tail.Policies) != 1 {
		t.Fatalf("saved file:\n%s\n%v", saved, err)
	}
	if err := os.WriteFile(path, []byte(localReceivers+"sampling:\n  head: {sampling_percentage: 5}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := postJSON(t, srv.URL+"/api/v1/config/reload", map[string]any{}); code != http.StatusOK {
		t.Fatalf("reload: %d %s", code, out)
	}
	c := n.p.Sampler().Config()
	if c.Tail != nil || c.Head == nil || c.Head.SamplingPercentage != 5 {
		t.Errorf("after reload %+v", c)
	}
}
