package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/checks"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/loadgen"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pii"
	"github.com/eenchev/otel-swissknife/internal/pipemap"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/replay"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// publishLive writes a live record of an ingestor with n trace requests.
func publishLive(t *testing.T, ls *cluster.LiveStore, instance string, n int) {
	t.Helper()
	now := time.Now().UTC()
	reqs := make([]flow.RequestView, n)
	for i := range reqs {
		reqs[i] = flow.RequestView{ID: uint64(i + 1), Signal: model.Traces, Received: now, Status: "ok", Items: 2}
	}
	l := &cluster.Live{Instance: instance, Boot: "b1", Updated: now, Signals: map[model.Signal]cluster.LiveSignal{
		model.Traces: {
			Detail: stats.Detail{
				Summary: stats.Summary{Signal: model.Traces, ItemNoun: "spans", Requests: uint64(n), Items: uint64(2 * n)},
				History: []stats.Point{{Time: now.Unix(), Requests: uint64(n)}},
			},
			Attributes: stats.Attributes{Resource: []stats.AttrKey{{Key: "service.name", Count: uint64(n)}}},
			Requests:   reqs,
		},
	}}
	if err := ls.Publish(t.Context(), l); err != nil {
		t.Fatal(err)
	}
}

func TestMainShowsTrafficOfIngestors(t *testing.T) {
	sh := newShared(t)
	ls, err := cluster.NewLiveStore(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	publishLive(t, ls, "ing-1", 2)
	publishLive(t, ls, "ing-2", 3)
	ts := mainAPI(t, sh, func(s *api.Server) {
		s.Live = cluster.NewLiveView(ls, time.Millisecond, time.Minute)
		s.Receivers = receiver.New(s.P)
	})

	var d stats.Detail
	if code := getStatus(t, ts.URL+"/api/v1/stats/traces", &d); code != 200 || d.Requests != 5 || d.Items != 10 {
		t.Fatalf("stats: %d %+v", code, d.Summary)
	}
	var a stats.Attributes
	getStatus(t, ts.URL+"/api/v1/stats/traces/attributes", &a)
	if len(a.Resource) != 1 || a.Resource[0].Count != 5 {
		t.Fatalf("attributes: %+v", a)
	}
	var reqs struct {
		Requests []flow.RequestView `json:"requests"`
	}
	getStatus(t, ts.URL+"/api/v1/requests/traces?limit=4", &reqs)
	if len(reqs.Requests) != 4 {
		t.Fatalf("requests: %+v", reqs)
	}
	ids := map[uint64]bool{}
	getStatus(t, ts.URL+"/api/v1/requests/traces", &reqs)
	for _, r := range reqs.Requests {
		if r.Source == nil || r.Source.Ingestor == "" {
			t.Fatalf("a request must name its ingestor: %+v", r)
		}
		ids[r.ID] = true
	}
	if len(ids) != 5 {
		t.Fatalf("the ids must be unique: %v", ids)
	}
	var ov struct {
		Signals []stats.Detail `json:"signals"`
	}
	getStatus(t, ts.URL+"/api/v1/stats/overview", &ov)
	if len(ov.Signals) == 0 || ov.Signals[0].Requests != 5 {
		t.Fatalf("overview: %+v", ov.Signals)
	}
	for _, u := range []string{"/api/v1/requests/traces", "/api/v1/stats/traces/reset"} {
		method := http.MethodDelete
		if u != "/api/v1/requests/traces" {
			method = http.MethodPost
		}
		req, _ := http.NewRequestWithContext(context.Background(), method, ts.URL+u, http.NoBody)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s %s on Main: %d", method, u, resp.StatusCode)
		}
	}
}

