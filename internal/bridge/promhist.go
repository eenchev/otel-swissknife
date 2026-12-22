package bridge

import (
	"errors"
	"math"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/encoding/protowire"
)

// customBuckets is the native histogram schema for explicit bounds.
const customBuckets = -53

type promSpan struct {
	offset int32
	length uint32
}

// promHist is a native histogram (prometheus Histogram, the same field
// numbers in 1.0 and 2.0).
type promHist struct {
	count, zeroCount, sum, zeroThreshold float64
	schema                               int32
	pos, neg                             []promSpan
	posDeltas, negDeltas                 []int64   // integer histograms
	posCounts, negCounts                 []float64 // float histograms
	custom                               []float64
	ms                                   int64
}

func (h *promHist) scalar(num protowire.Number, x uint64) {
	switch int(num) {
	case 1, 6: // count_int, zero_count_int
		if num == 1 {
			h.count = float64(x)
		} else {
			h.zeroCount = float64(x)
		}
	case 2:
		h.count = math.Float64frombits(x)
	case 3:
		h.sum = math.Float64frombits(x)
	case 4:
		h.schema = int32(protowire.DecodeZigZag(x)) //nolint:gosec // sint32 on the wire
	case 5:
		h.zeroThreshold = math.Float64frombits(x)
	case 7:
		h.zeroCount = math.Float64frombits(x)
	case 15:
		h.ms = int64(x) //nolint:gosec // int64 on the wire
	}
}

func histogram(b []byte) (promHist, error) {
	var h promHist
	err := fields(b, func(num protowire.Number, typ protowire.Type, v []byte, x uint64) error {
		var err error
		switch int(num) {
		case 8, 11:
			var s promSpan
			s, err = bucketSpan(v)
			if num == 8 {
				h.neg = append(h.neg, s)
			} else {
				h.pos = append(h.pos, s)
			}
		case 9, 12:
			var vals []uint64
			vals, err = repeated(typ, v, x, false)
			for _, d := range vals {
				if num == 9 {
					h.negDeltas = append(h.negDeltas, protowire.DecodeZigZag(d))
				} else {
					h.posDeltas = append(h.posDeltas, protowire.DecodeZigZag(d))
				}
			}
		case 10, 13, 16:
			var vals []uint64
			vals, err = repeated(typ, v, x, true)
			for _, f := range vals {
				switch int(num) {
				case 10:
					h.negCounts = append(h.negCounts, math.Float64frombits(f))
				case 13:
					h.posCounts = append(h.posCounts, math.Float64frombits(f))
				default:
					h.custom = append(h.custom, math.Float64frombits(f))
				}
			}
		default:
			if typ != protowire.BytesType {
				h.scalar(num, x)
			}
		}
		return err
	})
	return h, err
}

// bucketSpan reads BucketSpan{1 sint32 offset, 2 uint32 length}.
func bucketSpan(b []byte) (promSpan, error) {
	var s promSpan
	err := fields(b, func(num protowire.Number, _ protowire.Type, _ []byte, x uint64) error {
		switch int(num) {
		case 1:
			s.offset = int32(protowire.DecodeZigZag(x)) //nolint:gosec // sint32 on the wire
		case 2:
			s.length = uint32(x) //nolint:gosec // uint32 on the wire
		}
		return nil
	})
	return s, err
}

// maxBuckets is the most histogram buckets of one request, with the empty
// ones. A span of a few bytes can ask for 4 billion buckets.
const maxBuckets = 1 << 22

var errBuckets = errors.New("the native histograms have too many buckets")

// checkBuckets adds up the buckets that the spans of a request ask for.
func checkBuckets(series []promSeries) error {
	var n int64
	for i := range series {
		for _, h := range series[i].histograms {
			for _, spans := range [][]promSpan{h.pos, h.neg} {
				for j, s := range spans {
					if j > 0 { // the first offset makes no empty buckets
						n += max(int64(s.offset), 0)
					}
					if n += int64(s.length); n > maxBuckets {
						return errBuckets
					}
				}
			}
		}
	}
	return nil
}

