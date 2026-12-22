package parity

import (
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// scenario is one user story. run returns what the user sees, without the
// values that change from run to run (times, ids, ports).
type scenario struct {
	name string
	run  func(*deployment) any
}

type m = map[string]any

var scenarios = []scenario{
	{"capture", captureStory},
	{"composer-proxy", composerProxy},
	{"destination-disable", destinationDisable},
	{"errors", errorAnswers},
	{"mcp", mcpStory},
	{"pages", pages},
	{"pii-redact", piiRedact},
	{"restart", restartStory},
	{"sampling", samplingStory},
	{"service-attributes", serviceAttributes},
	{"transforms", transforms},
	{"without-capture", withoutCapture},
}

// absent is how long a scenario waits for an effect that may never come. It
// is longer than the refresh of the captures on Main (10 s).
const absent = 20 * time.Second

func traces(id byte, name string, attrs ...*commonpb.KeyValue) *coltracepb.ExportTraceServiceRequest {
	return testutil.Traces("checkout", testutil.Span(id, 1, 0, name, tracepb.Span_SPAN_KIND_SERVER, 30, false, attrs...))
}

type item struct {
	Seq     uint64 `json:"seq"`
	Name    string `json:"name"`
	Service string `json:"service"`
	Request struct {
		Status       string `json:"status"`
		Forwarded    *int   `json:"forwarded_items"`
		Destinations []struct {
			Destination string `json:"destination"`
			State       string `json:"state"`
			Code        string `json:"code"`
		} `json:"destinations"`
	} `json:"request"`
}

func (d *deployment) items(query string) []item {
	d.t.Helper()
	var page struct {
		Items []item `json:"items"`
	}
	d.get("/captures/all/items?limit=100"+query, &page)
	return page.Items
}

// captured waits for the item in the capture "all".
func (d *deployment) captured(name string) item {
	d.t.Helper()
	var got item
	d.wait(name+" in the capture", func() bool {
		for _, it := range d.items("") {
			if it.Name == name {
				got = it
				return true
			}
		}
		return false
	})
	return got
}

func names(items []item) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Name)
	}
	slices.Sort(out)
	return out
}

// captureStory: exported spans reach the backend, the capture and the
// statistics, and the capture shows the answer of the backend.
func captureStory(d *deployment) any {
	ok := d.send(traces(1, "GET /pay", testutil.Str("http.route", "/pay")))
	d.backend.answer(http.StatusBadRequest)
	refused := d.send(traces(2, "GET /refused"))
	d.captured("GET /pay")
	d.captured("GET /refused")
	var result item
	answered := poll(absent, func() bool {
		result = d.captured("GET /pay")
		return len(result.Request.Destinations) == 1 && result.Request.Destinations[0].State == "ok"
	})
	var tail struct {
		Items []item `json:"items"`
	}
	tailed := poll(absent, func() bool {
		d.get("/captures/tail-traces/items", &tail)
		return len(tail.Items) == 2 && len(tail.Items[0].Request.Destinations) == 1 && len(tail.Items[1].Request.Destinations) == 1
	})
	var failed []item
	poll(absent, func() bool { failed = d.items("&status=error"); return len(failed) == 1 })
	var stats struct {
		Items int `json:"items"`
	}
	d.wait("the statistics", func() bool { d.get("/stats/traces", &stats); return stats.Items == 2 })
	return m{
		"export": ok, "export refused by the backend": refused, "service": result.Service,
		"backend answer": answered, "failed": requests(failed), "filtered": names(d.items("&name=GET+/pay")),
		"backend spans": len(d.backend.spans()), "stats items": stats.Items,
		"live tail": tailed, "live tail items": requests(tail.Items),
	}
}

// requests are the names of the items with the answers of the backends.
func requests(items []item) m {
	out := m{}
	for _, it := range items {
		out[it.Name] = it.Request
	}
	return out
}

// composerProxy: a composed request on the proxy route is a normal request.
func composerProxy(d *deployment) any {
	otlp := `{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"0102030405060708090a0b0c0d0e0f10",` +
		`"spanId":"0102030405060708","name":"composed","startTimeUnixNano":"1","endTimeUnixNano":"2"}]}]}]}`
	code, body := d.call(http.MethodPost, "/compose/send", m{"signal": "traces", "otlp": otlp, "route": "proxy", "origin": "composer"})
	if code != http.StatusOK {
		d.t.Fatalf("send: %d %s", code, body)
	}
	d.wait("the backend to get the span", func() bool { _, ok := d.backend.named("composed"); return ok })
	return m{"code": code, "in the capture": poll(absent, func() bool { return slices.Contains(names(d.items("")), "composed") })}
}

