package findstore

import (
	"encoding/binary"
	"fmt"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/cardinality"
)

// BenchmarkCommit measures one commit of a partition with a full
// cardinality share: 500 metrics with 2000 series each (1M series), and
// full PII and check tables. It reports the snapshot size.
func BenchmarkCommit(b *testing.B) {
	e := newEnv(&testing.T{})
	st, err := New(e.st, "default", newPipe(&testing.T{}), 4)
	if err != nil {
		b.Fatal(err)
	}
	l := lease(0, 1, "an-a")
	if _, _, err := st.Claim(b.Context(), l); err != nil {
		b.Fatal(err)
	}
	d := st.Detectors(0)
	card := cardinality.State{Metrics: map[string]cardinality.MetricState{}}
	for m := range 500 {
		ms := cardinality.MetricState{Type: "sum", Points: 1e6}
		for i := range 2000 {
			ms.Series = binary.LittleEndian.AppendUint64(ms.Series, uint64(m)<<32|uint64(i)*0x9E3779B97F4A7C15>>32)
		}
		for k := range 5 {
			vals := map[string]uint64{}
			for v := range 100 {
				vals[fmt.Sprint("value-", v)] = 10
			}
			ms.Keys = append(ms.Keys, cardinality.KeyState{Key: fmt.Sprint("key-", k), Values: vals})
		}
		card.Metrics[fmt.Sprint("metric.", m)] = ms
	}
	d.Cardinality.Restore(card)
	pos := map[archive.Stream]uint64{stream: 1}
	b.ResetTimer()
	for b.Loop() {
		if err := st.Commit(b.Context(), l, pos); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	c, _, _, _ := ReadCommit(b.Context(), e.st, st.commitKey(0))
	o, err := e.st.Head(b.Context(), c.Snapshot)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportMetric(float64(o.Size)/(1<<20), "MiB/snapshot")
}
