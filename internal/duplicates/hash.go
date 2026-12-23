package duplicates

import (
	"math"
	"math/bits"

	"github.com/cespare/xxhash/v2"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"
)

// digest is the hash of the content of an item. It does not depend on the
// encoding: two senders can write the fields and the attributes in a
// different order. Each method adds one more value, and the order of the
// calls has a meaning. TestHashSeesEachField checks that no field is missing.
type digest uint64

// mix combines two values, as wyhash does.
func mix(a, b uint64) uint64 {
	hi, lo := bits.Mul64(a^0xa0761d6478bd642f, b^0xe7037ed1a0b428db)
	return hi ^ lo
}

func (d *digest) num(v uint64)    { *d = digest(mix(uint64(*d), v)) }
func (d *digest) float(v float64) { d.num(math.Float64bits(v)) }
func (d *digest) str(s string)    { d.num(xxhash.Sum64String(s)) }
func (d *digest) bytes(b []byte)  { d.num(xxhash.Sum64(b)) }
func (d *digest) signed(v int32)  { d.num(uint64(int64(v))) } //nolint:gosec // its bits
func (d *digest) unknown(b []byte) { // fields of a newer OTLP version
	if len(b) > 0 {
		d.bytes(b)
	}
}

// optional adds a value that can be absent.
func (d *digest) optional(v *float64) {
	if v == nil {
		d.num(0)
		return
	}
	d.num(1)
	d.float(*v)
}

// Kinds of values: the string "1" is not the number 1.
const (
	kindNone = iota
	kindString
	kindBool
	kindInt
	kindDouble
	kindBytes
	kindArray
	kindMap
	kindIndex
)

func (d *digest) attrs(list []*commonpb.KeyValue) { d.num(attrsSum(list)) }
func (d *digest) value(v *commonpb.AnyValue)      { d.num(valueHash(v)) }

// attrsSum is the hash of attributes. Their order has no meaning: it is the
// sum of their hashes, which needs no sort.
func attrsSum(list []*commonpb.KeyValue) uint64 {
	sum := uint64(len(list))
	for _, kv := range list {
		h := mix(xxhash.Sum64String(kv.GetKey()), valueHash(kv.GetValue()))
		if i := kv.GetKeyStrindex(); i != 0 {
			h = mix(h, uint64(int64(i))) //nolint:gosec // its bits
		}
		sum += h
	}
	return sum
}

// valueHash returns the hash of a value and its kind.
func valueHash(v *commonpb.AnyValue) uint64 {
	switch x := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return mix(kindString, xxhash.Sum64String(x.StringValue))
	case *commonpb.AnyValue_BoolValue:
		if x.BoolValue {
			return mix(kindBool, 1)
		}
		return mix(kindBool, 0)
	case *commonpb.AnyValue_IntValue:
		return mix(kindInt, uint64(x.IntValue)) //nolint:gosec // its bits
	case *commonpb.AnyValue_DoubleValue:
		return mix(kindDouble, math.Float64bits(x.DoubleValue))
	case *commonpb.AnyValue_BytesValue:
		return mix(kindBytes, xxhash.Sum64(x.BytesValue))
	case *commonpb.AnyValue_ArrayValue: // its order has a meaning
		h := uint64(kindArray)
		for _, e := range x.ArrayValue.GetValues() {
			h = mix(h, valueHash(e))
		}
		return h
	case *commonpb.AnyValue_KvlistValue:
		return mix(kindMap, attrsSum(x.KvlistValue.GetValues()))
	case *commonpb.AnyValue_StringValueStrindex:
		return mix(kindIndex, uint64(int64(x.StringValueStrindex))) //nolint:gosec // its bits
	default:
		return kindNone
	}
}

func (d *digest) resource(r *resourcepb.Resource) {
	d.attrs(r.GetAttributes())
	d.num(uint64(r.GetDroppedAttributesCount()))
	for _, e := range r.GetEntityRefs() {
		d.str(e.GetSchemaUrl())
		d.str(e.GetType())
		d.strs(e.GetIdKeys())
		d.strs(e.GetDescriptionKeys())
	}
}

