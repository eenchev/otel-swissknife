package model

import (
	"math"
	"sync"
	"unicode/utf8"
	"unsafe"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

// decoder decodes the traces, metrics and logs requests without the
// reflection of the protobuf library: it needs less than half of the time
// and few allocations. It knows the fields that the senders use. For all
// other input (an unknown field, a message in two parts, bad data) it sets
// odd, and the library decodes the request: only the library decides what
// is an error.
type decoder struct {
	odd   bool
	depth int
	// keys are the attribute keys of the last requests: each key is in
	// memory once.
	keys map[string]string
	mem  memory
	// alias makes the strings and ids point into the request bytes.
	alias bool
}

const (
	maxKeys   = 4096 // keys kept in a decoder
	maxKeyLen = 128  // longer keys are not kept
	maxNested = 50   // depth of the attribute values
)

var decoders = sync.Pool{New: func() any { return &decoder{keys: map[string]string{}} }}

// fastUnmarshal decodes raw into the empty request msg. false: msg is not
// complete, use proto.Unmarshal.
func fastUnmarshal(raw []byte, msg proto.Message) bool {
	d := decoders.Get().(*decoder) //nolint:forcetypeassert // the pool has only decoders
	defer decoders.Put(d)
	return d.decode(raw, msg)
}

func (d *decoder) decode(raw []byte, msg proto.Message) bool {
	d.odd, d.depth = false, 0
	if len(d.keys) > maxKeys {
		clear(d.keys)
	}
	switch m := msg.(type) {
	case *coltracepb.ExportTraceServiceRequest:
		m.ResourceSpans = list(d, &d.mem.resSpans, raw, 1, d.resourceSpans)
	case *collogspb.ExportLogsServiceRequest:
		m.ResourceLogs = list(d, &d.mem.resLogs, raw, 1, d.resourceLogs)
	case *colmetricspb.ExportMetricsServiceRequest:
		m.ResourceMetrics = list(d, &d.mem.resMetrics, raw, 1, d.resourceMetrics)
	default:
		return false
	}
	return !d.odd
}

// borrowers are the decoders of Borrow: they use their memory again.
var borrowers = sync.Pool{New: func() any {
	d := &decoder{alias: true}
	for _, s := range d.mem.all() {
		s.setReuse()
	}
	return d
}}

// Borrow is Unmarshal into a new request without copies: the request has
// its strings in raw and its objects in memory that a later Borrow uses
// again. Both are valid until release: who keeps a part of the request
// longer must copy it (strings.Clone).
func Borrow(sig Signal, raw []byte) (msg proto.Message, release func(), err error) {
	msg = NewRequest(sig)
	d := borrowers.Get().(*decoder) //nolint:forcetypeassert // the pool has only decoders
	release = func() {
		for _, s := range d.mem.all() {
			s.reset()
		}
		borrowers.Put(d)
	}
	if d.decode(raw, msg) {
		return msg, release, nil
	}
	release()
	msg = NewRequest(sig)
	return msg, func() {}, Unmarshal(raw, msg)
}

// The wire types as the low bits of a tag: tag == 5<<3|fixed64 is field 5
// with a fixed64 value.
const (
	varint  = uint64(protowire.VarintType)
	fixed64 = uint64(protowire.Fixed64Type)
	bytesT  = uint64(protowire.BytesType)
	fixed32 = uint64(protowire.Fixed32Type)
)

// cursor reads the fields of one message.
type cursor struct {
	d   *decoder
	b   []byte
	tag uint64
	v   uint64 // varint and fixed values
	s   []byte // bytes values
}

func (d *decoder) read(b []byte) cursor { return cursor{d: d, b: b} }

// next reads the next field; false at the end and for odd input.
func (c *cursor) next() bool {
	if len(c.b) == 0 || c.d.odd {
		return false
	}
	var n int
	if c.tag, n = uvarint(c.b); n <= 0 {
		return c.d.fail()
	}
	c.b = c.b[n:]
	switch c.tag & 7 {
	case varint:
		c.v, n = uvarint(c.b)
	case fixed64:
		c.v, n = protowire.ConsumeFixed64(c.b)
	case fixed32:
		var v uint32
		v, n = protowire.ConsumeFixed32(c.b)
		c.v = uint64(v)
	case bytesT:
		c.s, n = protowire.ConsumeBytes(c.b)
	default:
		n = -1
	}
	if n < 0 {
		return c.d.fail()
	}
	c.b = c.b[n:]
	return true
}

// uvarint is protowire.ConsumeVarint with a short path for one byte.
func uvarint(b []byte) (v uint64, n int) {
	if len(b) > 0 && b[0] < 0x80 {
		return uint64(b[0]), 1
	}
	return protowire.ConsumeVarint(b)
}

func (d *decoder) fail() bool {
	d.odd = true
	return false
}

func (c *cursor) str() string {
	if !utf8.Valid(c.s) {
		c.d.odd = true
	}
	return c.d.text(c.s)
}

// text is b as a string.
func (d *decoder) text(b []byte) string {
	if d.alias {
		return unsafe.String(unsafe.SliceData(b), len(b)) //nolint:gosec // Borrow tells how long it is valid
	}
	return string(b)
}

func (c *cursor) float() float64 { return math.Float64frombits(c.v) }

// The library cuts a varint to the size of the field in the same way.
func (c *cursor) u32() uint32 { return uint32(c.v) } //nolint:gosec // see above
func (c *cursor) i32() int32  { return int32(c.v) }  //nolint:gosec // see above
func (c *cursor) i64() int64  { return int64(c.v) }  //nolint:gosec // see above

// slow decodes a message of a rare type with the library.
func slow[M proto.Message](d *decoder, b []byte, m M) M {
	if proto.Unmarshal(b, m) != nil {
		d.odd = true
	}
	return m
}

// set puts v in the field at p, which must be empty: the library merges a
// message that comes two times.
func set[T any](d *decoder, p **T, v *T) {
	if *p != nil {
		d.odd = true
	}
	*p = v
}

// shortField is the size of the first field of b, when it is bytes with a
// length below 128 or a fixed64, and has a number below 16; else 0. Most
// fields are so.
func shortField(b []byte) int {
	if len(b) < 2 || b[0] >= 0x80 {
		return 0
	}
	n := 0
	switch uint64(b[0] & 7) {
	case bytesT:
		if b[1] < 0x80 {
			n = 2 + int(b[1])
		}
	case fixed64:
		n = 9
	}
	if n > len(b) || b[0] < 8 {
		return 0
	}
	return n
}

// count returns how many fields of b have the tag.
func (d *decoder) count(b []byte, tag uint64) (n int) {
	c := d.read(b)
	for {
		size := shortField(c.b)
		if size == 0 {
			if !c.next() {
				return n
			}
			if c.tag == tag {
				n++
			}
			continue
		}
		if uint64(c.b[0]) == tag {
			n++
		}
		c.b = c.b[size:]
	}
}

// list decodes a message that has only the repeated message field num.
func list[T any](d *decoder, m *msgs[T], b []byte, num uint64, fn func([]byte) *T) []*T {
	out := repeated(d, m, b, num)
	for c := d.read(b); c.next(); {
		if c.tag != num<<3|bytesT {
			d.odd = true
			break
		}
		out = append(out, fn(c.s))
	}
	return out
}

// repeated returns an empty slice with room for the fields num of b.
func repeated[T any](d *decoder, m *msgs[T], b []byte, num uint64) []*T {
	return m.list(d.count(b, num<<3|bytesT))
}

// ids has the ids of one item in one allocation.
type ids []byte

func (i *ids) add(d *decoder, b []byte) []byte {
	if d.alias {
		return b[:len(b):len(b)]
	}
	if len(*i)+len(b) > cap(*i) {
		*i = make(ids, 0, max(32, len(b)))
	}
	n := len(*i)
	*i = append(*i, b...)
	return (*i)[n:len(*i):len(*i)]
}

func (d *decoder) resource(b []byte) *resourcepb.Resource {
	r := d.mem.resources.one()
	kvs := d.attrs(b, 1)
	for c := d.read(b); c.next(); {
		switch c.tag {
		case 1<<3 | bytesT:
			kvs.add(&c)
		case 2<<3 | varint:
			r.DroppedAttributesCount = c.u32()
		case 3<<3 | bytesT:
			r.EntityRefs = append(r.EntityRefs, slow(d, c.s, &commonpb.EntityRef{}))
		default:
			d.odd = true
		}
	}
	r.Attributes = kvs.list
	return r
}

func (d *decoder) scope(b []byte) *commonpb.InstrumentationScope {
	s := d.mem.scopes.one()
	kvs := d.attrs(b, 3)
	for c := d.read(b); c.next(); {
		switch c.tag {
		case 1<<3 | bytesT:
			s.Name = c.str()
		case 2<<3 | bytesT:
			s.Version = c.str()
		case 3<<3 | bytesT:
			kvs.add(&c)
		case 4<<3 | varint:
			s.DroppedAttributesCount = c.u32()
		default:
			d.odd = true
		}
	}
	s.Attributes = kvs.list
	return s
}

// attr is an attribute with a string value, in one allocation.
type attr struct {
	kv  commonpb.KeyValue
	any commonpb.AnyValue
	str commonpb.AnyValue_StringValue
}

// attrs are the attributes of one item: a field of its message.
type attrs struct {
	list []*commonpb.KeyValue
	mem  []attr
}

// attrs has room for the attributes in field num of the message b.
func (d *decoder) attrs(b []byte, num uint64) attrs {
	n := d.count(b, num<<3|bytesT)
	if n == 0 {
		return attrs{}
	}
	return attrs{list: d.mem.kvs.run(n)[:0], mem: d.mem.attrs.run(n)}
}

// add decodes the attribute at c.
func (as *attrs) add(c *cursor) {
	a := &as.mem[len(as.list)]
	as.list = append(as.list, &a.kv)
	d := c.d
	for kv := d.read(c.s); kv.next(); {
		switch kv.tag {
		case 1<<3 | bytesT:
			a.kv.Key = d.key(&kv)
		case 2<<3 | bytesT:
			set(d, &a.kv.Value, &a.any)
			d.value(kv.s, &a.any, &a.str)
		default:
			d.odd = true
		}
	}
}

// key returns the one copy of an attribute key, or an alias.
func (d *decoder) key(c *cursor) string {
	if d.alias {
		return c.str()
	}
	if k, ok := d.keys[string(c.s)]; ok {
		return k
	}
	k := c.str()
	if len(k) <= maxKeyLen && !d.odd {
		d.keys[k] = k
	}
	return k
}

func (d *decoder) anyValue(b []byte) *commonpb.AnyValue {
	v := d.mem.values.one()
	d.value(b, v, nil)
	return v
}

// value decodes b into the empty v; str is the memory of a string value.
func (d *decoder) value(b []byte, v *commonpb.AnyValue, str *commonpb.AnyValue_StringValue) {
	d.depth++
	if d.depth > maxNested {
		d.odd = true
	}
	defer func() { d.depth-- }()
	for c := d.read(b); c.next(); {
		if v.Value != nil {
			d.odd = true
			return
		}
		switch c.tag {
		case 1<<3 | bytesT:
			if str == nil {
				str = d.mem.strs.one()
			}
			str.StringValue = c.str()
			v.Value = str
		case 2<<3 | varint:
			x := d.mem.bools.one()
			x.BoolValue = c.v != 0
			v.Value = x
		case 3<<3 | varint:
			x := d.mem.ints.one()
			x.IntValue = c.i64()
			v.Value = x
		case 4<<3 | fixed64:
			x := d.mem.doubles.one()
			x.DoubleValue = c.float()
			v.Value = x
		case 5<<3 | bytesT:
			values := list(d, &d.mem.values, c.s, 1, d.anyValue)
			v.Value = &commonpb.AnyValue_ArrayValue{ArrayValue: &commonpb.ArrayValue{Values: values}}
		case 6<<3 | bytesT:
			v.Value = &commonpb.AnyValue_KvlistValue{KvlistValue: d.kvList(c.s)}
		case 7<<3 | bytesT:
			v.Value = &commonpb.AnyValue_BytesValue{BytesValue: append([]byte{}, c.s...)}
		default:
			d.odd = true
		}
	}
}

func (d *decoder) kvList(b []byte) *commonpb.KeyValueList {
	kvs := d.attrs(b, 1)
	for c := d.read(b); c.next(); {
		if c.tag != 1<<3|bytesT {
			d.odd = true
			break
		}
		kvs.add(&c)
	}
	return &commonpb.KeyValueList{Values: kvs.list}
}

// container decodes a ResourceSpans, a ScopeSpans or the same messages of
// the other signals: 1 is the resource or the scope, 2 the repeated
// content, 3 the schema URL.
func (d *decoder) container(b []byte, schemaURL *string, head, child func([]byte)) {
	for c := d.read(b); c.next(); {
		switch c.tag {
		case 1<<3 | bytesT:
			head(c.s)
		case 2<<3 | bytesT:
			child(c.s)
		case 3<<3 | bytesT:
			*schemaURL = c.str()
		default:
			d.odd = true
		}
	}
}

func (d *decoder) resourceSpans(b []byte) *tracepb.ResourceSpans {
	r := d.mem.resSpans.one()
	r.ScopeSpans = repeated(d, &d.mem.scopeSpans, b, 2)
	d.container(b, &r.SchemaUrl,
		func(b []byte) { set(d, &r.Resource, d.resource(b)) },
		func(b []byte) { r.ScopeSpans = append(r.ScopeSpans, d.scopeSpans(b)) })
	return r
}

func (d *decoder) scopeSpans(b []byte) *tracepb.ScopeSpans {
	s := d.mem.scopeSpans.one()
	s.Spans = repeated(d, &d.mem.spans, b, 2)
	d.container(b, &s.SchemaUrl,
		func(b []byte) { set(d, &s.Scope, d.scope(b)) },
		func(b []byte) { s.Spans = append(s.Spans, d.span(b)) })
	return s
}

func (d *decoder) span(b []byte) *tracepb.Span {
	s := d.mem.spans.one()
	kvs := d.attrs(b, 9)
	var mem ids
	for c := d.read(b); c.next(); {
		switch c.tag {
		case 1<<3 | bytesT:
			s.TraceId = mem.add(d, c.s)
		case 2<<3 | bytesT:
			s.SpanId = mem.add(d, c.s)
		case 4<<3 | bytesT:
			s.ParentSpanId = mem.add(d, c.s)
		case 5<<3 | bytesT:
			s.Name = c.str()
		case 6<<3 | varint:
			s.Kind = tracepb.Span_SpanKind(c.i32())
		case 7<<3 | fixed64:
			s.StartTimeUnixNano = c.v
		case 8<<3 | fixed64:
			s.EndTimeUnixNano = c.v
		case 9<<3 | bytesT:
			kvs.add(&c)
		case 11<<3 | bytesT:
			s.Events = append(s.Events, d.spanEvent(c.s))
		case 15<<3 | bytesT:
			set(d, &s.Status, d.status(c.s))
		default:
			d.spanRest(&c, s)
		}
	}
	s.Attributes = kvs.list
	return s
}

// spanRest decodes the less usual fields of a span.
func (d *decoder) spanRest(c *cursor, s *tracepb.Span) {
	switch c.tag {
	case 3<<3 | bytesT:
		s.TraceState = c.str()
	case 10<<3 | varint:
		s.DroppedAttributesCount = c.u32()
	case 12<<3 | varint:
		s.DroppedEventsCount = c.u32()
	case 13<<3 | bytesT:
		s.Links = append(s.Links, slow(d, c.s, &tracepb.Span_Link{}))
	case 14<<3 | varint:
		s.DroppedLinksCount = c.u32()
	case 16<<3 | fixed32:
		s.Flags = c.u32()
	default:
		d.odd = true
	}
}

func (d *decoder) spanEvent(b []byte) *tracepb.Span_Event {
	e := d.mem.events.one()
	kvs := d.attrs(b, 3)
	for c := d.read(b); c.next(); {
		switch c.tag {
		case 1<<3 | fixed64:
			e.TimeUnixNano = c.v
		case 2<<3 | bytesT:
			e.Name = c.str()
		case 3<<3 | bytesT:
			kvs.add(&c)
		case 4<<3 | varint:
			e.DroppedAttributesCount = c.u32()
		default:
			d.odd = true
		}
	}
	e.Attributes = kvs.list
	return e
}

func (d *decoder) status(b []byte) *tracepb.Status {
	s := d.mem.status.one()
	for c := d.read(b); c.next(); {
		switch c.tag {
		case 2<<3 | bytesT:
			s.Message = c.str()
		case 3<<3 | varint:
			s.Code = tracepb.Status_StatusCode(c.i32())
		default:
			d.odd = true
		}
	}
	return s
}

func (d *decoder) resourceLogs(b []byte) *logspb.ResourceLogs {
	r := d.mem.resLogs.one()
	r.ScopeLogs = repeated(d, &d.mem.scopeLogs, b, 2)
	d.container(b, &r.SchemaUrl,
		func(b []byte) { set(d, &r.Resource, d.resource(b)) },
		func(b []byte) { r.ScopeLogs = append(r.ScopeLogs, d.scopeLogs(b)) })
	return r
}

func (d *decoder) scopeLogs(b []byte) *logspb.ScopeLogs {
	s := d.mem.scopeLogs.one()
	s.LogRecords = repeated(d, &d.mem.logs, b, 2)
	d.container(b, &s.SchemaUrl,
		func(b []byte) { set(d, &s.Scope, d.scope(b)) },
		func(b []byte) { s.LogRecords = append(s.LogRecords, d.logRecord(b)) })
	return s
}

func (d *decoder) logRecord(b []byte) *logspb.LogRecord {
	l := d.mem.logs.one()
	kvs := d.attrs(b, 6)
	var mem ids
	for c := d.read(b); c.next(); {
		switch c.tag {
		case 1<<3 | fixed64:
			l.TimeUnixNano = c.v
		case 2<<3 | varint:
			l.SeverityNumber = logspb.SeverityNumber(c.i32())
		case 3<<3 | bytesT:
			l.SeverityText = c.str()
		case 5<<3 | bytesT:
			set(d, &l.Body, d.anyValue(c.s))
		case 6<<3 | bytesT:
			kvs.add(&c)
		case 7<<3 | varint:
			l.DroppedAttributesCount = c.u32()
		case 8<<3 | fixed32:
			l.Flags = c.u32()
		case 9<<3 | bytesT:
			l.TraceId = mem.add(d, c.s)
		case 10<<3 | bytesT:
			l.SpanId = mem.add(d, c.s)
		case 11<<3 | fixed64:
			l.ObservedTimeUnixNano = c.v
		case 12<<3 | bytesT:
			l.EventName = c.str()
		default:
			d.odd = true
		}
	}
	l.Attributes = kvs.list
	return l
}
