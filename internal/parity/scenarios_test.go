package parity

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
	// analyzers is the number of analyzers of the cluster (0: one).
	analyzers int
}

type m = map[string]any

var scenarios = []scenario{
	{name: "bundles", run: bundleStory},
	{name: "capture", run: captureStory},
	{name: "compare", run: compareStory},
	{name: "config", run: configStory},
	{name: "contracts", run: contractStory},
	{name: "cardinality", run: cardinalityLimits},
	{name: "composer-proxy", run: composerProxy},
	{name: "destinations", run: destinationStory},
	{name: "detector-settings", run: detectorSettings},
	{name: "duplicates", run: duplicateStory, analyzers: 2},
	{name: "errors", run: errorAnswers},
	{name: "histograms", run: histogramStory},
	{name: "history", run: historyStory},
	{name: "insights", run: insightStory},
	{name: "load", run: loadStory},
	{name: "mcp", run: mcpStory},
	{name: "opamp", run: opampStory},
	{name: "pages", run: pages},
	{name: "pii-redact", run: piiRedact},
	{name: "previews", run: previewStory},
	{name: "profiles", run: profileStory},
	{name: "receivers", run: receiverStory},
	{name: "replay", run: replayStory},
	{name: "resets", run: resetStory},
	{name: "restart", run: restartStory},
	{name: "runs", run: runStory},
	{name: "sampling", run: samplingStory},
	{name: "series", run: seriesStory, analyzers: 2},
	{name: "self-metrics", run: selfMetrics},
	{name: "service-attributes", run: serviceAttributes},
	{name: "tools", run: toolStory},
	{name: "traces", run: traceStory},
	{name: "transforms", run: transforms},
	{name: "without-capture", run: withoutCapture},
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
	TraceID string `json:"trace_id"`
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

// overview is the pipeline on the Overview page, when it has the counters
// of the exports.
func (d *deployment) overview() any {
	var ov struct {
		Mode         string `json:"mode"`
		Destinations []struct {
			destination
			Sent   int `json:"sent_requests"`
			Failed int `json:"failed_requests"`
		} `json:"destinations"`
		Receivers []struct {
			Kind    string `json:"kind"`
			Running bool   `json:"running"`
		} `json:"receivers"`
	}
	d.wait("the overview", func() bool {
		d.get("/stats/overview", &ov)
		return len(ov.Destinations) == 1 && ov.Destinations[0].Sent+ov.Destinations[0].Failed == 2
	})
	return ov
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
		"overview": d.overview(), "export": ok, "export refused by the backend": refused, "service": result.Service,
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

// target selects the ingestor that gets the traffic. A standalone process
// ignores it.
const target = "?instance=ing-1"

type destination struct {
	Config struct {
		Name     string `json:"name"`
		Timeout  string `json:"timeout"`
		Disabled bool   `json:"disabled"`
		Primary  bool   `json:"primary"`
		Faults   *struct {
			ErrorCode string `json:"error_code"`
		} `json:"faults"`
	} `json:"config"`
	Health string `json:"health"`
}

func (d *deployment) destinations() map[string]destination {
	d.t.Helper()
	var list struct {
		Destinations []destination `json:"destinations"`
	}
	d.get("/destinations"+target, &list)
	out := map[string]destination{}
	for _, x := range list.Destinations {
		out[x.Config.Name] = x
	}
	return out
}

// destinationStory: switch a destination off and on, tune it, and add,
// change and remove a black hole that takes over as primary.
func destinationStory(d *deployment) any {
	out := m{"disable": d.code(http.MethodPost, "/destinations/backend/disable"+target, nil)}
	id := byte(0)
	d.wait("the traffic to stop", func() bool {
		id++
		before := len(d.backend.spans())
		d.send(traces(id, "while disabled"))
		time.Sleep(100 * time.Millisecond)
		return len(d.backend.spans()) == before
	})
	out["enable"] = d.code(http.MethodPost, "/destinations/backend/enable"+target, nil)
	d.wait("the traffic to come back", func() bool {
		id++
		d.send(traces(id, "enabled again"))
		_, ok := d.backend.named("enabled again")
		return ok
	})
	_, body := d.call(http.MethodGet, "/destinations"+target, nil)
	var list struct {
		Destinations []struct {
			Config m `json:"config"`
		} `json:"destinations"`
	}
	if err := json.Unmarshal(body, &list); err != nil || len(list.Destinations) != 1 {
		d.t.Fatalf("destinations: %v %s", err, body)
	}
	cfg := list.Destinations[0].Config
	cfg["timeout"] = "3s"
	out["tune"] = d.code(http.MethodPut, "/destinations/backend"+target, cfg)
	d.wait("the timeout", func() bool { return d.destinations()["backend"].Config.Timeout == "3s" })
	cfg["endpoint"] = "http://127.0.0.1:1"
	out["other endpoint"] = d.code(http.MethodPut, "/destinations/backend"+target, cfg)

	hole := m{"name": "hole", "type": "blackhole", "primary": true, "faults": m{"error_percent": 100, "error_code": "invalid_argument"}}
	out["add"] = d.code(http.MethodPost, "/destinations"+target, hole)
	d.wait("the new primary to answer", func() bool { id++; return d.send(traces(id, "to the hole")) == http.StatusBadRequest })
	out["add two times"] = d.code(http.MethodPost, "/destinations"+target, hole)
	delete(hole, "faults")
	out["change"] = d.code(http.MethodPut, "/destinations/hole"+target, hole)
	d.wait("no faults", func() bool { id++; return d.send(traces(id, "no faults")) == http.StatusOK })
	d.wait("the list", func() bool { return len(d.destinations()) == 2 })
	out["primary"] = m{"backend": d.destinations()["backend"].Config.Primary, "hole": d.destinations()["hole"].Config.Primary}
	out["remove"] = d.code(http.MethodDelete, "/destinations/hole"+target, nil)
	d.wait("the black hole to go away", func() bool { return len(d.destinations()) == 1 })
	return out
}

// receiverStory: change a receiver, and switch it off and on.
func receiverStory(d *deployment) any {
	type listener struct {
		Kind    string `json:"kind"`
		Running bool   `json:"running"`
		Config  struct {
			MaxRequestSize string `json:"max_request_size"`
		} `json:"config"`
	}
	get := func() listener {
		var list struct {
			Receivers []listener `json:"receivers"`
		}
		d.get("/receivers"+target, &list)
		for _, r := range list.Receivers {
			if r.Kind == "http" {
				return r
			}
		}
		return listener{}
	}
	out := m{"change": d.code(http.MethodPut, "/receivers/http"+target,
		m{"max_request_size": "5MiB", "cors": m{"allowed_origins": []string{"https://app.example.com"}}})}
	d.wait("the new limit", func() bool { return get().Config.MaxRequestSize == "5MiB" })
	d.wait("CORS", func() bool { return d.preflight() == "https://app.example.com" })
	out["other address"] = d.code(http.MethodPut, "/receivers/http"+target, m{"listen": "127.0.0.1:1"})
	out["unknown kind"] = d.code(http.MethodPost, "/receivers/smoke/disable"+target, nil)
	out["not in the config"] = d.code(http.MethodPost, "/receivers/kafka/disable"+target, nil)
	out["disable"] = d.code(http.MethodPost, "/receivers/http/disable"+target, nil)
	d.wait("the receiver to stop", func() bool { code, _ := request(d.t, http.MethodGet, d.otlp, nil); return code == 0 })
	d.wait("the list to show it", func() bool { return !get().Running })
	out["enable"] = d.code(http.MethodPost, "/receivers/http/enable"+target, nil)
	d.wait("the receiver to start", func() bool { code, _ := request(d.t, http.MethodGet, d.otlp, nil); return code != 0 })
	out["export"] = d.send(traces(1, "after"))
	out["max_request_size"] = get().Config.MaxRequestSize
	return out
}

// resetStory: the clears empty the pages, and new traffic shows again.
// replayStory repeats a capture until stopped.
func replayStory(d *deployment) any {
	d.send(traces(1, "GET /again"))
	d.captured("GET /again")
	id, first := d.startReplay()
	d.wait("two passes", func() bool { return d.replay(id).Pass >= 2 })
	code := d.code(http.MethodPost, "/replays/"+id+"/stop", nil)
	d.wait("the stop", func() bool { return d.replay(id).State != "running" })
	return m{"start": first, "stop": code, "state": d.replay(id).State, "errors": d.replay(id).Errors}
}

type replayRun struct {
	ID     string         `json:"id"`
	State  string         `json:"state"`
	Pass   int            `json:"pass"`
	Errors int            `json:"errors"`
	Spec   map[string]any `json:"spec"`
}

// startReplay starts a replay of the capture "all" that does not end.
func (d *deployment) startReplay() (id string, started m) {
	d.t.Helper()
	var r replayRun
	code, b := d.call(http.MethodPost, "/replays", m{"capture": "all", "destination": "backend", "speed": 0, "rate": 5, "loops": 0})
	if err := json.Unmarshal(b, &r); err != nil {
		d.t.Fatalf("%s: %v", b, err)
	}
	return r.ID, m{"code": code, "spec": r.Spec}
}

// replay is the replay id in the list; without one, an empty run.
func (d *deployment) replay(id string) replayRun {
	d.t.Helper()
	var l struct {
		Replays []replayRun `json:"replays"`
	}
	d.get("/replays", &l)
	for _, r := range l.Replays {
		if r.ID == id {
			return r
		}
	}
	return replayRun{}
}

func resetStory(d *deployment) any {
	type seen struct {
		Items    int   `json:"items"`
		Requests []any `json:"requests"`
		Flows    []any `json:"flows"`
		Rows     []any `json:"rows"`
	}
	counts := func() m {
		var st struct {
			Items int `json:"items"`
		}
		var s seen
		d.get("/stats/traces", &st)
		d.get("/requests/traces", &s)
		d.get("/map", &s)
		return m{"items": st.Items, "requests": len(s.Requests), "flows": len(s.Flows)}
	}
	same := func(want m) func() bool { return func() bool { return reflect.DeepEqual(counts(), want) } }
	d.send(traces(1, "one"))
	d.send(traces(2, "two"))
	d.wait("the traffic", same(m{"items": 2, "requests": 2, "flows": 1}))
	out := m{
		"stats": d.code(http.MethodPost, "/stats/traces/reset", nil), "requests": d.code(http.MethodDelete, "/requests/traces", nil),
		"map": d.code(http.MethodDelete, "/map", nil), "arrow": d.code(http.MethodDelete, "/arrow", nil),
	}
	d.wait("empty pages", same(m{"items": 0, "requests": 0, "flows": 0}))
	d.send(traces(3, "three"))
	d.wait("only the new traffic", same(m{"items": 1, "requests": 1, "flows": 1}))
	return out
}

// preflight is the origin that the receiver allows a browser app.
func (d *deployment) preflight() string {
	d.t.Helper()
	req, err := http.NewRequestWithContext(d.t.Context(), http.MethodOptions, d.otlp+"/v1/traces", http.NoBody)
	if err != nil {
		d.t.Fatal(err)
	}
	req.Header.Set("Origin", "https://app.example.com")
	req.Header.Set("Access-Control-Request-Method", http.MethodPost)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ""
	}
	resp.Body.Close()
	return resp.Header.Get("Access-Control-Allow-Origin")
}

// detectorSettings reads the settings that the duplicate and the clock-skew
// page show, before and after a change, and the number of hashes in memory.
func detectorSettings(d *deployment) any {
	read := func(path string) m {
		var r struct {
			Settings m `json:"settings"`
		}
		d.get(path, &r)
		return r.Settings
	}
	out := m{}
	d.wait("the default settings", func() bool {
		out["duplicates"], out["clock skew"] = read("/duplicates"), read("/clockskew")
		return read("/duplicates")["window"] != "0s"
	})
	out["set duplicates"] = d.code(http.MethodPut, "/duplicates/settings", m{"window": "7m", "max_items": 1000})
	out["set clock skew"] = d.code(http.MethodPut, "/clockskew/settings", m{"future_tolerance": "3s", "max_delay": "4m"})
	d.wait("the new settings", func() bool {
		return read("/duplicates")["window"] == "7m0s" && read("/clockskew")["max_delay"] == "4m0s"
	})
	d.send(traces(1, "GET /pay"))
	d.wait("the hash in memory", func() bool {
		var r struct {
			Remembered int `json:"remembered"`
		}
		d.get("/duplicates", &r)
		out["remembered"] = r.Remembered
		return r.Remembered > 0
	})
	return out
}

func errorAnswers(d *deployment) any {
	step := func(s string) m {
		return m{"processors": []m{{"name": "x", "type": "transform", "signal": "traces", "statements": []string{s}}}}
	}
	d.send(traces(1, "GET /pay"))
	d.captured("GET /pay")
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
		"batches of none":     {http.MethodGet, "/destinations/none/batches", nil},
		"stop no replay":      {http.MethodPost, "/replays/none/stop", nil},
		"stop no load":        {http.MethodPost, "/loads/none/stop", nil},
		"send to none":        {http.MethodPost, "/compose/send", m{"signal": "traces", "otlp": "{}", "target": m{"destination": "none"}}},
		"replay to none":      {http.MethodPost, "/replays", m{"capture": "all", "destination": "none"}},
		"send without data":   {http.MethodPost, "/compose/send", m{"signal": "traces", "target": m{"destination": "backend"}}},
		"send, bad data":      {http.MethodPost, "/compose/send", m{"signal": "traces", "otlp": "{", "target": m{"destination": "backend"}}},
		"load, bad data":      {http.MethodPost, "/loads", m{"signal": "traces", "otlp": "{", "target": m{"destination": "backend"}, "rate": 1}},
		"load to none":        {http.MethodPost, "/loads", m{"signal": "traces", "otlp": "{}", "target": m{"destination": "none"}, "rate": 1}},
		"replay, bad speed":   {http.MethodPost, "/replays", m{"capture": "all", "destination": "backend", "speed": -1}},
		"compare, bad limit":  {http.MethodPost, "/compare", m{"capture": "all", "destinations": []string{"backend", "x"}, "limit": -1}},
		"replay of none":      {http.MethodPost, "/replays", m{"capture": "none", "destination": "backend"}},
		"load without a rate": {http.MethodPost, "/loads", m{"signal": "traces"}},
		"compare with none":   {http.MethodPost, "/compare", m{"capture": "all", "destinations": []string{"backend", "none"}}},
		"compare with one":    {http.MethodPost, "/compare", m{"capture": "all", "destinations": []string{"backend"}}},
		"capture, bad signal": {http.MethodPost, "/captures", m{"id": "x", "name": "x", "signal": "smells"}},
		"capture, two times":  {http.MethodPost, "/captures", m{"id": "all", "name": "all", "signal": "traces"}},
		"sampling, bad":       {http.MethodPut, "/sampling", m{"head": m{"sampling_percentage": 300}}},
		"limits, bad":         {http.MethodPut, "/limits", m{"max_attributes": -1}},
		"unknown template":    {http.MethodGet, "/compose/template?signal=traces&kind=none", nil},
	} {
		out[name] = d.refusal(c.method, c.path, c.body)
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
	finding := m{"signal": "traces", "where": "span", "key": "user.email", "kind": "email"}
	code, body := d.call(http.MethodPost, "/pii/redact", finding)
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
		"second time": d.code(http.MethodPost, "/pii/redact", finding),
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

// loadStory: clients export at the same time while the API and the analysis
// restart and the backend starts to refuse. Each item shows one time, with
// the answer of the backend, before wait gives up.
func loadStory(d *deployment) any {
	const clients, each = 8, 25
	export := func(prefix string) (accepted int64) {
		var ok atomic.Int64
		var wg sync.WaitGroup
		for c := range clients {
			wg.Go(func() {
				for i := range each {
					if d.send(traces(byte(1+c*each+i), fmt.Sprintf("%s %d.%d", prefix, c, i))) < http.StatusInternalServerError {
						ok.Add(1)
					}
				}
			})
		}
		wg.Wait()
		return ok.Load()
	}
	out := m{"good": export("good")}
	d.restart(partAnalysis)
	d.restart(partAPI)
	d.wait("the receiver", func() bool { return d.send(traces(255, "ready")) == http.StatusOK })
	d.backend.answer(http.StatusBadRequest)
	out["refused"] = export("refused")
	count := func(status string) map[string]int {
		var page struct {
			Items []item `json:"items"`
		}
		d.get("/captures/all/items?limit=1000&status="+status, &page)
		seen := map[string]int{}
		for _, it := range page.Items {
			seen[it.Name]++
		}
		return seen
	}
	d.wait("all answers", func() bool { return len(count("ok")) == clients*each+1 && len(count("error")) == clients*each })
	most := 0
	for _, seen := range []map[string]int{count("ok"), count("error")} {
		for _, n := range seen {
			most = max(most, n)
		}
	}
	out["copies of an item"] = most
	return out
}

func samplingStory(d *deployment) any {
	code := d.code(http.MethodPut, "/sampling", m{"head": m{"sampling_percentage": 0}})
	id := byte(0)
	dropped := poll(absent, func() bool {
		id++
		before := len(d.backend.spans())
		d.send(traces(id, "sampled"))
		time.Sleep(100 * time.Millisecond)
		return len(d.backend.spans()) == before
	})
	var got struct {
		Stats struct {
			Kept    int `json:"head_kept_spans"`
			Dropped int `json:"head_dropped_spans"`
		} `json:"stats"`
	}
	read := func() int { d.get("/sampling", &got); return got.Stats.Dropped }
	d.wait("the counters", func() bool { return read() > 0 })
	d.send(traces(98, "more"))
	last := read()
	d.wait("the last span in the counters", func() bool { now := read(); same := now == last; last = now; time.Sleep(time.Second); return same })
	// A change of other settings does not start the counters again.
	other := d.code(http.MethodPut, "/processors", m{"processors": []m{
		{"name": "mark", "type": "transform", "signal": "traces", "statements": []string{`set(attributes["mark"], "yes")`}},
	}})
	d.wait("the other settings", func() bool { return d.runs("ing-1", "mark") })
	d.send(traces(99, "last"))
	return m{
		"code": code, "dropped": dropped, "other settings": other, "kept": got.Stats.Kept > 0,
		"counters go on": poll(absent, func() bool { return read() == last+1 }),
	}
}

func serviceAttributes(d *deployment) any {
	code := d.code(http.MethodPut, "/settings", m{"service_attributes": []string{"app"}})
	d.wait("all processes to use the attributes", func() bool {
		return d.runs("ing-1", "service_attributes") && d.runs("an-1", "service_attributes")
	})
	req := traces(1, "GET /pay")
	res := req.GetResourceSpans()[0].GetResource()
	res.Attributes = append(res.Attributes, testutil.Str("app", "shop"))
	d.send(req)
	var set struct {
		ServiceAttributes []string `json:"service_attributes"`
	}
	d.get("/settings", &set)
	return m{"code": code, "service": d.captured("GET /pay").Service, "attributes": set.ServiceAttributes}
}

// runs tells whether the live config of the process id has text. The
// standalone process has no instances: it ignores id.
func (d *deployment) runs(id, text string) bool {
	d.t.Helper()
	_, b := d.call(http.MethodGet, "/config?instance="+id, nil)
	return strings.Contains(string(b), text)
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
		if code := d.send(traces(id, name)); code != http.StatusOK {
			d.t.Fatalf("the change of the transforms stopped an export: %d", code)
		}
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
