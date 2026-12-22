package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/analyzer"
	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/registry"
	"github.com/eenchev/otel-swissknife/internal/selftel"
)

// allOff switches off every self-metric group that can be switched off.
func allOff() config.SelfMetrics {
	c := config.SelfMetrics{Groups: map[string]bool{}}
	for _, g := range config.MetricGroups {
		if !g.Always {
			c.Groups[g.Name] = false
		}
	}
	return c
}

// failFirst refuses the first event: the analyzer counts it as bad.
type failFirst struct{ n atomic.Int32 }

func (h *failFirst) Handle(_ *ingest.Event, _ analyzer.Work) error {
	if h.n.Add(1) == 1 {
		return errors.New("bad event")
	}
	return nil
}

func (*failFirst) Deliver([]flow.Delivery, func(string) bool) {}

func (*failFirst) Sync() error { return nil }

// The operational state that Main shows (health, backlog, bad events,
// lag) does not come from the self-metrics: with all optional groups off
// in every process, Main still shows it, and /metrics has none of it.
func TestClusterStateWithoutSelfMetrics(t *testing.T) {
	sh := newShared(t)
	off := selftel.NewGroups(allOff())
	var srv *api.Server
	ts := mainAPI(t, sh, func(s *api.Server) { s.SelfMetrics, srv = off, s })
	in := startIngestor(t, sh)
	for range 2 {
		if _, err := exportTraces(t, in.addr[receiver.GRPC], sampleTraces()); err != nil {
			t.Fatal(err)
		}
	}
	var sum struct {
		PendingEvents int      `json:"pending_events"`
		Warnings      []string `json:"warnings"`
	}
	eventually(t, "the backlog of 2 events", func() bool {
		return getStatus(t, ts.URL+"/api/v1/cluster", &sum) == http.StatusOK && sum.PendingEvents == 2
	})
	// No analyzer runs yet: Main warns, with the backlog (the ingestor of
	// this test publishes no status).
	if !strings.Contains(strings.Join(sum.Warnings, "\n"), "No analyzer is running: 2 events wait") {
		t.Errorf("warnings %q", sum.Warnings)
	}

	an := analyzer.New(sh.ar, archive.Instance{ID: "ana-a", Boot: "boot-1"}, &failFirst{},
		analyzer.Config{Poll: 10 * time.Millisecond, CommitEvery: 10 * time.Millisecond})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { an.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	eventually(t, "1 bad and 1 handled event", func() bool {
		return an.Stats.Failed.Load() == 1 && an.Stats.Events.Load() == 1
	})
	publishAnalyzer(t, sh, an)

	var page struct {
		Instances []cluster.Instance `json:"instances"`
	}
	eventually(t, "the analyzer in the registry", func() bool {
		return getStatus(t, ts.URL+"/api/v1/cluster/instances?role=analyzer", &page) == http.StatusOK &&
			len(page.Instances) == 1
	})
	got := page.Instances[0]
	if got.Health != registry.HealthUp || got.Details == nil || got.Details.Analyzer == nil ||
		got.Details.Analyzer.Bad != 1 || got.Details.Analyzer.Events != 1 || len(got.Details.Analyzer.Leases) == 0 {
		t.Fatalf("analyzer %+v", got)
	}
	if b := got.Details.Analyzer.RecentBad; len(b) != 1 || b[0].ID == "" || b[0].Error == "" {
		t.Errorf("recent bad events on Main %+v", b)
	}
	for _, f := range srv.SelfMetricFamilies() {
		if strings.HasPrefix(f.Name, "otel_swissknife_analyzer_") || strings.HasPrefix(f.Name, "otel_swissknife_cluster_") {
			t.Errorf("family %s with its group off", f.Name)
		}
	}
}

// publishAnalyzer publishes the status of an as the analyzer role does.
func publishAnalyzer(t *testing.T, sh *shared, an *analyzer.Analyzer) {
	t.Helper()
	b, err := json.Marshal(cluster.Details{Analyzer: cluster.AnalyzerOf(an)})
	if err != nil {
		t.Fatal(err)
	}
	pub, err := registry.NewPublisher(sh.st, registry.Status{
		Tenant: "default", Instance: "ana-a", Role: config.RoleAnalyzer, Boot: "boot-1", Started: time.Now(),
		Live: true, Ready: true, State: registry.StateReady, Details: b, SelfMetrics: allOff().Resolved(),
	}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pub.Close(context.Background()) })
}

