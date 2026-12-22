package e2e

import (
	"net/http"
	"testing"
	"time"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pii"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// TestMainResets: a stats reset and a findings reset on Main change only
// what Main shows; the ingestor keeps its counters.
func TestMainResets(t *testing.T) {
	sh := newShared(t)
	ls, err := cluster.NewLiveStore(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	rs, err := cluster.NewResetStore(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	node := start(t, "primary")
	publish := func() {
		t.Helper()
		l := cluster.IngestorLive(node.p, time.Now())
		l.Instance, l.Boot, l.Started = "ing-1", "b1", time.Now().Add(-time.Hour)
		f := cluster.AnalyzerLive(node.p, time.Now())
		f.Instance, f.Boot = "an-1", "b1"
		for _, x := range []*cluster.Live{l, f} {
			if err := ls.Publish(t.Context(), x); err != nil {
				t.Fatal(err)
			}
		}
	}
	send := func() {
		t.Helper()
		if _, err := exportTraces(t, node.grpcAddr, piiTraces()); err != nil {
			t.Fatal(err)
		}
	}
	send()
	eventually(t, "the first request", func() bool { return node.p.Stats.Get(model.Traces).Summary().Requests == 1 })
	publish()
	ts := mainAPI(t, sh, func(s *api.Server) {
		s.Live = cluster.NewLiveView(ls, 0, time.Minute)
		s.Live.Resets = rs
		s.Config.SharedStorage = &config.SharedStorage{SettingsEditors: []string{"anonymous"}}
	})
	if code, out := postJSON(t, ts.URL+"/api/v1/stats/traces/reset", nil); code != http.StatusOK {
		t.Fatalf("stats reset: %d %s", code, out)
	}
	var d stats.Detail
	getStatus(t, ts.URL+"/api/v1/stats/traces", &d)
	if d.Requests != 0 || d.Reset == nil || d.Reset.Actor != "anonymous" {
		t.Fatalf("after the reset: %+v %+v", d.Summary, d.Reset)
	}
	send()
	eventually(t, "the second request", func() bool { return node.p.Stats.Get(model.Traces).Summary().Requests == 2 })
	publish()
	getStatus(t, ts.URL+"/api/v1/stats/traces", &d)
	if d.Requests != 1 {
		t.Fatalf("one request after the reset: %+v", d.Summary)
	}
	if got := node.p.Stats.Get(model.Traces).Summary().Requests; got != 2 {
		t.Fatalf("the ingestor keeps its counters: %d", got)
	}

	var p pii.Report
	getStatus(t, ts.URL+"/api/v1/pii?signal=traces", &p)
	if len(p.Findings) == 0 {
		t.Fatal("no PII finding before the findings reset")
	}
	time.Sleep(10 * time.Millisecond) // the reset is after the last seen time
	if code, out := deleteReq(t, ts.URL+"/api/v1/pii?signal=traces"); code != http.StatusOK {
		t.Fatalf("findings reset: %d %s", code, out)
	}
	getStatus(t, ts.URL+"/api/v1/pii?signal=traces", &p)
	if len(p.Findings) != 0 || p.ResetAt == nil {
		t.Fatalf("after the findings reset: %+v", p)
	}
	for _, path := range []string{"/requests/traces", "/map", "/arrow"} {
		if code, out := deleteReq(t, ts.URL+"/api/v1"+path); code != http.StatusOK {
			t.Fatalf("clear %s: %d %s", path, code, out)
		}
	}
	var seen struct {
		Requests []any `json:"requests"`
		Flows    []any `json:"flows"`
		Rows     []any `json:"rows"`
	}
	for _, path := range []string{"/requests/traces", "/map", "/arrow"} {
		if code := getStatus(t, ts.URL+"/api/v1"+path, &seen); code != http.StatusOK {
			t.Fatalf("%s: %d", path, code)
		}
	}
	if len(seen.Requests)+len(seen.Flows)+len(seen.Rows) > 0 {
		t.Fatalf("after the clears: %+v", seen)
	}
	if len(node.p.PII.Report("traces").Findings) == 0 {
		t.Fatal("the analyzer keeps its findings")
	}
}

func piiTraces() *coltracepb.ExportTraceServiceRequest {
	return testutil.Traces("checkout",
		testutil.Span(1, 1, 0, "GET /pay", tracepb.Span_SPAN_KIND_SERVER, 30, true, testutil.Str("user.email", "jane@example.com")))
}