func destinationDisable(d *deployment) any {
	off := d.code(http.MethodPost, "/destinations/backend/disable", nil)
	id := byte(0)
	stopped := off == http.StatusOK && poll(absent, func() bool {
		id++
		before := len(d.backend.spans())
		d.send(traces(id, "while disabled"))
		time.Sleep(100 * time.Millisecond)
		return len(d.backend.spans()) == before
	})
	return m{"code": off, "traffic stops": stopped}
}

func errorAnswers(d *deployment) any {
	step := func(s string) m {
		return m{"processors": []m{{"name": "x", "type": "transform", "signal": "traces", "statements": []string{s}}}}
	}
	out := m{}
	for name, c := range map[string]struct {
		method, path string
		body         any
	}{
		"bad OTTL":            {http.MethodPut, "/processors", step("set(")},
		"unknown capture":     {http.MethodGet, "/captures/none", nil},
		"items of no capture": {http.MethodGet, "/captures/none/items", nil},
		"unknown item":        {http.MethodGet, "/captures/all/items/999999", nil},
		"unknown signal":      {http.MethodGet, "/stats/smells", nil},
		"unknown replay":      {http.MethodGet, "/replays/none", nil},
		"unknown load":        {http.MethodGet, "/loads/none", nil},
		"unknown trace":       {http.MethodGet, "/traces/ffffffffffffffffffffffffffffffff", nil},
		"unknown destination": {http.MethodPost, "/destinations/none/test", nil},
		"capture, bad signal": {http.MethodPost, "/captures", m{"id": "x", "name": "x", "signal": "smells"}},
		"capture, two times":  {http.MethodPost, "/captures", m{"id": "all", "name": "all", "signal": "traces"}},
		"sampling, bad":       {http.MethodPut, "/sampling", m{"head": m{"traces": m{"percent": 300}}}},
		"limits, bad":         {http.MethodPut, "/limits", m{"max_attribute_length": -1}},
		"unknown template":    {http.MethodGet, "/compose/template?signal=traces&kind=none", nil},
	} {
		out[name] = d.code(c.method, c.path, c.body)
	}
	return out
}

// pages reads each GET operation without parameters of its own, and
// compares the codes and the top-level fields: a page of the UI shows these.
func pages(d *deployment) any {
	d.send(traces(1, "GET /pay", testutil.Str("user.email", "jane@example.com")))
	d.captured("GET /pay")
	var stats struct {
		Items int `json:"items"`
	}
	d.wait("the statistics", func() bool { d.get("/stats/traces", &stats); return stats.Items == 1 })
	b, err := os.ReadFile("../../api/openapi.json")
	if err != nil {
		d.t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		d.t.Fatal(err)
	}
	out := m{}
	for p, ops := range doc.Paths {
		path, ok := strings.CutPrefix(p, "/api/v1")
		if _, get := ops["get"]; !ok || !get || strings.HasPrefix(path, "/cluster") || strings.HasSuffix(path, "/stream") {
			continue
		}
		path = strings.NewReplacer("/captures/{id}", "/captures/all", "{signal}", "traces").Replace(path)
		if strings.Contains(path, "{") {
			continue
		}
		out[strings.TrimPrefix(path, "/")] = shape(d.call(http.MethodGet, path, nil))
	}
	return out
}

func shape(code int, body []byte) m {
	fields := []string{}
	var obj map[string]json.RawMessage
	if json.Unmarshal(body, &obj) == nil {
		for k := range obj {
			fields = append(fields, k)
		}
		slices.Sort(fields)
	}
	return m{"code": code, "fields": strings.Join(fields, " ")}
}