// TestMainShowsFindings: Main merges the findings of the analyzers and
// the pipeline maps of the ingestors.
func TestMainShowsFindings(t *testing.T) {
	sh := newShared(t)
	ls, err := cluster.NewLiveStore(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	node := start(t, "primary")
	req := testutil.Traces("checkout",
		testutil.Span(1, 1, 0, "GET /pay", tracepb.Span_SPAN_KIND_SERVER, 30, true, testutil.Str("user.email", "jane@example.com")))
	for range 2 {
		if _, err := exportTraces(t, node.grpcAddr, req); err != nil {
			t.Fatal(err)
		}
	}
	// Wait for both requests: the two analyzers must publish the same report.
	eventually(t, "the PII finding", func() bool {
		r := node.p.PII.Report("")
		return len(r.Findings) > 0 && r.Findings[0].Count == 2
	})
	for _, id := range []string{"an-1", "an-2"} {
		l := cluster.AnalyzerLive(node.p, time.Now())
		l.Instance, l.Boot = id, "b1"
		if err := ls.Publish(t.Context(), l); err != nil {
			t.Fatal(err)
		}
	}
	l := cluster.IngestorLive(node.p, time.Now())
	l.Instance, l.Boot = "ing-1", "b1"
	if err := ls.Publish(t.Context(), l); err != nil {
		t.Fatal(err)
	}
	ts := mainAPI(t, sh, func(s *api.Server) { s.Live = cluster.NewLiveView(ls, time.Millisecond, time.Minute) })

	var p pii.Report
	getStatus(t, ts.URL+"/api/v1/pii?signal=traces", &p)
	want := node.p.PII.Report("traces")
	if len(p.Findings) != len(want.Findings) || p.Findings[0].Count != 2*want.Findings[0].Count || p.Scanned != 2*want.Scanned {
		t.Fatalf("pii: %+v, one analyzer: %+v", p, want)
	}
	getStatus(t, ts.URL+"/api/v1/pii?signal=logs", &p)
	if len(p.Findings) != 0 || p.Scanned != 0 {
		t.Fatalf("pii of logs: %+v", p)
	}
	var c checks.Report
	getStatus(t, ts.URL+"/api/v1/checks", &c)
	if c.Checked != 2*node.p.Checks.Report("").Checked {
		t.Fatalf("checks: %+v", c)
	}
	var m struct {
		Flows        []pipemap.Flow        `json:"flows"`
		Destinations []pipemap.Destination `json:"destinations"`
	}
	getStatus(t, ts.URL+"/api/v1/map", &m)
	if len(m.Flows) != 1 || m.Flows[0].Service != "checkout" || len(m.Destinations) != len(node.p.Forward.List()) {
		t.Fatalf("map: %+v", m)
	}
	for _, path := range []string{"/api/v1/duplicates", "/api/v1/clockskew", "/api/v1/cardinality"} {
		if code := getStatus(t, ts.URL+path, nil); code != http.StatusOK {
			t.Fatalf("%s: %d", path, code)
		}
	}
	if code := getStatus(t, ts.URL+"/api/v1/cardinality/metric?name=none", nil); code != http.StatusNotFound {
		t.Fatalf("an unknown metric: %d", code)
	}
	if code, _ := deleteReq(t, ts.URL+"/api/v1/pii"); code != http.StatusBadRequest {
		t.Fatalf("delete on Main: %d", code)
	}
}

// TestMainShowsPipelineOfIngestors: Main shows the pipeline of each
// ingestor read-only, with the destination headers redacted.
func TestMainShowsPipelineOfIngestors(t *testing.T) {
	sh := newShared(t)
	ls, err := cluster.NewLiveStore(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	var srv *api.Server
	d := httpDest("backend", "http://127.0.0.1:1")
	d.Headers = map[string]string{"x-api-key": "s3cr3t-value"}
	node := startWith(t, "primary", func(s *api.Server) { srv = s }, d)
	l := cluster.IngestorLive(node.p, time.Now())
	l.Instance, l.Boot, l.Pipeline = "ing-1", "b1", srv.PipelineParts()
	if err := ls.Publish(t.Context(), l); err != nil {
		t.Fatal(err)
	}
	ts := mainAPI(t, sh, func(s *api.Server) { s.Live = cluster.NewLiveView(ls, time.Millisecond, time.Minute) })

	var ds struct {
		Destinations []struct {
			Config config.Destination `json:"config"`
		} `json:"destinations"`
	}
	for _, q := range []string{"", "?instance=ing-1"} {
		if code := getStatus(t, ts.URL+"/api/v1/destinations"+q, &ds); code != http.StatusOK || len(ds.Destinations) != 1 {
			t.Fatalf("destinations%s: %d %+v", q, code, ds)
		}
	}
	if h := ds.Destinations[0].Config.Headers["x-api-key"]; h != "<redacted>" {
		t.Fatalf("the header must be redacted: %q", h)
	}
	var rs struct {
		Receivers []json.RawMessage `json:"receivers"`
	}
	getStatus(t, ts.URL+"/api/v1/receivers", &rs)
	if len(rs.Receivers) == 0 {
		t.Fatal("no receivers")
	}
	for _, p := range []string{"/api/v1/processors", "/api/v1/sampling", "/api/v1/limits"} {
		if code := getStatus(t, ts.URL+p, nil); code != http.StatusOK {
			t.Fatalf("%s: %d", p, code)
		}
	}
	if code := getStatus(t, ts.URL+"/api/v1/destinations?instance=ing-9", nil); code != http.StatusNotFound {
		t.Fatalf("an unknown ingestor: %d", code)
	}
	if code, _ := deleteReq(t, ts.URL+"/api/v1/destinations/backend"); code != http.StatusBadRequest {
		t.Fatalf("a change on Main: %d", code)
	}
}

// Main has no destinations: it must not start a replay, a load or a
// backend compare in its own pipeline (before, a replay sent tens of
// thousands of requests to nowhere and filled the stats history of Main).
func TestMainRefusesLocalRuns(t *testing.T) {
	sh := newShared(t)
	ls, err := cluster.NewLiveStore(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	ts := mainAPI(t, sh, func(s *api.Server) {
		s.Live = cluster.NewLiveView(ls, time.Millisecond, time.Minute)
		s.Replays = &replay.Manager{P: s.P, Caps: s.P.Captures}
		s.Loads = &loadgen.Manager{P: s.P}
	})
	for u, body := range map[string]any{
		"/api/v1/replays": map[string]any{"capture": "all"},
		"/api/v1/loads":   map[string]any{"signal": "traces", "rate": 1},
		"/api/v1/compare": map[string]any{"capture": "all"},
	} {
		if code, resp := postJSON(t, ts.URL+u, body); code != http.StatusBadRequest {
			t.Errorf("POST %s on Main: %d %s", u, code, resp)
		}
	}
	var list struct {
		Replays []replay.Status `json:"replays"`
	}
	if code := getStatus(t, ts.URL+"/api/v1/replays", &list); code != http.StatusOK || len(list.Replays) != 0 {
		t.Errorf("replay list on Main: %d %+v", code, list)
	}
}
