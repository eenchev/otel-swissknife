package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/conntest"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/registry"
	"github.com/eenchev/otel-swissknife/internal/semconv"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// mainAPI is the API of a Main process with the cluster view of sh.
func mainAPI(t *testing.T, sh *shared, mut ...func(*api.Server)) *httptest.Server {
	t.Helper()
	fwd, err := forwarder.NewManager("primary", nil)
	if err != nil {
		t.Fatal(err)
	}
	p := pipeline.New(stats.NewRegistry(), capture.NewManager(10, ""), fwd, 10, 1)
	t.Cleanup(func() { p.Close(); fwd.Close() })
	reg, err := registry.NewRegistry(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultFor(config.RoleMain)
	srv := &api.Server{P: p, Config: cfg, Registry: &semconv.Store{}, Cluster: cluster.NewView(reg, sh.ar, time.Millisecond)}
	for _, m := range mut {
		m(srv)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func getStatus(t *testing.T, url string, v any) int {
	t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, url, http.NoBody)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if v != nil {
		_ = json.NewDecoder(resp.Body).Decode(v)
	}
	return resp.StatusCode
}

// An ingestor publishes its status to the shared storage; Main lists it,
// with its details, and the partitions with their backlog. Main never
// calls the ingestor.
func TestClusterView(t *testing.T) {
	sh := newShared(t)
	in := startIngestor(t, sh)
	if _, err := exportTraces(t, in.addr["grpc"], sampleTraces()); err != nil {
		t.Fatal(err)
	}
	d := cluster.Details{Ingestor: cluster.IngestorOf(in.recv.Status(), nil, nil)}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := registry.NewPublisher(sh.st, registry.Status{
		Tenant: "default", Instance: "ing-a", Role: "ingestor", Boot: "boot-1", Started: time.Now(),
		Live: true, Ready: true, State: registry.StateReady, Details: b,
	}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pub.Close(context.Background()) })
	ts := mainAPI(t, sh)

	var page struct {
		Total     int                `json:"total"`
		Instances []cluster.Instance `json:"instances"`
	}
	eventually(t, "the ingestor in the registry", func() bool {
		return getStatus(t, ts.URL+"/api/v1/cluster/instances?role=ingestor", &page) == http.StatusOK && page.Total == 1
	})
	got := page.Instances[0]
	if got.Health != registry.HealthUp || got.Details == nil || got.Details.Ingestor == nil ||
		len(got.Details.Ingestor.Receivers) == 0 {
		t.Errorf("instance %+v", got)
	}
	var sum struct {
		Instances     map[string]map[string]int `json:"instances"`
		Partitions    int                       `json:"partitions"`
		PendingEvents int                       `json:"pending_events"`
		Warnings      []string                  `json:"warnings"`
	}
	getStatus(t, ts.URL+"/api/v1/cluster", &sum)
	if sum.Instances["ingestor"]["up"] != 1 || sum.Partitions != 4 ||
		sum.PendingEvents != 1 || len(sum.Warnings) != 1 || !strings.HasPrefix(sum.Warnings[0], "No analyzer") {
		t.Errorf("summary %+v", sum)
	}
	var boots []cluster.Instance
	if code := getStatus(t, ts.URL+"/api/v1/cluster/instances/ing-a", &boots); code != http.StatusOK || len(boots) != 1 {
		t.Errorf("instance ing-a: %d %+v", code, boots)
	}
	if code := getStatus(t, ts.URL+"/api/v1/cluster/instances/nope", nil); code != http.StatusNotFound {
		t.Errorf("unknown instance: %d", code)
	}
	var parts struct {
		Partitions []cluster.Partition `json:"partitions"`
	}
	getStatus(t, ts.URL+"/api/v1/cluster/partitions", &parts)
	if len(parts.Partitions) != 4 {
		t.Errorf("partitions %+v", parts)
	}
}

func TestClusterOffOutsideMain(t *testing.T) {
	fwd, _ := forwarder.NewManager("primary", nil)
	p := pipeline.New(stats.NewRegistry(), capture.NewManager(10, ""), fwd, 10, 1)
	t.Cleanup(func() { p.Close(); fwd.Close() })
	ts := httptest.NewServer((&api.Server{P: p, Config: config.Default(), Registry: &semconv.Store{}}).Handler())
	t.Cleanup(ts.Close)
	if code := getStatus(t, ts.URL+"/api/v1/cluster", nil); code != http.StatusNotFound {
		t.Errorf("cluster in standalone: %d", code)
	}
}

// e2eExec runs the destination commands on the forwarder of a test
// ingestor, as the ingestor role does.
type e2eExec struct{ fwd *forwarder.Manager }

func (e2eExec) Send(context.Context, compose.SendRequest) (*compose.Result, error) {
	return nil, errors.New("not in this test")
}

func (e e2eExec) TestDestination(ctx context.Context, name string) (any, error) {
	d, ok := e.fwd.Config(name)
	if !ok {
		return nil, forwarder.ErrNotFound
	}
	return conntest.Run(ctx, d), nil
}

func (e e2eExec) DestinationBatches(name string) (any, error) {
	b, err := e.fwd.Batches(name)
	return map[string]any{"batches": b}, err
}

// Main tests a destination and reads its batches through the ingestor
// that has it, and lists the audit record of each command.
func TestMainDestinationCommands(t *testing.T) {
	sh := newShared(t)
	fwd, err := forwarder.NewManager("primary", []config.Destination{{Name: "sink", Type: config.TypeBlackhole}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fwd.Close)
	d := cluster.Details{Ingestor: &cluster.IngestorDetails{Destinations: []cluster.Destination{{Name: "sink"}}}}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := registry.NewPublisher(sh.st, registry.Status{
		Tenant: "default", Instance: "ing-a", Role: "ingestor", Boot: "boot-1", Started: time.Now().Add(-time.Hour),
		Live: true, Ready: true, State: registry.StateReady, Details: b,
	}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pub.Close(context.Background()) })
	cmds, err := cluster.NewCommands(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	r := &cluster.Runner{C: cmds, Ingestor: "ing-a", Exec: e2eExec{fwd}, Poll: 5 * time.Millisecond}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go r.Run(ctx)
	ts := mainAPI(t, sh, func(s *api.Server) {
		s.Remote = &cluster.Remote{C: cmds, View: s.Cluster, Poll: 5 * time.Millisecond}
	})
	base := ts.URL + "/api/v1"
	var batches struct {
		Ingestor string `json:"ingestor"`
	}
	eventually(t, "the batches through ing-a", func() bool {
		return getStatus(t, base+"/destinations/sink/batches", &batches) == http.StatusOK && batches.Ingestor == "ing-a"
	})
	code, out := postJSON(t, base+"/destinations/sink/test", nil)
	if code != http.StatusOK || !strings.Contains(string(out), `"ingestor":"ing-a"`) {
		t.Fatalf("test %d %s", code, out)
	}
	if code, out := postJSON(t, base+"/destinations/nope/test", nil); code != http.StatusBadRequest {
		t.Errorf("unknown destination %d %s", code, out)
	}
	var audit struct {
		Records []cluster.AuditRecord `json:"records"`
	}
	getStatus(t, base+"/cluster/commands", &audit)
	if len(audit.Records) < 2 || audit.Records[0].Kind != cluster.KindDestinationTest ||
		audit.Records[0].Actor != "anonymous" || audit.Records[0].Status != cluster.StatusOK {
		t.Errorf("audit %+v", audit.Records)
	}
}
