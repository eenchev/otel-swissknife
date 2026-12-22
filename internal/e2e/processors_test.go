package e2e

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
	"github.com/eenchev/otel-swissknife/internal/transform"
)

var dropSelect = config.Processor{
	Name: "drop-select", Type: "filter", Signal: "traces", Conditions: []string{`span.name == "SELECT"`},
}

// A filter set from the API drops items before forwarding; stats and
// captures still see the request as received.
func TestProcessorsForward(t *testing.T) {
	backend, jsonBackend := start(t, "async"), start(t, "async")
	asJSON := httpDest("json", "http://"+jsonBackend.httpAddr)
	asJSON.Protocol = "http/json"
	proxy := start(t, "primary", grpcDest("main", backend.grpcAddr), asJSON)
	base := proxy.api.URL + "/api/v1/processors"
	tag := config.Processor{
		Name: "tag", Type: "transform", Signal: "traces", Statements: []string{`set(span.attributes["env"], "dev")`},
	}
	if code, out := putJSON(t, base, map[string]any{"processors": []config.Processor{dropSelect, tag}}); code != 200 {
		t.Fatalf("set: %d %s", code, out)
	}
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "backend got the kept span", func() bool { return backend.p.Stats.Get(model.Traces).Summary().Items == 1 })
	// A JSON destination gets the result decoded from the chain's bytes.
	eventually(t, "JSON backend got the kept span", func() bool {
		return jsonBackend.p.Stats.Get(model.Traces).Summary().Items == 1
	})
	eventually(t, "proxy counted both", func() bool { return proxy.p.Stats.Get(model.Traces).Summary().Items == 2 })
	if got := tailOf(t, backend.p.Captures, model.Traces).Find(captureAll()).Items[0]; got.Name != "GET /pay" ||
		got.Item()["attributes"].(map[string]any)["env"] != "dev" {
		t.Errorf("backend item %+v", got.Item())
	}
	var reqs struct{ Requests []*flow.Request }
	getJSON(t, proxy.api.URL+"/api/v1/requests/traces", &reqs)
	if f := reqs.Requests[0].Forwarded; f == nil || *f != 1 {
		t.Errorf("forwarded %v", f)
	}
	var st struct{ Processors []transform.StepStatus }
	getJSON(t, base, &st)
	if len(st.Processors) != 2 || st.Processors[0].Dropped != 1 {
		t.Errorf("status %+v", st.Processors)
	}
	if code, out := putJSON(t, base, map[string]any{"processors": []config.Processor{{Type: "filter", Signal: "traces"}}}); code != 400 ||
		!strings.Contains(string(out), "needs conditions") {
		t.Errorf("bad step: %d %s", code, out)
	}
}

// The preview runs a draft chain on captured items without changing the
// live chain.
func TestProcessorsPreview(t *testing.T) {
	proxy := start(t, "async")
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "tail", func() bool { return len(tailOf(t, proxy.p.Captures, model.Traces).Find(captureAll()).Items) == 2 })
	code, out := postJSON(t, proxy.api.URL+"/api/v1/processors/preview", map[string]any{
		"signal": "traces", "processors": []config.Processor{dropSelect, {
			Type: "transform", Signal: "traces", Statements: []string{`set(span.name, "renamed")`},
		}},
	})
	var res struct {
		Items []struct {
			Before  map[string]any `json:"before"`
			After   map[string]any `json:"after"`
			Dropped bool           `json:"dropped"`
		}
	}
	if err := json.Unmarshal(out, &res); code != 200 || err != nil || len(res.Items) != 2 {
		t.Fatalf("preview %d %s", code, out)
	}
	dropped, renamed := 0, 0
	for _, it := range res.Items {
		if it.Dropped {
			dropped++
		} else if it.After["item"].(map[string]any)["name"] == "renamed" {
			renamed++
		}
	}
	if dropped != 1 || renamed != 1 || proxy.p.Processors().Active(model.Traces) {
		t.Errorf("dropped %d renamed %d, %s", dropped, renamed, out)
	}
}

