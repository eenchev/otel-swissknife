package bridge

import (
	"errors"
	"math"
	"testing"

	"github.com/klauspost/compress/s2"
	"google.golang.org/protobuf/encoding/protowire"
)

func fixedField(n protowire.Number, f float64) func([]byte) []byte {
	return func(b []byte) []byte {
		return protowire.AppendFixed64(protowire.AppendTag(b, n, protowire.Fixed64Type), math.Float64bits(f))
	}
}

func packed(n protowire.Number, vals ...uint64) func([]byte) []byte {
	var p []byte
	for _, v := range vals {
		p = protowire.AppendVarint(p, v)
	}
	return bytesField(n, p)
}

func zz(v int64) uint64 { return protowire.EncodeZigZag(v) }

// A native histogram: schema 0, positive buckets at index 1 and 2 (one
// span) and 4 (after a gap), counts 2, 3, 1 as deltas 2, +1, -2.
func nativeHist() []byte {
	return msg(
		varintField(1, 7), fixedField(3, 12.5), varintField(4, zz(0)), fixedField(5, 0.001), varintField(6, 1),
		bytesField(11, msg(varintField(1, zz(1)), varintField(2, 2))),
		bytesField(11, msg(varintField(1, zz(1)), varintField(2, 1))),
		packed(12, zz(2), zz(1), zz(-2)),
		varintField(15, 1_700_000_000_000),
	)
}

func TestNativeHistogramV1(t *testing.T) {
	ts := msg(
		bytesField(1, msg(bytesField(1, []byte("__name__")), bytesField(2, []byte("latency")))),
		bytesField(1, msg(bytesField(1, []byte("job")), bytesField(2, []byte("api")))),
		bytesField(4, nativeHist()),
	)
	req, st, err := PrometheusRemoteWrite(s2.EncodeSnappy(nil, msg(bytesField(1, ts))), 1<<20, false)
	if err != nil {
		t.Fatal(err)
	}
	m := req.GetResourceMetrics()[0].GetScopeMetrics()[0].GetMetrics()[0]
	dp := m.GetExponentialHistogram().GetDataPoints()[0]
	pos := dp.GetPositive()
	if m.GetName() != "latency" || dp.GetCount() != 7 || dp.GetSum() != 12.5 || dp.GetZeroCount() != 1 ||
		pos.GetOffset() != 0 || len(pos.GetBucketCounts()) != 4 || st.Histograms != 1 {
		t.Fatalf("data point %v stats %v", dp, st)
	}
	want := []uint64{2, 3, 0, 1}
	for i, c := range pos.GetBucketCounts() {
		if c != want[i] {
			t.Errorf("bucket %d = %d, want %d", i, c, want[i])
		}
	}
}

func TestRemoteWriteV2(t *testing.T) {
	sym := func(s string) func([]byte) []byte { return bytesField(4, []byte(s)) }
	// symbols: 0 "", 1 __name__, 2 requests, 3 job, 4 web, 5 trace_id, 6 an id, 7 help, 8 latency, 9 le-free, 10 count
	symbols := make([]func([]byte) []byte, 0, 12)
	symbols = append(symbols,
		sym(""), sym("__name__"), sym("requests"), sym("job"), sym("web"),
		sym("trace_id"), sym("0102030405060708090a0b0c0d0e0f10"), sym("Requests served."), sym("latency"),
		sym("seconds"),
	)
	counter := msg(
		packed(1, 1, 2, 3, 4),
		bytesField(2, msg(fixedField(1, 9), varintField(2, 1_700_000_000_000))),
		bytesField(4, msg(packed(1, 5, 6), fixedField(2, 1), varintField(3, 1_700_000_000_000))),
		bytesField(5, msg(varintField(1, 1), varintField(3, 7))),
	)
	custom := msg(
		varintField(1, 3), fixedField(3, 2), varintField(4, zz(customBuckets)),
		bytesField(11, msg(varintField(1, zz(0)), varintField(2, 3))),
		packed(12, zz(1), zz(0), zz(0)),
		bytesField(16, append(append(protowire.AppendFixed64(nil, math.Float64bits(0.1)),
			protowire.AppendFixed64(nil, math.Float64bits(1))...), nil...)),
	)
	hist := msg(packed(1, 1, 8, 3, 4), bytesField(3, custom), bytesField(5, msg(varintField(4, 9))))
	symbols = append(symbols, bytesField(5, counter), bytesField(5, hist))
	body := msg(symbols...)
	req, st, err := PrometheusRemoteWrite(s2.EncodeSnappy(nil, body), 1<<20, true)
	if err != nil {
		t.Fatal(err)
	}
	ms := req.GetResourceMetrics()[0].GetScopeMetrics()[0].GetMetrics()
	sum := ms[0].GetSum()
	if !sum.GetIsMonotonic() || ms[0].GetDescription() != "Requests served." || sum.GetDataPoints()[0].GetAsDouble() != 9 {
		t.Fatalf("counter %v", ms[0])
	}
	if ex := sum.GetDataPoints()[0].GetExemplars(); len(ex) != 1 || ex[0].GetTraceId()[15] != 0x10 {
		t.Errorf("exemplars %v", ex)
	}
	h := ms[1].GetHistogram().GetDataPoints()[0]
	if ms[1].GetUnit() != "seconds" || len(h.GetExplicitBounds()) != 2 || len(h.GetBucketCounts()) != 3 ||
		h.GetBucketCounts()[0] != 1 || h.GetBucketCounts()[2] != 1 {
		t.Errorf("custom histogram %v %v", ms[1], h)
	}
	if st != (WriteStats{Samples: 1, Histograms: 1, Exemplars: 1}) {
		t.Errorf("stats %v", st)
	}
	bad := msg(sym("a"), bytesField(5, msg(packed(1, 0, 9))))
	if _, _, err := PrometheusRemoteWrite(s2.EncodeSnappy(nil, bad), 1<<20, true); err == nil {
		t.Error("bad symbol reference accepted")
	}
}

