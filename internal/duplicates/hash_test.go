package duplicates

import (
	"fmt"
	"slices"
	"testing"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func hashOf(m proto.Message) digest {
	var d digest
	switch m := m.(type) {
	case *resourcepb.Resource:
		d.resource(m)
	case *logspb.LogRecord:
		d.log(m)
	default:
		d.point(m)
	}
	return d
}

// setField gives field f of m a value.
func setField(m protoreflect.Message, f protoreflect.FieldDescriptor) {
	if f.IsList() {
		list := m.Mutable(f).List()
		if f.Message() != nil {
			list.Append(list.NewElement())
			return
		}
		list.Append(scalar(f))
		return
	}
	if f.Message() != nil {
		m.Mutable(f)
		return
	}
	m.Set(f, scalar(f))
}

func scalar(f protoreflect.FieldDescriptor) protoreflect.Value {
	switch f.Kind() {
	case protoreflect.StringKind:
		return protoreflect.ValueOfString("x")
	case protoreflect.BytesKind:
		return protoreflect.ValueOfBytes([]byte("x"))
	case protoreflect.BoolKind:
		return protoreflect.ValueOfBool(true)
	case protoreflect.EnumKind:
		return protoreflect.ValueOfEnum(3)
	case protoreflect.DoubleKind:
		return protoreflect.ValueOfFloat64(3)
	case protoreflect.Int32Kind, protoreflect.Sint32Kind:
		return protoreflect.ValueOfInt32(3)
	case protoreflect.Int64Kind, protoreflect.Sfixed64Kind:
		return protoreflect.ValueOfInt64(3)
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return protoreflect.ValueOfUint32(3)
	default:
		return protoreflect.ValueOfUint64(3)
	}
}

// eachField sets each field of m, one at a time, and calls check after each.
// It goes into the messages up to depth.
func eachField(m protoreflect.Message, path string, depth int, check func(path string)) {
	fields := m.Descriptor().Fields()
	for i := range fields.Len() {
		f := fields.Get(i)
		name := path + "." + string(f.Name())
		setField(m, f)
		check(name)
		if f.Message() != nil && depth > 0 {
			sub := m.Get(f)
			if f.IsList() {
				eachField(sub.List().Get(0).Message(), name, depth-1, check)
			} else {
				eachField(sub.Message(), name, depth-1, check)
			}
		}
		m.Clear(f)
	}
}

// A field that the hash does not have would make two different items
// duplicates, also a field that a later OTLP version adds.
func TestHashSeesEachField(t *testing.T) {
	for _, m := range []proto.Message{
		&resourcepb.Resource{}, &logspb.LogRecord{}, &metricspb.NumberDataPoint{}, &metricspb.HistogramDataPoint{},
		&metricspb.ExponentialHistogramDataPoint{}, &metricspb.SummaryDataPoint{},
	} {
		seen := map[digest]string{hashOf(m): "empty"}
		eachField(m.ProtoReflect(), string(m.ProtoReflect().Descriptor().Name()), 5, func(path string) {
			h := hashOf(m)
			// An empty message is the same as none, for example an empty body.
			if old, ok := seen[h]; ok && !emptyMessage(path) {
				t.Errorf("%s has the hash of %s", path, old)
			}
			if _, ok := seen[h]; !ok {
				seen[h] = path
			}
		})
		if len(seen) < 8 {
			t.Errorf("%T: only %d hashes", m, len(seen))
		}
	}
	a := &logspb.LogRecord{}
	b := &logspb.LogRecord{}
	b.ProtoReflect().SetUnknown(protowire.AppendVarint(protowire.AppendTag(nil, 99, protowire.VarintType), 1))
	if hashOf(a) == hashOf(b) {
		t.Error("an unknown field is not in the hash")
	}
}

func emptyMessage(path string) bool {
	for _, s := range []string{".body", ".value", ".positive", ".negative"} {
		if len(path) > len(s) && path[len(path)-len(s):] == s {
			return true
		}
	}
	return false
}

func list(vals ...string) *commonpb.AnyValue {
	a := &commonpb.ArrayValue{}
	for _, v := range vals {
		a.Values = append(a.Values, testutil.Str("", v).GetValue())
	}
	return &commonpb.AnyValue{Value: &commonpb.AnyValue_ArrayValue{ArrayValue: a}}
}

func object(kvs ...*commonpb.KeyValue) *commonpb.AnyValue {
	return &commonpb.AnyValue{Value: &commonpb.AnyValue_KvlistValue{KvlistValue: &commonpb.KeyValueList{Values: kvs}}}
}

func attrsHash(kvs ...*commonpb.KeyValue) digest {
	var d digest
	d.attrs(kvs)
	return d
}

func TestHashOrder(t *testing.T) {
	a, b, c := testutil.Str("a", "1"), testutil.Str("b", "2"), testutil.Int("c", 3)
	kv := func(v *commonpb.AnyValue) *commonpb.KeyValue { return &commonpb.KeyValue{Key: "k", Value: v} }
	same := map[string][2]digest{
		"attributes":  {attrsHash(a, b, c), attrsHash(c, a, b)},
		"map value":   {attrsHash(kv(object(a, b))), attrsHash(kv(object(b, a)))},
		"map in list": {attrsHash(kv(object(kv(object(a, c)), b))), attrsHash(kv(object(b, kv(object(c, a)))))},
	}
	for name, h := range same {
		if h[0] != h[1] {
			t.Errorf("%s: the order changes the hash", name)
		}
	}
	differ := map[string][2]digest{
		"list":            {attrsHash(kv(list("1", "2"))), attrsHash(kv(list("2", "1")))},
		"swapped values":  {attrsHash(a, b), attrsHash(testutil.Str("a", "2"), testutil.Str("b", "1"))},
		"two times":       {attrsHash(a, a), attrsHash(b, b)},
		"one more":        {attrsHash(a), attrsHash(a, a)},
		"type":            {attrsHash(testutil.Str("a", "1")), attrsHash(testutil.Int("a", 1))},
		"nested or not":   {attrsHash(kv(object(a)), b), attrsHash(kv(object(a, b)))},
		"bucket counts":   {hashOf(&metricspb.HistogramDataPoint{BucketCounts: []uint64{1, 2}}), hashOf(&metricspb.HistogramDataPoint{BucketCounts: []uint64{2, 1}})},
		"sum zero or not": {hashOf(&metricspb.HistogramDataPoint{}), hashOf(&metricspb.HistogramDataPoint{Sum: proto.Float64(0)})},
	}
	for name, h := range differ {
		if h[0] == h[1] {
			t.Errorf("%s: the hashes are equal", name)
		}
	}
}

// reversed returns the encoding b of a message of type d with its fields in
// the opposite order, also in the messages inside it.
func reversed(t *testing.T, b []byte, d protoreflect.MessageDescriptor) []byte {
	t.Helper()
	var fields [][]byte
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeField(b)
		if n < 0 {
			t.Fatal(protowire.ParseError(n))
		}
		field := b[:n]
		if f := d.Fields().ByNumber(num); f != nil && f.Message() != nil {
			_, _, tag := protowire.ConsumeTag(field)
			v, _ := protowire.ConsumeBytes(field[tag:])
			field = protowire.AppendBytes(protowire.AppendTag(nil, num, typ), reversed(t, v, f.Message()))
		}
		fields = append(fields, field)
		b = b[n:]
	}
	slices.Reverse(fields)
	return slices.Concat(fields...)
}

