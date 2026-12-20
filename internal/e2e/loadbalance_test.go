package e2e

import (
	"testing"
	"time"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func TestLoadBalanceByTraceID(t *testing.T) {
	backends := make([]*node, 0, 3)
	eps := make([]string, 0, 3)
	for range 3 {
		b := start(t, "async")
		backends = append(backends, b)
		eps = append(eps, b.grpcAddr)
	}
	d := config.Destination{
		Name: "lb", Protocol: "grpc", TLS: config.TLS{Insecure: true}, Primary: true,
		Timeout: config.Duration(2 * time.Second), LoadBalance: &config.LoadBalance{Endpoints: eps},
	}
	proxy := start(t, "primary", d)

	// 30 traces of 2 spans in one bulk request.
	var spans []*tracepb.Span
	for i := 1; i <= 30; i++ {
		spans = append(spans, testutil.Span(byte(i), 1, 0, "root", 0, 1, false), testutil.Span(byte(i), 2, 1, "child", 0, 1, false))
	}
	if _, err := exportTraces(t, proxy.grpcAddr, testutil.Traces("svc", spans...)); err != nil {
		t.Fatal(err)
	}
	total := func() (n uint64) {
		for _, b := range backends {
			n += b.p.Stats.Get(model.Traces).Summary().Items
		}
		return n
	}
	eventually(t, "all spans at the backends", func() bool { return total() == 60 })
	used := 0
	seen := map[string]int{}
	for i, b := range backends {
		eventually(t, "inspection", func() bool {
			return uint64(tailOf(t, b.p.Captures, model.Traces).Info().Buffered) == b.p.Stats.Get(model.Traces).Summary().Items
		})
		recs := tailOf(t, b.p.Captures, model.Traces).Find(capture.Query{Limit: 1000}).Items
		if len(recs) > 0 {
			used++
		}
		for _, r := range recs {
			if prev, ok := seen[r.TraceID]; ok && prev != i {
				t.Errorf("trace %s split across backends %d and %d", r.TraceID, prev, i)
			}
			seen[r.TraceID] = i
		}
	}
	if used < 2 {
		t.Errorf("only %d of 3 backends used", used)
	}
	if got := proxy.p.Forward.List()[0].Backends; len(got) != 3 {
		t.Errorf("backends %v", got)
	}
}

func TestLoadBalanceRoundRobin(t *testing.T) {
	a, b := start(t, "async"), start(t, "async")
	d := config.Destination{
		Name: "rr", Protocol: "grpc", TLS: config.TLS{Insecure: true},
		Timeout: config.Duration(2 * time.Second), LoadBalance: &config.LoadBalance{Endpoints: []string{a.grpcAddr, b.grpcAddr}, Routing: "round_robin"},
	}
	proxy := start(t, "primary", d)
	for range 4 {
		if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "2 requests each", func() bool {
		return a.p.Stats.Get(model.Traces).Summary().Requests == 2 && b.p.Stats.Get(model.Traces).Summary().Requests == 2
	})
}
