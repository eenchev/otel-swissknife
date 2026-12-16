package bridge

import (
	"encoding/binary"
	"encoding/hex"
	"math"
	"testing"

	"github.com/klauspost/compress/s2"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protowire"
)

func get(kvs []*commonpb.KeyValue, k string) *commonpb.AnyValue {
	for _, kv := range kvs {
		if kv.GetKey() == k {
			return kv.GetValue()
		}
	}
	return nil
}

func TestZipkin(t *testing.T) {
	req, err := Zipkin([]byte(`[
	 {"traceId":"5af7183fb1d4cf5f","id":"352bff9a74ca9ad2","parentId":"6b221d5bc9e6496c","name":"get /api",
	  "kind":"SERVER","timestamp":1556604172355737,"duration":1431,
	  "localEndpoint":{"serviceName":"backend","ipv4":"192.168.99.1","port":3306},
	  "remoteEndpoint":{"serviceName":"frontend","ipv4":"172.19.0.2","port":58648},
	  "tags":{"http.method":"GET","error":"timeout"},
	  "annotations":[{"timestamp":1556604172355800,"value":"wr"}]},
	 {"traceId":"5af7183fb1d4cf5f","id":"6b221d5bc9e6496c","name":"get","localEndpoint":{"serviceName":"frontend"}}
	]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(req.GetResourceSpans()) != 2 {
		t.Fatalf("want a resource per service, got %d", len(req.GetResourceSpans()))
	}
	sp := req.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans()[0]
	if hex.EncodeToString(sp.GetTraceId()) != "00000000000000005af7183fb1d4cf5f" ||
		hex.EncodeToString(sp.GetParentSpanId()) != "6b221d5bc9e6496c" {
		t.Errorf("ids %x %x", sp.GetTraceId(), sp.GetParentSpanId())
	}
	if sp.GetKind() != tracepb.Span_SPAN_KIND_SERVER || sp.GetStatus().GetCode() != tracepb.Status_STATUS_CODE_ERROR ||
		sp.GetStatus().GetMessage() != "timeout" {
		t.Errorf("kind %v status %v", sp.GetKind(), sp.GetStatus())
	}
	if sp.GetEndTimeUnixNano()-sp.GetStartTimeUnixNano() != 1431000 || len(sp.GetEvents()) != 1 {
		t.Errorf("timing %v events %v", sp.GetEndTimeUnixNano()-sp.GetStartTimeUnixNano(), sp.GetEvents())
	}
	if get(sp.GetAttributes(), "peer.service").GetStringValue() != "frontend" ||
		get(sp.GetAttributes(), "http.method").GetStringValue() != "GET" {
		t.Errorf("attributes %v", sp.GetAttributes())
	}
	if _, err := Zipkin([]byte(`[{"traceId":"zz"}]`)); err == nil {
		t.Error("bad trace id accepted")
	}
}

// tw writes Thrift binary.
type tw struct{ b []byte }

func (w *tw) field(typ byte, id int16) *tw {
	w.b = append(w.b, typ, byte(id>>8), byte(id))
	return w
}

func (w *tw) i64(id int16, v int64) *tw {
	w.field(tI64, id)
	w.b = binary.BigEndian.AppendUint64(w.b, uint64(v))
	return w
}

func (w *tw) str(id int16, s string) *tw {
	w.field(tString, id)
	w.b = binary.BigEndian.AppendUint32(w.b, uint32(len(s)))
	w.b = append(w.b, s...)
	return w
}

func (w *tw) bool(id int16) *tw {
	w.field(tBool, id)
	w.b = append(w.b, 1)
	return w
}

// structs starts a list of n structs.
func (w *tw) structs(id int16, n int) *tw {
	w.field(tList, id)
	w.b = append(w.b, tStruct)
	w.b = binary.BigEndian.AppendUint32(w.b, uint32(n))
	return w
}

func (w *tw) stop() *tw {
	w.b = append(w.b, tStop)
	return w
}

func TestJaeger(t *testing.T) {
	w := &tw{}
	// Batch.process
	w.field(tStruct, 1).str(1, "shop").structs(2, 1).str(1, "host.name").str(3, "box").stop().stop()
	// Batch.spans: one span with tags, an unknown field and a log
	w.structs(2, 1).
		i64(1, 2).i64(2, 1).i64(3, 9).i64(4, 7).str(5, "GET /cart").
		i64(8, 1_000_000).i64(9, 250).
		structs(10, 2).str(1, "span.kind").str(3, "client").stop().
		str(1, "error").bool(5).stop().
		str(99, "ignored").
		structs(11, 1).i64(1, 1_000_100).structs(2, 1).str(1, "event").str(3, "retry").stop().stop().
		stop().stop()
	req, err := Jaeger(w.b)
	if err != nil {
		t.Fatal(err)
	}
	rs := req.GetResourceSpans()[0]
	if get(rs.GetResource().GetAttributes(), "service.name").GetStringValue() != "shop" ||
		get(rs.GetResource().GetAttributes(), "host.name").GetStringValue() != "box" {
		t.Errorf("resource %v", rs.GetResource())
	}
	sp := rs.GetScopeSpans()[0].GetSpans()[0]
	if hex.EncodeToString(sp.GetTraceId()) != "00000000000000010000000000000002" ||
		hex.EncodeToString(sp.GetSpanId()) != "0000000000000009" || hex.EncodeToString(sp.GetParentSpanId()) != "0000000000000007" {
		t.Errorf("ids %x %x %x", sp.GetTraceId(), sp.GetSpanId(), sp.GetParentSpanId())
	}
	if sp.GetName() != "GET /cart" || sp.GetKind() != tracepb.Span_SPAN_KIND_CLIENT ||
		sp.GetStatus().GetCode() != tracepb.Status_STATUS_CODE_ERROR || len(sp.GetAttributes()) != 0 {
		t.Errorf("span %v", sp)
	}
	if len(sp.GetEvents()) != 1 || sp.GetEvents()[0].GetName() != "retry" || sp.GetEndTimeUnixNano() != 1_000_250_000 {
		t.Errorf("events %v end %d", sp.GetEvents(), sp.GetEndTimeUnixNano())
	}
	if _, err := Jaeger(w.b[:len(w.b)-5]); err == nil {
		t.Error("truncated batch accepted")
	}
}

func remoteWrite(series ...[]byte) []byte {
	var req []byte
	for _, s := range series {
		req = protowire.AppendTag(req, 1, protowire.BytesType)
		req = protowire.AppendBytes(req, s)
	}
	return s2.EncodeSnappy(nil, req)
}

func timeSeries(labels [][2]string, value float64, ms int64) []byte {
	var b []byte
	for _, l := range labels {
		var lb []byte
		lb = protowire.AppendTag(lb, 1, protowire.BytesType)
		lb = protowire.AppendString(lb, l[0])
		lb = protowire.AppendTag(lb, 2, protowire.BytesType)
		lb = protowire.AppendString(lb, l[1])
		b = protowire.AppendTag(b, 1, protowire.BytesType)
		b = protowire.AppendBytes(b, lb)
	}
	var sb []byte
	sb = protowire.AppendTag(sb, 1, protowire.Fixed64Type)
	sb = protowire.AppendFixed64(sb, math.Float64bits(value))
	sb = protowire.AppendTag(sb, 2, protowire.VarintType)
	sb = protowire.AppendVarint(sb, uint64(ms))
	b = protowire.AppendTag(b, 2, protowire.BytesType)
	return protowire.AppendBytes(b, sb)
}

func TestPrometheusRemoteWrite(t *testing.T) {
	body := remoteWrite(
		timeSeries([][2]string{{"__name__", "http_requests_total"}, {"job", "api"}, {"instance", "a:9090"}, {"code", "200"}}, 42, 1_700_000_000_000),
		timeSeries([][2]string{{"__name__", "http_requests_total"}, {"job", "api"}, {"instance", "a:9090"}, {"code", "500"}}, 3, 1_700_000_000_000),
		timeSeries([][2]string{{"__name__", "up"}, {"job", "db"}}, 1, 1_700_000_000_000),
	)
	req, _, err := PrometheusRemoteWrite(body, 1<<20, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(req.GetResourceMetrics()) != 2 {
		t.Fatalf("resources %d", len(req.GetResourceMetrics()))
	}
	rm := req.GetResourceMetrics()[0]
	if get(rm.GetResource().GetAttributes(), "service.instance.id").GetStringValue() != "a:9090" {
		t.Errorf("resource %v", rm.GetResource())
	}
	m := rm.GetScopeMetrics()[0].GetMetrics()[0]
	if !m.GetSum().GetIsMonotonic() || len(m.GetSum().GetDataPoints()) != 2 {
		t.Fatalf("metric %v", m)
	}
	dp := m.GetSum().GetDataPoints()[1]
	if dp.GetAsDouble() != 3 || get(dp.GetAttributes(), "code").GetStringValue() != "500" ||
		dp.GetTimeUnixNano() != 1_700_000_000_000_000_000 {
		t.Errorf("data point %v", dp)
	}
	up := req.GetResourceMetrics()[1].GetScopeMetrics()[0].GetMetrics()[0]
	if up.GetGauge() == nil || up.GetName() != "up" {
		t.Errorf("up %v", up)
	}
	if _, _, err := PrometheusRemoteWrite(body, 10, false); err == nil {
		t.Error("over the size limit accepted")
	}
	if _, _, err := PrometheusRemoteWrite([]byte("not snappy"), 1<<20, false); err == nil {
		t.Error("bad snappy accepted")
	}
}
