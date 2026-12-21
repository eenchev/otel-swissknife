package bridge

import (
	"encoding/binary"
	"encoding/hex"
	"slices"
	"testing"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protowire"
)

// cw writes Thrift compact; last is the previous field id per struct.
type cw struct {
	b    []byte
	last []int16
}

func (w *cw) field(ctype byte, id int16) *cw {
	top := len(w.last) - 1
	if d := id - w.last[top]; d > 0 && d < 16 {
		w.b = append(w.b, byte(d)<<4|ctype)
	} else {
		w.b = append(w.b, ctype)
		w.b = binary.AppendVarint(w.b, int64(id))
	}
	w.last[top] = id
	return w
}

func (w *cw) begin() *cw { w.last = append(w.last, 0); return w }

func (w *cw) end() *cw {
	w.b = append(w.b, 0)
	w.last = w.last[:len(w.last)-1]
	return w
}

func (w *cw) i64(id int16, v int64) *cw {
	w.field(6, id)
	w.b = binary.AppendVarint(w.b, v)
	return w
}

func (w *cw) str(id int16, s string) *cw {
	w.field(8, id)
	w.b = binary.AppendUvarint(w.b, uint64(len(s)))
	w.b = append(w.b, s...)
	return w
}

func (w *cw) structs(id int16, n byte) *cw {
	w.field(9, id)
	w.b = append(w.b, n<<4|12)
	return w
}

func compactBatch() []byte {
	w := &cw{b: []byte{0x82, 0x21, 0x01, 9}}
	w.b = append(w.b, "emitBatch"...)
	w.begin() // args
	w.field(12, 1).begin()
	w.field(12, 1).begin().str(1, "cart").end() // process
	w.structs(2, 1).begin().
		i64(1, 5).i64(2, 0).i64(3, 6).i64(4, 0).str(5, "checkout").i64(8, 2_000_000).i64(9, 10).
		structs(10, 1).begin().str(1, "error").field(1, 5).end(). // vBool true in the type nibble
		end()
	w.end() // batch
	w.end() // args
	return w.b
}

func TestJaegerAgentCompact(t *testing.T) {
	req, err := JaegerAgent(compactBatch(), true)
	if err != nil {
		t.Fatal(err)
	}
	rs := req.GetResourceSpans()[0]
	sp := rs.GetScopeSpans()[0].GetSpans()[0]
	if get(rs.GetResource().GetAttributes(), "service.name").GetStringValue() != "cart" ||
		sp.GetName() != "checkout" || hex.EncodeToString(sp.GetTraceId()) != "00000000000000000000000000000005" ||
		sp.GetStatus().GetCode() != tracepb.Status_STATUS_CODE_ERROR || sp.GetEndTimeUnixNano() != 2_000_010_000 {
		t.Errorf("span %v resource %v", sp, rs.GetResource())
	}
	if _, err := JaegerAgent([]byte{0x82, 0x21, 0, 3, 'f', 'o', 'o'}, true); err == nil {
		t.Error("other call accepted")
	}
	if _, err := JaegerAgent(compactBatch()[:20], true); err == nil {
		t.Error("truncated datagram accepted")
	}
}

func TestJaegerAgentBinary(t *testing.T) {
	w := &tw{}
	w.b = binary.BigEndian.AppendUint32(w.b, 0x80010004) // strict, oneway call
	w.b = binary.BigEndian.AppendUint32(w.b, 9)
	w.b = append(w.b, "emitBatch"...)
	w.b = binary.BigEndian.AppendUint32(w.b, 1)
	w.field(tStruct, 1).field(tStruct, 1).str(1, "shop").stop().
		structs(2, 1).i64(1, 1).i64(3, 2).str(5, "GET").stop().stop().stop()
	req, err := JaegerAgent(w.b, false)
	if err != nil {
		t.Fatal(err)
	}
	if sp := req.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans()[0]; sp.GetName() != "GET" {
		t.Errorf("span %v", sp)
	}
}

