package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/loadgen"
	"github.com/eenchev/otel-swissknife/internal/model"
)

func startLoad(t *testing.T, base string, spec loadgen.Spec) (code int, st loadgen.Status, body string) {
	t.Helper()
	code, out := postJSON(t, base+"/loads", spec)
	_ = json.Unmarshal(out, &st)
	return code, st, string(out)
}

func waitLoad(t *testing.T, base, id, state string) loadgen.Status {
	t.Helper()
	var st loadgen.Status
	eventuallyWithin(t, 20*time.Second, "load run "+id+" "+state, func() bool {
		getJSON(t, base+"/loads/"+id, &st)
		return st.State == state
	})
	return st
}

func TestLoadGenerator(t *testing.T) {
	backend := start(t, "async")
	proxy := start(t, "async", grpcDest("b", backend.grpcAddr))
	base := proxy.api.URL + "/api/v1"
	var tpl struct {
		OTLP string `json:"otlp"`
	}
	getJSON(t, base+"/compose/template?signal=traces", &tpl)
	req := compose.SendRequest{Signal: model.Traces, OTLP: tpl.OTLP, Target: compose.Target{Destination: "b"}}

	// Direct to a destination: 40 requests at 200/s with 4 workers.
	t0 := time.Now()
	code, st, out := startLoad(t, base, loadgen.Spec{SendRequest: req, Rate: 200, Requests: 40, Workers: 4})
	if code != http.StatusOK || st.Spec.OTLP != "" || st.Spec.Workers != 4 {
		t.Fatalf("start: %d %s", code, out)
	}
	st = waitLoad(t, base, st.ID, loadgen.StateDone)
	if st.Sent != 40 || st.Errors != 0 || st.Items == 0 || st.Bytes == 0 || st.LatencyMaxMs <= 0 {
		t.Errorf("status %+v", st)
	}
	if d := time.Since(t0); d < 150*time.Millisecond {
		t.Errorf("40 requests at 200/s took %v", d)
	}
	items := st.Items
	eventually(t, "the backend to get the load", func() bool {
		return backend.p.Stats.Get(model.Traces).Summary().Items == uint64(items)
	})

	// Through the pipeline, until stopped; not captured.
	proxyReq := req
	proxyReq.Route, proxyReq.Target = "proxy", compose.Target{}
	_, st, _ = startLoad(t, base, loadgen.Spec{SendRequest: proxyReq, Rate: 100, DurationS: 30})
	eventually(t, "the pipeline to count the load", func() bool {
		return proxy.p.Stats.Get(model.Traces).Summary().Requests >= 5
	})
	if code, _ := postJSON(t, base+"/loads/"+st.ID+"/stop", nil); code != http.StatusOK {
		t.Errorf("stop: %d", code)
	}
	st = waitLoad(t, base, st.ID, loadgen.StateStopped)
	if n := tailOf(t, proxy.p.Captures, model.Traces).Info().Buffered; n != 0 {
		t.Errorf("the load was captured: %d items", n)
	}
	var list struct{ Loads []loadgen.Status }
	getJSON(t, base+"/loads", &list)
	if len(list.Loads) != 2 || list.Loads[0].ID != st.ID {
		t.Errorf("list: %+v", list.Loads)
	}

	// An unknown placeholder is refused at the start.
	bad := req
	bad.OTLP = strings.Replace(tpl.OTLP, "{{now}}", "{{nope}}", 1)
	if code, _, out := startLoad(t, base, loadgen.Spec{SendRequest: bad, Rate: 10, Requests: 2}); code != http.StatusBadRequest {
		t.Errorf("bad placeholder: %d %s", code, out)
	}
}

func TestLoadGeneratorErrors(t *testing.T) {
	proxy := start(t, "async")
	base := proxy.api.URL + "/api/v1"
	var tpl struct {
		OTLP string `json:"otlp"`
	}
	getJSON(t, base+"/compose/template?signal=logs", &tpl)
	ok := compose.SendRequest{Signal: model.Logs, OTLP: tpl.OTLP, Route: "proxy"}
	cases := map[string]loadgen.Spec{
		"no rate":      {SendRequest: ok},
		"rate":         {SendRequest: ok, Rate: loadgen.MaxRate + 1},
		"workers":      {SendRequest: ok, Rate: 1, Workers: loadgen.MaxWorkers + 1},
		"duration":     {SendRequest: ok, Rate: 1, DurationS: 1e9},
		"no target":    {SendRequest: compose.SendRequest{Signal: model.Logs, OTLP: tpl.OTLP}, Rate: 1},
		"bad route":    {SendRequest: compose.SendRequest{Signal: model.Logs, OTLP: tpl.OTLP, Route: "x"}, Rate: 1},
		"unknown dest": {SendRequest: compose.SendRequest{Signal: model.Logs, OTLP: tpl.OTLP, Target: compose.Target{Destination: "x"}}, Rate: 1},
		"bad json":     {SendRequest: compose.SendRequest{Signal: model.Logs, OTLP: "{", Route: "proxy"}, Rate: 1},
	}
	for name, spec := range cases {
		if code, _, out := startLoad(t, base, spec); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, code, out)
		}
	}
	// At most MaxRunning runs at a time.
	ids := make([]string, 0, loadgen.MaxRunning)
	for range loadgen.MaxRunning {
		code, st, out := startLoad(t, base, loadgen.Spec{SendRequest: ok, Rate: 1})
		if code != http.StatusOK {
			t.Fatalf("start: %s", out)
		}
		ids = append(ids, st.ID)
	}
	if code, _, _ := startLoad(t, base, loadgen.Spec{SendRequest: ok, Rate: 1}); code != http.StatusBadRequest {
		t.Errorf("run %d: %d", loadgen.MaxRunning+1, code)
	}
	for _, id := range ids {
		postJSON(t, base+"/loads/"+id+"/stop", nil)
	}
	if code, _ := sendJSON(t, http.MethodGet, base+"/loads/nope", nil); code != http.StatusNotFound {
		t.Errorf("get unknown: %d", code)
	}
	if code, _ := postJSON(t, base+"/loads/nope/stop", nil); code != http.StatusNotFound {
		t.Errorf("stop unknown: %d", code)
	}
}
