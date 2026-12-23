package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/history"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

type historyAnswer struct {
	history.Result
	RawHorizon *time.Time `json:"raw_horizon"`
}

// The stats history answers the traffic of the step in progress, the
// storage answer shows its levels, and a delete clears it.
func TestStatsHistory(t *testing.T) {
	var eng *history.Engine
	proxy := startWith(t, "async", func(s *api.Server) {
		var err error
		eng, err = history.New(s.P.Stats, storage.NewMemHistory(),
			[]history.Level{{Step: time.Minute, Keep: time.Hour}, {Step: time.Hour, Keep: 24 * time.Hour}}, 10,
			history.TopSource{Dim: "service", Read: func(sig model.Signal) map[string]uint64 {
				return s.P.Stats.Get(sig).Tops()["service"]
			}})
		if err != nil {
			t.Fatal(err)
		}
		eng.Start(time.Now())
		s.History = eng
		s.P.Captures.SetRetention(time.Hour, 0)
	})
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Fatal(err)
	}
	base := proxy.api.URL + "/api/v1"
	eventually(t, "the spans in the stats", func() bool {
		return proxy.p.Stats.Get(model.Traces).Summary().Items == 2
	})
	var h historyAnswer
	getJSON(t, base+"/stats/traces/history?range=1h", &h)
	if h.StepSeconds != 60 || h.Totals.Items != 2 || h.Totals.Errors != 1 || h.RawHorizon == nil || len(h.Points) < 60 {
		t.Fatalf("history %+v", h)
	}
	if top := h.Top["service"]; len(top) != 1 || top[0].Key != "checkout" {
		t.Errorf("top %+v", h.Top)
	}
	getJSON(t, base+"/stats/traces/history?range=7d&step=1h", &h)
	if h.StepSeconds != 3600 || h.Totals.Items != 2 {
		t.Errorf("hour step %+v", h.Totals)
	}
	from := time.Now().Add(-10 * time.Minute).UTC().Format(time.RFC3339)
	getJSON(t, base+"/stats/traces/history?from="+from, &h)
	if h.Totals.Items != 2 || len(h.Points) > 12 {
		t.Errorf("from: %d points %+v", len(h.Points), h.Totals)
	}
	for _, bad := range []string{"step=2m", "instance=ing-a", "range=x", "from=yesterday", "to=x", "from=" + from + "&to=" + from} {
		code, body := sendJSON(t, http.MethodGet, base+"/stats/traces/history?"+bad, nil)
		if code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", bad, code, body)
		}
	}
	if code, _ := sendJSON(t, http.MethodGet, base+"/stats/nope/history", nil); code < 400 {
		t.Errorf("bad signal: %d", code)
	}
	// The tick can also close an hour (near the end of an hour): then the
	// engine writes the hour row too.
	eng.Tick(time.Now().Add(2 * time.Minute))
	var st struct {
		Type string `json:"type"`
		Raw  struct {
			MaxAge  string     `json:"max_age"`
			Horizon *time.Time `json:"horizon"`
		} `json:"raw"`
		History struct {
			Levels []history.LevelUsage `json:"levels"`
			Writes uint64               `json:"writes"`
		} `json:"history"`
	}
	getJSON(t, base+"/storage", &st)
	if st.Type != "memory" || st.Raw.Horizon == nil || len(st.History.Levels) != 2 || st.History.Levels[0].Rows != 1 ||
		st.History.Writes == 0 || st.History.Writes > 2 {
		t.Errorf("storage %+v", st)
	}
	code, metrics := sendJSON(t, http.MethodGet, proxy.api.URL+"/metrics", nil)
	if code != http.StatusOK || !strings.Contains(string(metrics), fmt.Sprintf(`otel_swissknife_stats_history_writes_total{result="ok"} %d`, st.History.Writes)) ||
		!strings.Contains(string(metrics), `otel_swissknife_stats_history_bytes{step="1m"}`) {
		t.Errorf("metrics %d: %s", code, metrics)
	}
	if code, body := deleteReq(t, base+"/stats/history"); code != http.StatusOK || !strings.Contains(string(body), "true") {
		t.Errorf("delete %d %s", code, body)
	}
	getJSON(t, base+"/storage", &st)
	if st.History.Levels[0].Rows != 0 {
		t.Errorf("after delete %+v", st.History)
	}
}

// Without the history, the history endpoints answer 404.
func TestStatsHistoryOff(t *testing.T) {
	proxy := start(t, "async")
	base := proxy.api.URL + "/api/v1"
	if code, _ := sendJSON(t, http.MethodGet, base+"/stats/traces/history", nil); code != http.StatusNotFound {
		t.Errorf("get: %d", code)
	}
	if code, _ := deleteReq(t, base+"/stats/history"); code != http.StatusNotFound {
		t.Errorf("delete: %d", code)
	}
	var st map[string]json.RawMessage
	getJSON(t, base+"/storage", &st)
	if _, ok := st["history"]; ok {
		t.Errorf("storage has a history: %s", st["history"])
	}
}

// Main answers the summed history of the ingestors, one ingestor with
// ?instance=. After a delete, the old steps of the ingestors do not show.
func TestClusterStatsHistory(t *testing.T) {
	st := objstoretest.Backends(t)["file"]()
	at := time.Now().Add(-5 * time.Minute).Truncate(time.Minute)
	for id, items := range map[string]uint64{"ing-a": 7, "ing-b": 3} {
		b, err := cluster.StatsBlobs(st, "default", "ingestor", id)
		if err != nil {
			t.Fatal(err)
		}
		row, err := json.Marshal(history.Row{Signals: map[model.Signal]*history.SignalRow{
			model.Traces: {Window: stats.Window{Requests: 1, Items: items}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		if err := storage.SharedHistory(b).Append(time.Minute, []storage.HistoryRow{{Time: at, Data: row}}); err != nil {
			t.Fatal(err)
		}
	}
	proxy := startWith(t, "async", func(s *api.Server) {
		eng, err := history.New(s.P.Stats, cluster.NewHistory(st, "default"),
			[]history.Level{{Step: time.Minute, Keep: time.Hour}, {Step: time.Hour, Keep: 24 * time.Hour}}, 10)
		if err != nil {
			t.Fatal(err)
		}
		eng.Start(time.Now())
		s.History = eng
	})
	base := proxy.api.URL + "/api/v1/stats"
	var h historyAnswer
	getJSON(t, base+"/traces/history?range=1h", &h)
	if h.Totals.Items != 10 || h.Totals.Requests != 2 || len(h.Instances) != 2 || h.Missing != nil {
		t.Fatalf("all: %+v %v", h.Totals, h.Instances)
	}
	getJSON(t, base+"/traces/history?range=1h&instance=ing-b", &h)
	if h.Totals.Items != 3 || len(h.Instances) != 1 {
		t.Fatalf("ing-b: %+v %v", h.Totals, h.Instances)
	}
	if code, body := sendJSON(t, http.MethodGet, base+"/traces/history?instance=nope", nil); code != http.StatusBadRequest {
		t.Errorf("unknown instance: %d %s", code, body)
	}
	if code, body := deleteReq(t, base+"/history"); code != http.StatusOK {
		t.Errorf("delete on main: %d %s", code, body)
	}
	getJSON(t, base+"/traces/history?range=1h", &h)
	if h.Totals.Items != 0 {
		t.Errorf("after the delete: %+v", h.Totals)
	}
}
