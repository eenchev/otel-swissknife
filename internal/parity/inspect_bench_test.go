package parity

import (
	"os"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// BenchmarkInspect is the work of an analyzer for one request of 500 items,
// from its bytes to the findings and the captures. OSK_BENCH_CAPTURE=1 also
// captures the items.
func BenchmarkInspect(b *testing.B) {
	for _, sig := range model.AllSignals {
		b.Run(string(sig), func(b *testing.B) {
			bodies := make([][]byte, 0, 100)
			for r := range 100 {
				raw, err := proto.Marshal(perfBody(sig, r, 500, 100))
				if err != nil {
					b.Fatal(err)
				}
				bodies = append(bodies, raw)
			}
			cm := capture.NewManager(200, "")
			if err := cm.SampleTails(200, 5*time.Second); err != nil { // as an analyzer
				b.Fatal(err)
			}
			if os.Getenv("OSK_BENCH_CAPTURE") != "" {
				d := capture.Definition{ID: "c", Signal: sig, Limits: capture.Limits{MaxItems: 100_000}}
				if _, err := cm.Create(d); err != nil {
					b.Fatal(err)
				}
			}
			fm, err := forwarder.NewManager("", nil)
			if err != nil {
				b.Fatal(err)
			}
			p := pipeline.New(stats.NewRegistry(), cm, fm, 100, 1)
			defer p.Close()
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				raw := bodies[i%len(bodies)]
				i++
				msg, release, err := model.Borrow(sig, raw)
				if err != nil {
					b.Fatal(err)
				}
				p.Handle(sig, msg, raw, pipeline.Meta{
					Transport: "grpc", Size: len(raw), NoForward: true, Inline: true, Received: time.Now(),
				})
				release()
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/500, "ns/item")
		})
	}
}