func msg(fields ...func([]byte) []byte) []byte {
	var b []byte
	for _, f := range fields {
		b = f(b)
	}
	return b
}

func bytesField(n protowire.Number, v []byte) func([]byte) []byte {
	return func(b []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(b, n, protowire.BytesType), v)
	}
}

func varintField(n protowire.Number, v uint64) func([]byte) []byte {
	return func(b []byte) []byte {
		return protowire.AppendVarint(protowire.AppendTag(b, n, protowire.VarintType), v)
	}
}

func TestJaegerProto(t *testing.T) {
	tid := make([]byte, 16)
	tid[15] = 7
	parent := []byte{0, 0, 0, 0, 0, 0, 0, 3}
	span := msg(
		bytesField(1, tid), bytesField(2, []byte{0, 0, 0, 0, 0, 0, 0, 4}), bytesField(3, []byte("GET /x")),
		bytesField(4, msg(bytesField(1, tid), bytesField(2, parent))), // CHILD_OF
		bytesField(6, msg(varintField(1, 1_700_000_000), varintField(2, 500))),
		bytesField(7, msg(varintField(2, 2_000))),
		bytesField(8, msg(bytesField(1, []byte("span.kind")), bytesField(3, []byte("server")))),
		bytesField(8, msg(bytesField(1, []byte("http.status")), varintField(2, 2), varintField(5, 200))),
		bytesField(9, msg(bytesField(2, msg(bytesField(1, []byte("event")), bytesField(3, []byte("retry")))))),
	)
	proc := msg(bytesField(1, []byte("api")), bytesField(2, msg(bytesField(1, []byte("host")), bytesField(3, []byte("h1")))))
	req, err := JaegerProto(msg(bytesField(1, msg(bytesField(1, span), bytesField(2, proc)))))
	if err != nil {
		t.Fatal(err)
	}
	rs := req.GetResourceSpans()[0]
	sp := rs.GetScopeSpans()[0].GetSpans()[0]
	if get(rs.GetResource().GetAttributes(), "host").GetStringValue() != "h1" || sp.GetName() != "GET /x" ||
		hex.EncodeToString(sp.GetParentSpanId()) != "0000000000000003" || sp.GetKind() != tracepb.Span_SPAN_KIND_SERVER {
		t.Errorf("span %v", sp)
	}
	if get(sp.GetAttributes(), "http.status").GetIntValue() != 200 || sp.GetEvents()[0].GetName() != "retry" ||
		sp.GetEndTimeUnixNano()-sp.GetStartTimeUnixNano() != 2000 || sp.GetStartTimeUnixNano() != 1_700_000_000_000_000_500 {
		t.Errorf("span %v", sp)
	}
	if _, err := JaegerProto([]byte{0x0a, 0x05, 1}); err == nil {
		t.Error("truncated request accepted")
	}
}

// Two hosts of one service in one request stay two resources.
func TestJaegerProtoTwoHosts(t *testing.T) {
	batch := func(host string) func([]byte) []byte {
		proc := msg(bytesField(1, []byte("api")), bytesField(2, msg(bytesField(1, []byte("host")), bytesField(3, []byte(host)))))
		return bytesField(1, msg(bytesField(1, msg(bytesField(3, []byte("on "+host)))), bytesField(2, proc)))
	}
	h1, h2 := batch("h1"), batch("h2")
	req, err := JaegerProto(slices.Concat(h1(nil), h2(nil), h1(nil)))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(req.GetResourceSpans()); n != 2 {
		t.Fatalf("%d resources, want 2", n)
	}
	for i, host := range []string{"h1", "h2"} {
		rs := req.GetResourceSpans()[i]
		sp := rs.GetScopeSpans()[0].GetSpans()
		if get(rs.GetResource().GetAttributes(), "host").GetStringValue() != host || sp[0].GetName() != "on "+host || len(sp) != 2-i {
			t.Errorf("resource %d: %v", i, rs)
		}
	}
}