// The staleness marker of Prometheus is a data point without a value, not a
// NaN; a NaN of the application stays a NaN.
func TestStaleMarker(t *testing.T) {
	marker := math.Float64frombits(0x7ff0000000000002)
	name := func(n string) func([]byte) []byte {
		return bytesField(1, msg(bytesField(1, []byte("__name__")), bytesField(2, []byte(n))))
	}
	body := msg(
		bytesField(1, msg(name("up"), bytesField(2, msg(fixedField(1, marker), varintField(2, 5))),
			bytesField(2, msg(fixedField(1, math.NaN()), varintField(2, 6))))),
		bytesField(1, msg(name("exp"), bytesField(4, msg(fixedField(3, marker), varintField(15, 5))))),
		bytesField(1, msg(name("custom"), bytesField(4, msg(
			fixedField(3, marker), varintField(4, zz(customBuckets)), varintField(15, 5),
		)))),
	)
	req, _, err := PrometheusRemoteWrite(s2.EncodeSnappy(nil, body), 1<<20, false)
	if err != nil {
		t.Fatal(err)
	}
	ms := req.GetResourceMetrics()[0].GetScopeMetrics()[0].GetMetrics()
	up := ms[0].GetGauge().GetDataPoints()
	if up[0].GetFlags() != noRecordedValue || up[0].GetValue() != nil {
		t.Errorf("marker: %v", up[0])
	}
	if up[1].GetFlags() != 0 || !math.IsNaN(up[1].GetAsDouble()) {
		t.Errorf("NaN: %v", up[1])
	}
	if p := ms[1].GetExponentialHistogram().GetDataPoints()[0]; p.GetFlags() != noRecordedValue || p.Sum != nil {
		t.Errorf("exponential histogram: %v", p)
	}
	if p := ms[2].GetHistogram().GetDataPoints()[0]; p.GetFlags() != noRecordedValue || p.Sum != nil {
		t.Errorf("histogram: %v", p)
	}
}

// A histogram of a few bytes must not ask for GiB of buckets, through a
// long span or a wide gap between two spans.
func TestNativeHistogramBucketLimit(t *testing.T) {
	for name, spans := range map[string][]func([]byte) []byte{
		"length": {bytesField(11, msg(varintField(2, math.MaxUint32)))},
		"gap": {
			bytesField(8, msg(varintField(2, 1))),
			bytesField(8, msg(varintField(1, zz(math.MaxInt32)), varintField(2, 1))),
		},
	} {
		ts := msg(bytesField(4, msg(spans...)))
		_, _, err := PrometheusRemoteWrite(s2.EncodeSnappy(nil, msg(bytesField(1, ts))), 1<<20, false)
		if !errors.Is(err, errBuckets) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
