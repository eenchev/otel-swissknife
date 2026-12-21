package e2e

import (
	"encoding/hex"
	"testing"
	"time"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// thirtyTraces is one export request with 30 traces of 2 spans.
func thirtyTraces() []*tracepb.Span {
	var spans []*tracepb.Span
	for i := 1; i <= 30; i++ {
		spans = append(spans, testutil.Span(byte(i), 1, 0, "root", 0, 1, false),
			testutil.Span(byte(i), 2, 1, "child", 0, 1, false))
	}
	return spans
}

// Several ingestors behind a load balancer that routes by trace id (as
// the Collector loadbalancing exporter with routing_key traceID does):
// each ingestor writes its own streams to one shared archive, a trace
// stays with one ingestor, and the reader gets every span once, with the
// identity of the ingestor that received it.
func TestIngestBehindLoadBalancer(t *testing.T) {
	sh := newShared(t)
	ids := []string{"ing-0", "ing-1", "ing-2"}
	eps := make([]string, 0, len(ids))
	for _, id := range ids {
		eps = append(eps, startIngestorAs(t, sh, id, nil).addr[receiver.GRPC])
	}
	lb := start(t, "primary", config.Destination{
		Name: "ingestors", Protocol: "grpc", TLS: config.TLS{Insecure: true}, Primary: true,
		Timeout: config.Duration(2 * time.Second), LoadBalance: &config.LoadBalance{Endpoints: eps},
	})
	if _, err := exportTraces(t, lb.grpcAddr, testutil.Traces("svc", thirtyTraces()...)); err != nil {
		t.Fatal(err)
	}
	wk := startReader(t, sh)
	var spans int
	eventually(t, "60 spans in the archive", func() bool {
		spans = 0
		for _, ev := range wk.all(t) {
			spans += ev.Items
		}
		return spans >= 60
	})
	if spans != 60 {
		t.Errorf("%d spans in the archive, want 60", spans)
	}
	byTrace, used := map[string]string{}, map[string]bool{}
	for _, ev := range wk.all(t) {
		req := model.NewRequest(model.Traces)
		if err := proto.Unmarshal(ev.Canonical, req); err != nil {
			t.Fatal(err)
		}
		used[ev.Ingestor] = true
		for _, id := range traceIDs(req) {
			if prev, ok := byTrace[id]; ok && prev != ev.Ingestor {
				t.Errorf("trace %s at %s and %s", id, prev, ev.Ingestor)
			}
			byTrace[id] = ev.Ingestor
		}
	}
	if len(byTrace) != 30 || len(used) < 2 {
		t.Errorf("%d traces, %d ingestors used", len(byTrace), len(used))
	}
	streams := map[string]bool{}
	for p := range sh.ar.Partitions() {
		ss, err := sh.ar.Streams(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range ss {
			streams[s.Ingestor] = true
		}
	}
	if len(streams) != len(used) {
		t.Errorf("streams of %v, events of %v", streams, used)
	}
}

// An ingestor forwards with its own load-balanced destination: the
// backends get every span, a trace stays with one backend, and each
// request is in the archive before the client gets its answer.
func TestIngestorLoadBalancedDestination(t *testing.T) {
	backends := []*node{start(t, "async"), start(t, "async")}
	sh := newShared(t)
	in := startIngestorAs(t, sh, "ing-a", nil, config.Destination{
		Name: "backends", Protocol: "grpc", TLS: config.TLS{Insecure: true}, Primary: true,
		Timeout:     config.Duration(2 * time.Second),
		LoadBalance: &config.LoadBalance{Endpoints: []string{backends[0].grpcAddr, backends[1].grpcAddr}},
	})
	if _, err := exportTraces(t, in.addr[receiver.GRPC], testutil.Traces("svc", thirtyTraces()...)); err != nil {
		t.Fatal(err)
	}
	wk := startReader(t, sh)
	ev := wk.event(t, ingest.ProtocolOTLP, ingest.EncodingProtobuf)
	if ev.Items != 60 {
		t.Errorf("archived %d spans, want 60", ev.Items)
	}
	total := func() (n uint64) {
		for _, b := range backends {
			n += b.p.Stats.Get(model.Traces).Summary().Items
		}
		return n
	}
	eventually(t, "60 spans at the backends", func() bool { return total() == 60 })
	for i, b := range backends {
		if b.p.Stats.Get(model.Traces).Summary().Items == 0 {
			t.Errorf("backend %d got nothing", i)
		}
	}
}

// traceIDs gives the hex trace id of each span in req.
func traceIDs(req proto.Message) []string {
	var ids []string
	for _, rs := range req.(*coltracepb.ExportTraceServiceRequest).GetResourceSpans() {
		for _, ss := range rs.GetScopeSpans() {
			for _, s := range ss.GetSpans() {
				ids = append(ids, hex.EncodeToString(s.GetTraceId()))
			}
		}
	}
	return ids
}
