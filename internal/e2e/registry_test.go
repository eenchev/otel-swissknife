package e2e

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/contract"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/semconv"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// The proxy's Weaver registry comes from contracts.registries, also on a
// config reload; API contracts use it and cannot name a path.
func TestContractRegistry(t *testing.T) {
	reg, err := filepath.Abs("../semconv/testdata/registry")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "osk.yaml")
	src := "receivers:\n  grpc: {listen: 127.0.0.1:0}\n  http: {listen: 127.0.0.1:0}\n"
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	n := start(t, cfg.ResponseMode)
	srv := httptest.NewServer((&api.Server{Core: &app.Core{
		P: n.p, Receivers: n.recv, Config: cfg, Composer: &compose.Sender{P: n.p},
		File: config.NewFile(path), Registry: &semconv.Store{},
	}}).Handler())
	t.Cleanup(srv.Close)
	base := srv.URL + "/api/v1"

	tail := tailOf(t, n.p.Captures, model.Traces)
	exportTraces(t, n.grpcAddr, testutil.Traces("shop",
		testutil.Span(1, 1, 0, "GET /a", tracepb.Span_SPAN_KIND_SERVER, 3, false, testutil.Int("shop.old_items", 2))))
	eventually(t, "1 span in the tail", func() bool { return tail.Info().Buffered == 1 })

	const rule = `rules: [{name: semconv, signal: traces, registry: {}}]`
	check := func(c string) (int, []byte) {
		return postJSON(t, base+"/contracts/check", map[string]any{"contract": c, "capture": "tail-traces"})
	}
	if code, out := check(rule); code != http.StatusBadRequest || !strings.Contains(string(out), "contracts.registries") {
		t.Fatalf("no registry: %d %s", code, out)
	}
	if code, out := check(`rules: [{signal: traces, registry: {path: /etc}}]`); code != http.StatusBadRequest ||
		!strings.Contains(string(out), "not allowed") {
		t.Fatalf("path: %d %s", code, out)
	}
	if err := os.WriteFile(path, []byte(src+"contracts:\n  registries: ["+reg+"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := postJSON(t, base+"/config/reload", map[string]any{}); code != http.StatusOK {
		t.Fatalf("reload: %d %s", code, out)
	}
	var info semconv.Info
	getJSON(t, base+"/contracts/registry", &info)
	if !info.Loaded || info.Summary.Metrics != 2 {
		t.Fatalf("registry %+v", info)
	}
	code, out := check(rule)
	var res contract.Result
	if code != http.StatusOK || json.Unmarshal(out, &res) != nil {
		t.Fatalf("check: %d %s", code, out)
	}
	if p := res.Rules[0].Problems; len(p) != 1 || p[0].Check != semconv.CheckDeprecated {
		t.Errorf("problems %+v", p)
	}
}