func piiRedact(d *deployment) any {
	email := testutil.Str("user.email", "jane@example.com")
	d.send(traces(1, "before", email))
	var report struct {
		Findings []struct {
			Key  string `json:"key"`
			Kind string `json:"kind"`
		} `json:"findings"`
	}
	d.wait("the finding", func() bool { d.get("/pii", &report); return len(report.Findings) == 1 })
	target := m{"signal": "traces", "where": "span", "key": "user.email", "kind": "email"}
	code, body := d.call(http.MethodPost, "/pii/redact", target)
	var ans struct {
		Added bool `json:"added"`
	}
	_ = json.Unmarshal(body, &ans)
	last, id := "", byte(1)
	d.wait("a masked span", func() bool {
		id++
		name := "after " + string(rune('a'+id))
		d.send(traces(id, name, email))
		d.wait("the span", func() bool { s, ok := d.backend.named(name); last = s.Attrs["user.email"]; return ok })
		return last != "jane@example.com"
	})
	return m{
		"finding": report.Findings, "code": code, "added": ans.Added, "backend gets": last,
		"second time": d.code(http.MethodPost, "/pii/redact", target),
	}
}

// restartStory: a clean restart of each part loses no captured item, and
// the product works after it.
func restartStory(d *deployment) any {
	d.send(traces(1, "before"))
	d.captured("before")
	for _, part := range []string{partAPI, partData, partAnalysis} {
		d.restart(part)
	}
	kept := d.captured("before")
	d.send(traces(2, "after"))
	d.captured("after")
	return m{"kept": kept.Name, "items": names(d.items(""))}
}

func samplingStory(d *deployment) any {
	code := d.code(http.MethodPut, "/sampling", m{"head": m{"traces": m{"percent": 0}}})
	id := byte(0)
	dropped := poll(absent, func() bool {
		id++
		before := len(d.backend.spans())
		d.send(traces(id, "sampled"))
		time.Sleep(100 * time.Millisecond)
		return len(d.backend.spans()) == before
	})
	return m{"code": code, "dropped": dropped, "exports still work": d.send(traces(99, "last"))}
}

func serviceAttributes(d *deployment) any {
	code := d.code(http.MethodPut, "/settings", m{"service_attributes": []string{"app"}})
	req := traces(1, "GET /pay")
	res := req.GetResourceSpans()[0].GetResource()
	res.Attributes = append(res.Attributes, testutil.Str("app", "shop"))
	d.send(req)
	return m{"code": code, "service": d.captured("GET /pay").Service}
}

func transforms(d *deployment) any {
	step := func(statements ...string) m {
		return m{"processors": []m{{"name": "mark", "type": "transform", "signal": "traces", "statements": statements}}}
	}
	d.send(traces(1, "first"))
	d.captured("first")
	preview := step(`set(attributes["mark"], "yes")`)
	preview["signal"], preview["capture"] = "traces", "all"
	out := m{
		"preview": d.code(http.MethodPost, "/processors/preview", preview),
		"code":    d.code(http.MethodPut, "/processors", step(`set(attributes["mark"], "yes")`)),
	}
	id := byte(1)
	d.wait("a marked span", func() bool {
		id++
		name := "marked " + string(rune('a'+id))
		d.send(traces(id, name))
		var s span
		d.wait("the span", func() bool { got, ok := d.backend.named(name); s = got; return ok })
		return s.Attrs["mark"] == "yes"
	})
	var chain struct {
		Processors []struct {
			Name string `json:"name"`
		} `json:"processors"`
	}
	out["shown"] = poll(absent, func() bool {
		d.get("/processors", &chain)
		return len(chain.Processors) == 1 && chain.Processors[0].Name == "mark"
	})
	return out
}

// withoutCapture: the tools that read the live tail when the user selects
// no capture.
func withoutCapture(d *deployment) any {
	d.send(traces(1, "GET /pay"))
	d.captured("GET /pay")
	return m{
		"preview":      d.code(http.MethodPost, "/processors/preview", m{"signal": "traces", "processors": []m{}}),
		"simulate":     d.code(http.MethodPost, "/pipeline/simulate", m{}),
		"span metrics": d.code(http.MethodPost, "/traces/spanmetrics", m{}),
		"contracts": d.code(http.MethodPost, "/contracts/check",
			m{"yaml": "contracts:\n  - {name: c, rules: [{name: r, match: 'name = nothing', max_items: 1}]}\n"}),
	}
}

func TestShape(t *testing.T) {
	if got := shape(200, []byte(`{"b":1,"a":2}`)); got["fields"] != "a b" {
		t.Errorf("got %v", got)
	}
}
