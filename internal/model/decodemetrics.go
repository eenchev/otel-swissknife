package model

import (
	"encoding/binary"
	"math"

	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
)

func (d *decoder) resourceMetrics(b []byte) *metricspb.ResourceMetrics {
	r := d.mem.resMetrics.one()
	r.ScopeMetrics = repeated(d, &d.mem.scopeMetrics, b, 2)
	d.container(b, &r.SchemaUrl,
		func(b []byte) { set(d, &r.Resource, d.resource(b)) },
		func(b []byte) { r.ScopeMetrics = append(r.ScopeMetrics, d.scopeMetrics(b)) })
	return r
}

func (d *decoder) scopeMetrics(b []byte) *metricspb.ScopeMetrics {
	s := d.mem.scopeMetrics.one()
	s.Metrics = repeated(d, &d.mem.metrics, b, 2)
	d.container(b, &s.SchemaUrl,
		func(b []byte) { set(d, &s.Scope, d.scope(b)) },
		func(b []byte) { s.Metrics = append(s.Metrics, d.metric(b)) })
	return s
}

func (d *decoder) metric(b []byte) *metricspb.Metric {
	m := d.mem.metrics.one()
	kvs := d.attrs(b, 12)
	for c := d.read(b); c.next(); {
		switch c.tag {
		case 1<<3 | bytesT:
			m.Name = c.str()
		case 2<<3 | bytesT:
			m.Description = c.str()
		case 3<<3 | bytesT:
			m.Unit = c.str()
		case 12<<3 | bytesT:
			kvs.add(&c)
		default:
			if m.Data != nil {
				d.odd = true
				return m
			}
			d.metricData(&c, m)
		}
	}
	m.Metadata = kvs.list
	return m
}

func (d *decoder) metricData(c *cursor, m *metricspb.Metric) {
	switch c.tag {
	case 5<<3 | bytesT:
		m.Data = &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{DataPoints: list(d, &d.mem.numbers, c.s, 1, d.numberPoint)}}
	case 7<<3 | bytesT:
		m.Data = &metricspb.Metric_Sum{Sum: d.sum(c.s)}
	case 9<<3 | bytesT:
		m.Data = &metricspb.Metric_Histogram{Histogram: d.histogram(c.s)}
	case 10<<3 | bytesT:
		m.Data = &metricspb.Metric_ExponentialHistogram{
			ExponentialHistogram: slow(d, c.s, &metricspb.ExponentialHistogram{}),
		}
	case 11<<3 | bytesT:
		m.Data = &metricspb.Metric_Summary{Summary: slow(d, c.s, &metricspb.Summary{})}
	default:
		d.odd = true
	}
}

func (d *decoder) sum(b []byte) *metricspb.Sum {
	s := &metricspb.Sum{DataPoints: repeated(d, &d.mem.numbers, b, 1)}
	for c := d.read(b); c.next(); {
		switch c.tag {
		case 1<<3 | bytesT:
			s.DataPoints = append(s.DataPoints, d.numberPoint(c.s))
		case 2<<3 | varint:
			s.AggregationTemporality = metricspb.AggregationTemporality(c.i32())
		case 3<<3 | varint:
			s.IsMonotonic = c.v != 0
		default:
			d.odd = true
		}
	}
	return s
}

func (d *decoder) histogram(b []byte) *metricspb.Histogram {
	h := &metricspb.Histogram{DataPoints: repeated(d, &d.mem.hists, b, 1)}
	for c := d.read(b); c.next(); {
		switch c.tag {
		case 1<<3 | bytesT:
			h.DataPoints = append(h.DataPoints, d.histogramPoint(c.s))
		case 2<<3 | varint:
			h.AggregationTemporality = metricspb.AggregationTemporality(c.i32())
		default:
			d.odd = true
		}
	}
	return h
}

func (d *decoder) numberPoint(b []byte) *metricspb.NumberDataPoint {
	p := d.mem.numbers.one()
	kvs := d.attrs(b, 7)
	for c := d.read(b); c.next(); {
		switch c.tag {
		case 2<<3 | fixed64:
			p.StartTimeUnixNano = c.v
		case 3<<3 | fixed64:
			p.TimeUnixNano = c.v
		case 4<<3 | fixed64: // the last value counts
			x := d.mem.asDoubles.one()
			x.AsDouble = c.float()
			p.Value = x
		case 5<<3 | bytesT:
			p.Exemplars = append(p.Exemplars, slow(d, c.s, &metricspb.Exemplar{}))
		case 6<<3 | fixed64:
			x := d.mem.asInts.one()
			x.AsInt = c.i64()
			p.Value = x
		case 7<<3 | bytesT:
			kvs.add(&c)
		case 8<<3 | varint:
			p.Flags = c.u32()
		default:
			d.odd = true
		}
	}
	p.Attributes = kvs.list
	return p
}

func (d *decoder) histogramPoint(b []byte) *metricspb.HistogramDataPoint {
	p := d.mem.hists.one()
	kvs := d.attrs(b, 9)
	for c := d.read(b); c.next(); {
		switch c.tag {
		case 2<<3 | fixed64:
			p.StartTimeUnixNano = c.v
		case 3<<3 | fixed64:
			p.TimeUnixNano = c.v
		case 4<<3 | fixed64:
			p.Count = c.v
		case 5<<3 | fixed64:
			p.Sum = c.optional()
		case 6<<3 | bytesT:
			p.BucketCounts = packed(d, &d.mem.uints, p.BucketCounts, c.s, func(v uint64) uint64 { return v })
		case 7<<3 | bytesT:
			p.ExplicitBounds = packed(d, &d.mem.floats, p.ExplicitBounds, c.s, math.Float64frombits)
		case 8<<3 | bytesT:
			p.Exemplars = append(p.Exemplars, slow(d, c.s, &metricspb.Exemplar{}))
		case 9<<3 | bytesT:
			kvs.add(&c)
		case 10<<3 | varint:
			p.Flags = c.u32()
		case 11<<3 | fixed64:
			p.Min = c.optional()
		case 12<<3 | fixed64:
			p.Max = c.optional()
		default:
			d.odd = true
		}
	}
	p.Attributes = kvs.list
	return p
}

func (c *cursor) optional() *float64 {
	v := c.d.mem.floats.one()
	*v = c.float()
	return v
}

// packed adds the fixed64 values in b to out.
func packed[T any](d *decoder, m *slab[T], out []T, b []byte, conv func(uint64) T) []T {
	if len(b)%8 != 0 {
		d.odd = true
		return out
	}
	if out == nil && len(b) > 0 {
		out = m.run(len(b) / 8)[:0]
	}
	for ; len(b) > 0; b = b[8:] {
		out = append(out, conv(binary.LittleEndian.Uint64(b)))
	}
	return out
}
