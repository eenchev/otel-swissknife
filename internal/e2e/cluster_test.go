package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/registry"
	"github.com/eenchev/otel-swissknife/internal/semconv"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// mainAPI is the API of a Main process with the cluster view of sh.
func mainAPI(t *testing.T, sh *shared, mut ...func(*api.Server)) *httptest.Server {
	t.Helper()
	fwd, err := forwarder.NewManager("primary", nil)
	if err != nil {
		t.Fatal(err)
	}
	caps := capture.NewManager(10, "")
	p := pipeline.New(stats.NewRegistry(), caps, fwd, 10, 1)
	t.Cleanup(func() { p.Close(); fwd.Close() })
	reg, err := registry.NewRegistry(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultFor(config.RoleMain)
	srv := &api.Server{Core: &app.Core{
		P: p, Config: cfg, Registry: &semconv.Store{},
		Cluster: cluster.NewView(reg, sh.ar, nil, time.Millisecond),
	}}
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
	ts := mainAPI(t, sh, func(s *api.Server) {
		s.Config.SharedStorage = &config.SharedStorage{Type: "file", Dir: "/shared"}
		s.Config.KafkaLog = &config.KafkaLog{Topic: "events"}
		s.Config.Cluster.ShowGone = config.Duration(time.Hour)
	})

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
		Interval      time.Duration             `json:"status_interval_ns"`
		ShowGone      time.Duration             `json:"show_gone_ns"`
		Storage       config.StorageIdentity    `json:"storage"`
		KafkaTopic    string                    `json:"kafka_topic"`
	}
	getStatus(t, ts.URL+"/api/v1/cluster", &sum)
	if sum.KafkaTopic != "events" {
		t.Errorf("kafka topic %q", sum.KafkaTopic)
	}
	if sum.ShowGone != time.Hour || sum.Storage != (config.StorageIdentity{Type: "file", Dir: "/shared"}) {
		t.Errorf("show_gone %s, storage %+v", sum.ShowGone, sum.Storage)
	}
	if sum.Interval <= 0 || sum.Interval != got.Interval {
		t.Errorf("status interval %s, want the one of the instance, %s", sum.Interval, got.Interval)
	}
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

	// A normal stop is no failure: it does not count as offline.
	if err := pub.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the stopped ingestor", func() bool {
		sum.Instances = nil
		getStatus(t, ts.URL+"/api/v1/cluster", &sum)
		return sum.Instances["ingestor"]["stopped"] == 1 && sum.Instances["ingestor"]["offline"] == 0
	})
}

func TestClusterOffOutsideMain(t *testing.T) {
	fwd, _ := forwarder.NewManager("primary", nil)
	p := pipeline.New(stats.NewRegistry(), capture.NewManager(10, ""), fwd, 10, 1)
	t.Cleanup(func() { p.Close(); fwd.Close() })
	ts := httptest.NewServer((&api.Server{Core: &app.Core{P: p, Config: config.Default(), Registry: &semconv.Store{}}}).Handler())
	t.Cleanup(ts.Close)
	if code := getStatus(t, ts.URL+"/api/v1/cluster", nil); code != http.StatusNotFound {
		t.Errorf("cluster in standalone: %d", code)
	}
}

// Main tests a destination and reads its batches through the ingestor
// that has it, and lists the audit record of each command.
func TestMainDestinationCommands(t *testing.T) {
	sh := newShared(t)
	var ingSrv *api.Server
	startWith(t, "primary", func(s *api.Server) { ingSrv = s }, config.Destination{Name: "sink", Type: config.TypeBlackhole})
	publishIngestor(t, sh, "ing-a", "sink")
	cmds, err := cluster.NewCommands(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	r := &cluster.Runner{C: cmds, Ingestor: "ing-a", Exec: app.NewExecutor(func() *app.Core { return ingSrv.Core }), Poll: 5 * time.Millisecond}
	testutil.Background(t, r.Run)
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
	if code, out := postJSON(t, base+"/destinations/nope/test", nil); code != http.StatusNotFound {
		t.Errorf("unknown destination %d %s", code, out)
	}
	var audit struct {
		Records []cluster.AuditRecord `json:"records"`
	}
	// The ingestor writes the audit record after the result: wait for it.
	eventually(t, "2 audit records", func() bool {
		return getStatus(t, base+"/cluster/commands", &audit) == http.StatusOK && len(audit.Records) >= 2
	})
	if len(audit.Records) < 2 || audit.Records[0].Kind != cluster.KindDestinationTest ||
		audit.Records[0].Actor != "anonymous" || audit.Records[0].Status != cluster.StatusOK {
		t.Errorf("audit %+v", audit.Records)
	}
}