// Processors are loaded from and saved to the config file.
func TestProcessorsConfigFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "osk.yaml")
	src := "processors:\n  - name: drop-select\n    type: filter\n    signal: traces\n" +
		"    conditions: ['span.name == \"SELECT\"']\n"
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	n := start(t, "async")
	if err := n.p.SetProcessors(cfg.Processors); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer((&api.Server{Core: &app.Core{
		P: n.p, Receivers: n.recv, Config: cfg, Composer: &compose.Sender{P: n.p},
		File: config.NewFile(path),
	}}).Handler())
	t.Cleanup(srv.Close)
	tag := config.Processor{Name: "tag", Type: "transform", Signal: "logs", Statements: []string{`set(log.severity_text, "X")`}}
	body := map[string]any{"processors": append(cfg.Processors, tag)}
	if code, out := putJSON(t, srv.URL+"/api/v1/processors", body); code != http.StatusOK {
		t.Fatalf("set: %d %s", code, out)
	}
	if code, out := postJSON(t, srv.URL+"/api/v1/config/save", map[string]any{}); code != http.StatusOK {
		t.Fatalf("save: %d %s", code, out)
	}
	saved, _ := os.ReadFile(path)
	again, err := config.Load(path)
	if err != nil || len(again.Processors) != 2 || again.Processors[1].Statements[0] != `set(log.severity_text, "X")` {
		t.Errorf("saved file:\n%s\n%v", saved, err)
	}
}

func captureAll() capture.Query { return capture.Query{Limit: 100} }

// The Composer runs its own steps on a direct send; the live chain is
// not used.
func TestComposeCustomSteps(t *testing.T) {
	backend := start(t, "async")
	proxy := start(t, "primary", grpcDest("main", backend.grpcAddr))
	raw, err := otlpjson.Marshal(sampleTraces())
	if err != nil {
		t.Fatal(err)
	}
	tag := config.Processor{
		Name: "tag", Type: "transform", Signal: "traces", Statements: []string{`set(span.attributes["env"], "dev")`},
	}
	send := func(route string, steps ...config.Processor) (int, []byte) {
		return postJSON(t, proxy.api.URL+"/api/v1/compose/send", compose.SendRequest{
			Signal: model.Traces, OTLP: string(raw), Route: route, Target: compose.Target{Destination: "main"},
			Processors: steps,
		})
	}
	code, out := send("direct", dropSelect, tag)
	var res compose.Result
	_ = json.Unmarshal(out, &res)
	if code != 200 || res.ItemsIn != 2 || res.Items != 1 || len(res.Steps) != 2 || res.Steps[0].Dropped != 1 ||
		!strings.Contains(res.Body, `"env"`) || res.Attempts[0].State != flow.StateOK {
		t.Fatalf("send: %d %s", code, out)
	}
	eventually(t, "backend got the kept span", func() bool { return backend.p.Stats.Get(model.Traces).Summary().Items == 1 })
	// A chain that drops every item sends nothing.
	dropAll := config.Processor{Type: "filter", Signal: "traces", Conditions: []string{"1 == 1"}}
	code, out = send("direct", dropAll)
	res = compose.Result{}
	_ = json.Unmarshal(out, &res)
	if code != 200 || res.ItemsIn != 2 || res.Attempts[0].State != flow.StateDropped {
		t.Errorf("drop all: %d %s", code, out)
	}
	if code, out := send("proxy", tag); code != 400 || !strings.Contains(string(out), "direct") {
		t.Errorf("proxy route with steps: %d %s", code, out)
	}
	if code, _ := send("direct", config.Processor{Type: "filter", Signal: "traces"}); code != 400 {
		t.Errorf("bad step accepted: %d", code)
	}
	if n := backend.p.Stats.Get(model.Traces).Summary().Items; n != 1 {
		t.Errorf("backend items %d", n)
	}
}

// The status filter of the request records keeps the newest limit records
// with that status.
func TestRequestsStatusLimit(t *testing.T) {
	proxy := start(t, "async")
	for range 3 {
		if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
			t.Fatal(err)
		}
	}
	base := proxy.api.URL + "/api/v1/requests/traces"
	var reqs struct{ Requests []*flow.Request }
	// No destinations: the records have no answers ("none").
	eventually(t, "3 records", func() bool {
		getJSON(t, base+"?status=none", &reqs)
		return len(reqs.Requests) == 3
	})
	getJSON(t, base+"?status=none&limit=2", &reqs)
	if len(reqs.Requests) != 2 || reqs.Requests[0].ID < reqs.Requests[1].ID {
		t.Errorf("none, limit 2: %d", len(reqs.Requests))
	}
	getJSON(t, base+"?status=error&limit=2", &reqs)
	if len(reqs.Requests) != 0 {
		t.Errorf("error: %d", len(reqs.Requests))
	}
}