func (d *digest) strs(list []string) {
	d.num(uint64(len(list)))
	for _, s := range list {
		d.str(s)
	}
}

func (d *digest) log(r *logspb.LogRecord) {
	d.num(r.GetTimeUnixNano())
	d.num(r.GetObservedTimeUnixNano())
	d.signed(int32(r.GetSeverityNumber()))
	d.str(r.GetSeverityText())
	d.value(r.GetBody())
	d.attrs(r.GetAttributes())
	d.num(uint64(r.GetDroppedAttributesCount()))
	d.num(uint64(r.GetFlags()))
	d.bytes(r.GetTraceId())
	d.bytes(r.GetSpanId())
	d.str(r.GetEventName())
	d.unknown(r.ProtoReflect().GetUnknown())
}

// pointHead are the fields that all types of data points have.
type pointHead interface {
	proto.Message
	GetAttributes() []*commonpb.KeyValue
	GetStartTimeUnixNano() uint64
	GetTimeUnixNano() uint64
	GetFlags() uint32
}

func (d *digest) point(m proto.Message) {
	p, ok := m.(pointHead)
	if !ok {
		return
	}
	d.attrs(p.GetAttributes())
	d.num(p.GetStartTimeUnixNano())
	d.num(p.GetTimeUnixNano())
	d.num(uint64(p.GetFlags()))
	switch p := m.(type) {
	case *metricspb.NumberDataPoint:
		switch v := p.GetValue().(type) {
		case *metricspb.NumberDataPoint_AsInt:
			d.num(kindInt)
			d.num(uint64(v.AsInt)) //nolint:gosec // its bits
		case *metricspb.NumberDataPoint_AsDouble:
			d.num(kindDouble)
			d.float(v.AsDouble)
		}
		d.exemplars(p.GetExemplars())
	case *metricspb.HistogramDataPoint:
		d.num(p.GetCount())
		d.optional(p.Sum)
		d.optional(p.Min)
		d.optional(p.Max)
		d.nums(p.GetBucketCounts())
		d.num(uint64(len(p.GetExplicitBounds())))
		for _, b := range p.GetExplicitBounds() {
			d.float(b)
		}
		d.exemplars(p.GetExemplars())
	case *metricspb.ExponentialHistogramDataPoint:
		d.num(p.GetCount())
		d.optional(p.Sum)
		d.optional(p.Min)
		d.optional(p.Max)
		d.signed(p.GetScale())
		d.num(p.GetZeroCount())
		d.float(p.GetZeroThreshold())
		for _, b := range []*metricspb.ExponentialHistogramDataPoint_Buckets{p.GetPositive(), p.GetNegative()} {
			d.signed(b.GetOffset())
			d.nums(b.GetBucketCounts())
		}
		d.exemplars(p.GetExemplars())
	case *metricspb.SummaryDataPoint:
		d.num(p.GetCount())
		d.float(p.GetSum())
		for _, q := range p.GetQuantileValues() {
			d.float(q.GetQuantile())
			d.float(q.GetValue())
		}
	}
	d.unknown(m.ProtoReflect().GetUnknown())
}

func (d *digest) nums(list []uint64) {
	d.num(uint64(len(list)))
	for _, v := range list {
		d.num(v)
	}
}

func (d *digest) exemplars(list []*metricspb.Exemplar) {
	for _, e := range list {
		d.attrs(e.GetFilteredAttributes())
		d.num(e.GetTimeUnixNano())
		switch v := e.GetValue().(type) {
		case *metricspb.Exemplar_AsInt:
			d.num(kindInt)
			d.num(uint64(v.AsInt)) //nolint:gosec // its bits
		case *metricspb.Exemplar_AsDouble:
			d.num(kindDouble)
			d.float(v.AsDouble)
		}
		d.bytes(e.GetSpanId())
		d.bytes(e.GetTraceId())
	}
}