// buckets turns spans plus delta-encoded (integer) or absolute (float)
// counts into the first bucket index and dense counts, gaps as zeros.
func buckets(spans []promSpan, deltas []int64, counts []float64) (first int32, dense []uint64) {
	var idx int32
	var running int64
	k := 0
	for i, s := range spans {
		idx += s.offset
		if i == 0 {
			first = idx
		}
		for range s.length {
			for int32(len(dense)) < idx-first { //nolint:gosec // at most maxBuckets
				dense = append(dense, 0)
			}
			var c uint64
			switch {
			case k < len(deltas):
				running += deltas[k]
				c = uint64(max(running, 0))
			case k < len(counts):
				c = uint64(max(math.Round(counts[k]), 0))
			}
			dense = append(dense, c)
			k++
			idx++
		}
	}
	return first, dense
}

// addStaleHistogram adds a data point without a value, in the kind that the
// metric has. A new metric gets the kind of the schema.
func addStaleHistogram(m *metricspb.Metric, h *promHist, ts uint64, attrs []*commonpb.KeyValue) {
	cumulative := metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE
	if m.Data == nil && h.schema == customBuckets {
		m.Data = &metricspb.Metric_Histogram{Histogram: &metricspb.Histogram{AggregationTemporality: cumulative}}
	}
	if m.Data == nil {
		m.Data = &metricspb.Metric_ExponentialHistogram{
			ExponentialHistogram: &metricspb.ExponentialHistogram{AggregationTemporality: cumulative},
		}
	}
	if hist := m.GetHistogram(); hist != nil {
		hist.DataPoints = append(hist.DataPoints, &metricspb.HistogramDataPoint{
			Attributes: attrs, TimeUnixNano: ts, Flags: noRecordedValue,
		})
		return
	}
	eh := m.GetExponentialHistogram()
	eh.DataPoints = append(eh.DataPoints, &metricspb.ExponentialHistogramDataPoint{
		Attributes: attrs, TimeUnixNano: ts, Flags: noRecordedValue,
	})
}

func addHistogram(m *metricspb.Metric, h *promHist, attrs []*commonpb.KeyValue) {
	cumulative := metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE
	ts := msToNanos(h.ms)
	sum := h.sum
	if stale(sum) {
		addStaleHistogram(m, h, ts, attrs)
		return
	}
	if h.schema == customBuckets {
		if m.Data == nil {
			m.Data = &metricspb.Metric_Histogram{Histogram: &metricspb.Histogram{AggregationTemporality: cumulative}}
		}
		first, dense := buckets(h.pos, h.posDeltas, h.posCounts)
		counts := make([]uint64, len(h.custom)+1)
		for i, c := range dense {
			if j := int(first) + i; j >= 0 && j < len(counts) {
				counts[j] = c
			}
		}
		if hist := m.GetHistogram(); hist != nil {
			hist.DataPoints = append(hist.DataPoints, &metricspb.HistogramDataPoint{
				Attributes: attrs, TimeUnixNano: ts, Count: uint64(h.count), Sum: &sum,
				ExplicitBounds: h.custom, BucketCounts: counts,
			})
		}
		return
	}
	if m.Data == nil {
		m.Data = &metricspb.Metric_ExponentialHistogram{
			ExponentialHistogram: &metricspb.ExponentialHistogram{AggregationTemporality: cumulative},
		}
	}
	eh := m.GetExponentialHistogram()
	if eh == nil {
		return // a series mixing bucket kinds; keep the first kind
	}
	// Prometheus bucket i covers (base^(i-1), base^i]; OTLP bucket i
	// covers (base^i, base^(i+1)]: OTLP index = Prometheus index - 1.
	pf, pd := buckets(h.pos, h.posDeltas, h.posCounts)
	nf, nd := buckets(h.neg, h.negDeltas, h.negCounts)
	eh.DataPoints = append(eh.DataPoints, &metricspb.ExponentialHistogramDataPoint{
		Attributes: attrs, TimeUnixNano: ts, Count: uint64(h.count), Sum: &sum, Scale: h.schema,
		ZeroCount: uint64(h.zeroCount), ZeroThreshold: h.zeroThreshold,
		Positive: &metricspb.ExponentialHistogramDataPoint_Buckets{Offset: pf - 1, BucketCounts: pd},
		Negative: &metricspb.ExponentialHistogramDataPoint_Buckets{Offset: nf - 1, BucketCounts: nd},
	})
}
