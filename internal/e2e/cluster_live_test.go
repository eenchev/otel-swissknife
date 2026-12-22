package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/compare"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/registry"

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
	dests, err := json.Marshal(app.DestinationList{Mode: config.ModeAsync, Destinations: []forwarder.Status{
		{Config: config.Destination{Name: "backend"}, SentRequests: uint64(n)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	l.Pipeline = map[string]json.RawMessage{
		app.PartDestinations: dests,
		app.PartReceivers:    json.RawMessage(`{"receivers":[{"kind":"arrow","config":{"listen":":4319"},"running":true}]}`),
	}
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
		Signals      []stats.Detail     `json:"signals"`
		Destinations []forwarder.Status `json:"destinations"`
		Receivers    []receiver.Status  `json:"receivers"`
		Mode         string             `json:"mode"`
	}
	getStatus(t, ts.URL+"/api/v1/stats/overview", &ov)
	if len(ov.Signals) == 0 || ov.Signals[0].Requests != 5 {
		t.Fatalf("overview: %+v", ov.Signals)
	}
	if len(ov.Destinations) != 1 || ov.Destinations[0].SentRequests != 5 || len(ov.Receivers) != 1 ||
		!ov.Receivers[0].Running || ov.Mode != config.ModeAsync {
		t.Fatalf("overview of the pipeline: %+v", ov)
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
		// A reset needs a settings editor (TestMainResets).
		if resp.StatusCode != http.StatusForbidden {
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
		Pipelines    []pipemap.Pipeline    `json:"pipelines"`
		Destinations []pipemap.Destination `json:"destinations"`
	}
	getStatus(t, ts.URL+"/api/v1/map", &m)
	if len(m.Flows) != 1 || m.Flows[0].Service != "checkout" || len(m.Destinations) != len(node.p.Forward.List()) ||
		len(m.Pipelines) != len(model.AllSignals) {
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
	if code, _ := deleteReq(t, ts.URL+"/api/v1/pii"); code != http.StatusForbidden {
		t.Fatalf("a findings reset needs a settings editor: %d", code)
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
	ts := mainAPI(t, sh, func(s *api.Server) {
		s.Live = cluster.NewLiveView(ls, time.Millisecond, time.Minute)
		if _, err := s.P.Captures.Create(capture.Definition{ID: "all", Name: "all", Signal: model.Traces}); err != nil {
			t.Fatal(err)
		}
	})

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
	// The pipeline simulation on Main starts from the pipeline of the
	// ingestor, without its secrets.
	var dr struct {
		Draft string `json:"draft"`
	}
	if code := getStatus(t, ts.URL+"/api/v1/pipeline/simulate/draft?instance=ing-1", &dr); code != http.StatusOK ||
		!strings.Contains(dr.Draft, "name: backend") || strings.Contains(dr.Draft, "s3cr3t") {
		t.Fatalf("draft on Main: %d %q", code, dr.Draft)
	}
	code, resp := postJSON(t, ts.URL+"/api/v1/pipeline/simulate", map[string]any{"capture": "all", "draft": "processors: []"})
	if code != http.StatusOK || !strings.Contains(string(resp), `"current"`) {
		t.Fatalf("simulation on Main: %d %s", code, resp)
	}
	if code, _ := deleteReq(t, ts.URL+"/api/v1/destinations/backend"); code != http.StatusNotFound {
		t.Fatalf("a change on Main without settings: %d", code)
	}
	// Main forwards nothing: its answer mode is the one of the ingestor.
	var st struct {
		ResponseMode string `json:"response_mode"`
	}
	if code := getStatus(t, ts.URL+"/api/v1/settings?instance=ing-1", &st); code != http.StatusOK ||
		st.ResponseMode != "primary" {
		t.Fatalf("answer mode on Main: %d %+v", code, st)
	}
}

// Main has no destinations: it must not start a replay, a load or a
// backend compare in its own pipeline (before, a replay sent tens of
// thousands of requests to nowhere and filled the stats history of Main).
// Without the command store, Main refuses the runs: it has no
// destinations of its own.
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

// Main starts a load, a replay and a compare on the ingestor that has the
// destination, shows the runs from the live record and stops a run.
func TestMainRunsOnIngestor(t *testing.T) {
	sh := newShared(t)
	var ingSrv *api.Server
	ing2 := startWith(t, "async", func(s *api.Server) { ingSrv = s },
		config.Destination{Name: "sink", Type: config.TypeBlackhole}, config.Destination{Name: "sink2", Type: config.TypeBlackhole})
	publishIngestor(t, sh, "ing-a", "sink", "sink2")
	cmds, err := cluster.NewCommands(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	r := &cluster.Runner{
		C: cmds, Ingestor: "ing-a", Exec: app.NewExecutor(func() *app.Core { return ingSrv.Core }),
		Poll: 5 * time.Millisecond,
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go r.Run(ctx)
	ls, err := cluster.NewLiveStore(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	publish := func() {
		if err := ls.Publish(t.Context(), &cluster.Live{
			Instance: "ing-a", Boot: "b1", Updated: time.Now().UTC(), Pipeline: ingSrv.PipelineParts(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	var mainSrv *api.Server
	ts := mainAPI(t, sh, func(s *api.Server) {
		mainSrv = s
		s.Live = cluster.NewLiveView(ls, time.Millisecond, time.Minute)
		s.Remote = &cluster.Remote{C: cmds, View: s.Cluster, Poll: 5 * time.Millisecond}
		s.Replays = &replay.Manager{P: s.P, Caps: s.P.Captures}
		s.Loads = &loadgen.Manager{P: s.P}
	})
	// Main has a capture with 3 spans (the analyzers saved it).
	if _, err := exportTraces(t, ing2.grpcAddr, sampleTraces()); err != nil {
		t.Fatal(err)
	}
	var recs []*capture.Record
	eventually(t, "the spans in the tail", func() bool {
		_, recs, _ = ing2.p.Captures.Items("tail-traces", "", time.Time{}, time.Time{})
		return len(recs) > 0
	})
	slices.Reverse(recs)
	info, err := mainSrv.P.Captures.Import(capture.Definition{Name: "c", Signal: model.Traces}, recs, capture.Counts{},
		capture.Imported{Bundled: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	base := ts.URL + "/api/v1"

	var tpl struct {
		OTLP string `json:"otlp"`
	}
	getJSON(t, ing2.api.URL+"/api/v1/compose/template?signal=traces", &tpl)
	code, out := postJSON(t, base+"/loads", map[string]any{
		"signal": "traces", "otlp": tpl.OTLP, "rate": 50, "duration_s": 30, "target": map[string]any{"destination": "sink"},
	})
	var load loadgen.Status
	if code != http.StatusOK || json.Unmarshal(out, &load) != nil || load.Ingestor != "ing-a" || load.ID == "" {
		t.Fatalf("load %d %s", code, out)
	}
	code, out = postJSON(t, base+"/replays", map[string]any{"capture": info.ID, "destination": "sink", "loops": 1})
	var rep replay.Status
	if code != http.StatusOK || json.Unmarshal(out, &rep) != nil || rep.Ingestor != "ing-a" {
		t.Fatalf("replay %d %s", code, out)
	}
	if rep.Spec.Capture != info.ID {
		t.Errorf("the replay shows the capture %q, want the one of Main", rep.Spec.Capture)
	}
	code, out = postJSON(t, base+"/compare", map[string]any{"capture": info.ID, "destinations": []string{"sink", "sink2"}})
	var cmp compare.Result
	if code != http.StatusOK || json.Unmarshal(out, &cmp) != nil || cmp.Ingestor != "ing-a" || cmp.Items != len(recs) {
		t.Fatalf("compare %d %s", code, out)
	}
	if code, out := postJSON(t, base+"/cluster/instances/ing-a/reload", nil); code != http.StatusForbidden {
		t.Errorf("a reload by a user who is no traffic editor: %d %s", code, out)
	}
	// The runs show from the live record; Main stops the load.
	publish()
	var loads struct {
		Loads []loadgen.Status `json:"loads"`
	}
	eventually(t, "the load in the list of Main", func() bool {
		return getStatus(t, base+"/loads", &loads) == http.StatusOK && len(loads.Loads) == 1
	})
	if loads.Loads[0].Ingestor != "ing-a" {
		t.Errorf("loads %+v", loads.Loads)
	}
	code, out = postJSON(t, base+"/loads/"+load.ID+"/stop", nil)
	if code != http.StatusOK || !strings.Contains(string(out), `"ingestor":"ing-a"`) {
		t.Fatalf("stop %d %s", code, out)
	}
	if st, err := ingSrv.Loads.Get(load.ID); err != nil || st.State == loadgen.StateRunning {
		t.Errorf("the load still runs: %+v %v", st, err)
	}
	var audit struct {
		Records []cluster.AuditRecord `json:"records"`
	}
	// The ingestor writes the audit record after the result.
	for _, k := range []string{cluster.KindLoadStart, cluster.KindReplayStart, cluster.KindCompare, cluster.KindRunStop} {
		eventually(t, "the audit record of "+k, func() bool {
			getStatus(t, base+"/cluster/commands", &audit)
			return slices.ContainsFunc(audit.Records, func(a cluster.AuditRecord) bool { return a.Kind == k })
		})
	}
	// The imported items do not stay on the ingestor.
	for _, c := range ingSrv.P.Captures.List(model.Traces) {
		if c.Name == "Command of Main" {
			t.Errorf("capture %s kept", c.ID)
		}
	}
}

// publishIngestor publishes a running ingestor with the destinations.
func publishIngestor(t *testing.T, sh *shared, id string, dests ...string) {
	t.Helper()
	d := &cluster.IngestorDetails{}
	for _, n := range dests {
		d.Destinations = append(d.Destinations, cluster.Destination{Name: n})
	}
	b, err := json.Marshal(cluster.Details{Ingestor: d})
	if err != nil {
		t.Fatal(err)
	}
	pub, err := registry.NewPublisher(sh.st, registry.Status{
		Tenant: "default", Instance: id, Role: "ingestor", Boot: "boot-1", Started: time.Now().Add(-time.Hour),
		Live: true, Ready: true, State: registry.StateReady, Details: b,
	}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pub.Close(context.Background()) })
	reg, err := registry.NewRegistry(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	// The publisher writes in the background: wait for the first status.
	eventually(t, "the status of "+id, func() bool {
		es, _, err := reg.Load(t.Context(), time.Now())
		return err == nil && slices.ContainsFunc(es, func(e registry.Entry) bool { return e.Instance == id })
	})
}
