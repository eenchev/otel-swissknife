package capture

import (
	"fmt"
	"testing"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

// BenchmarkRefresh is one refresh of Main with a capture of 20,000 items,
// after each analyzer saved 5,000 new items.
func BenchmarkRefresh(b *testing.B) {
	for _, analyzers := range []int{2, 8, 24} {
		b.Run(fmt.Sprintf("analyzers=%d", analyzers), func(b *testing.B) {
			r := newLimitRig(b, Limits{MaxItems: 20_000})
			var ms []*Manager
			for i := range analyzers {
				ms = append(ms, r.analyzer(fmt.Sprintf("an-%02d", i)))
			}
			spans := make([]*tracepb.Span, 500)
			for i := range spans {
				spans[i] = spanNamed(fmt.Sprintf("c-%d", i))
			}
			save := func(requests int) {
				for _, m := range ms {
					for range requests {
						offerTraces(m, flowReq(), spans...)
					}
					mustSave(b, m)
				}
			}
			save(40)
			mustRefresh(b, r.main)
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				save(10)
				b.StartTimer()
				mustRefresh(b, r.main)
			}
		})
	}
}