// Two senders that write the same item with the fields and attributes in
// another order send a duplicate.
func TestDuplicateInOtherOrder(t *testing.T) {
	log := testutil.Logs("web", logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "a")
	rec := log.GetResourceLogs()[0].GetScopeLogs()[0].GetLogRecords()[0]
	rec.TimeUnixNano = 5
	rec.Attributes = []*commonpb.KeyValue{testutil.Str("a", "1"), testutil.Int("b", 2)}
	gauge := testutil.Gauge("web", "conns", 2)
	gauge.GetResourceMetrics()[0].GetScopeMetrics()[0].GetMetrics()[0].GetGauge().GetDataPoints()[0].Attributes = rec.Attributes
	for sig, msg := range map[model.Signal]proto.Message{model.Logs: log, model.Metrics: gauge} {
		d := New()
		raw, err := proto.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		other := reversed(t, raw, msg.ProtoReflect().Descriptor())
		if slices.Equal(raw, other) {
			t.Fatal("the encodings are equal")
		}
		for _, b := range [][]byte{raw, other} {
			req := model.NewRequest(sig)
			if err := model.Unmarshal(b, req); err != nil {
				t.Fatal(err)
			}
			s := d.Begin(base)
			model.Scan(req, model.NewRaw(req, b), s.Item)
			s.Done()
		}
		if s := find(d.Report(""), sig, "web"); s == nil || s.Duplicates != s.Items/2 || s.Items == 0 {
			t.Errorf("%s: %+v", sig, s)
		}
	}
}

// BenchmarkItem is the time to hash one log record or data point of a
// request with 500 items.
func BenchmarkItem(b *testing.B) {
	attrs := []*commonpb.KeyValue{
		testutil.Str("http.route", "/api/orders"), testutil.Str("url.full", "https://shop.example.com/api/orders?page=1"),
		testutil.Str("user_agent.original", "Mozilla/5.0"), testutil.Str("http.request.method", "GET"),
		testutil.Str("customer.tier", "gold"), testutil.Int("http.response.status_code", 200),
	}
	bodies := make([]string, 500)
	points := make([]*metricspb.NumberDataPoint, 500)
	for i := range bodies {
		bodies[i] = fmt.Sprintf("order %d was accepted for the customer in 25 ms", i)
		points[i] = &metricspb.NumberDataPoint{
			TimeUnixNano: uint64(i), Attributes: attrs, Value: &metricspb.NumberDataPoint_AsDouble{AsDouble: float64(i)},
		}
	}
	logs := testutil.Logs("web", logspb.SeverityNumber_SEVERITY_NUMBER_INFO, bodies...)
	for _, r := range logs.GetResourceLogs()[0].GetScopeLogs()[0].GetLogRecords() {
		r.Attributes = attrs
	}
	gauge := testutil.Gauge("web", "conns", 2)
	gauge.GetResourceMetrics()[0].GetScopeMetrics()[0].GetMetrics()[0].GetGauge().DataPoints = points
	for sig, msg := range map[model.Signal]proto.Message{model.Logs: logs, model.Metrics: gauge} {
		b.Run(string(sig), func(b *testing.B) {
			raw, err := proto.Marshal(msg)
			if err != nil {
				b.Fatal(err)
			}
			d := New()
			b.ReportAllocs()
			for b.Loop() {
				model.Scan(msg, model.NewRaw(msg, raw), d.Begin(base).Item)
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/500, "ns/item")
		})
	}
}