// What Main cannot do yet gives an error that tells what to do, never an
// empty or a false answer.
func TestMainRefusesWhatItCannotDo(t *testing.T) {
	sh := newShared(t)
	ls, err := cluster.NewLiveStore(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	var ing *api.Server // for the pipeline that the simulation reads
	startWith(t, "primary", func(s *api.Server) { ing = s })
	if err := ls.Publish(t.Context(), &cluster.Live{
		Instance: "ing-a", Boot: "b1", Updated: time.Now(), Pipeline: ing.PipelineParts(),
	}); err != nil {
		t.Fatal(err)
	}
	base := mainAPI(t, sh, func(s *api.Server) {
		s.Live = cluster.NewLiveView(ls, time.Millisecond, time.Minute)
		s.Config.SharedStorage = &config.SharedStorage{SettingsEditors: []string{"anonymous"}}
	}).URL + "/api/v1"
	const noTail = "no live tails"
	for _, c := range []struct {
		method, path string
		body         any
		want         string
	}{
		{http.MethodPost, "/processors/preview", map[string]any{"signal": "traces"}, noTail},
		{http.MethodPost, "/pipeline/simulate", map[string]any{"draft": ""}, noTail},
		{http.MethodPost, "/sampling/simulate", map[string]any{"policies": "[{name: a, type: always_sample}]"}, noTail},
		{http.MethodPost, "/traces/spanmetrics", map[string]any{}, noTail},
		{http.MethodGet, "/profiles/flame", nil, noTail},
		{http.MethodGet, "/profiles/functions", nil, noTail},
		{http.MethodGet, "/captures/tail-traces/items", nil, noTail},
		{http.MethodGet, "/arrow", nil, "Arrow sizes"},
		{http.MethodDelete, "/arrow", nil, "Arrow sizes"},
		{http.MethodDelete, "/map", nil, "cannot remove the pipeline map"},
		{http.MethodGet, "/collector-config", nil, "no pipeline"},
		{http.MethodPut, "/settings", map[string]any{"service_attributes": []string{"app.name"}}, "service_attributes"},
	} {
		b, err := json.Marshal(c.body)
		if err != nil {
			t.Fatal(err)
		}
		req, _ := http.NewRequestWithContext(t.Context(), c.method, base+c.path, bytes.NewReader(b))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		out, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(out), c.want) {
			t.Errorf("%s %s: %d %s, want 400 with %q", c.method, c.path, resp.StatusCode, out, c.want)
		}
	}
}

// Main receives nothing: it lists no live tails, and only the self-metric
// groups of its role.
func TestMainListsOnlyItsViews(t *testing.T) {
	ts := mainAPI(t, newShared(t))
	var caps struct {
		Captures []struct {
			Tail bool `json:"tail"`
		} `json:"captures"`
	}
	getStatus(t, ts.URL+"/api/v1/captures", &caps)
	for _, c := range caps.Captures {
		if c.Tail {
			t.Error("Main lists a live tail")
		}
	}
	var groups struct {
		Groups []struct {
			Name string `json:"name"`
		} `json:"groups"`
	}
	getStatus(t, ts.URL+"/api/v1/self-metrics", &groups)
	if len(groups.Groups) != len(config.GroupsOf(config.RoleMain)) {
		t.Errorf("groups %+v", groups.Groups)
	}
}
