package e2e

import (
	"bytes"
	"math"
	"net/http"
	"testing"

	"github.com/klauspost/compress/s2"
	"google.golang.org/protobuf/encoding/protowire"

	"github.com/eenchev/otel-swissknife/internal/model"
)

func post(t *testing.T, url, ctype string, body []byte) int {
	t.Helper()
	res, err := http.Post(url, ctype, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func sampleRemoteWrite() []byte {
	label := func(n, v string) []byte {
		b := protowire.AppendTag(nil, 1, protowire.BytesType)
		b = protowire.AppendString(b, n)
		b = protowire.AppendTag(b, 2, protowire.BytesType)
		return protowire.AppendString(b, v)
	}
	var ts []byte
	for _, l := range [][]byte{label("__name__", "up"), label("job", "api")} {
		ts = protowire.AppendTag(ts, 1, protowire.BytesType)
		ts = protowire.AppendBytes(ts, l)
	}
	smp := protowire.AppendTag(nil, 1, protowire.Fixed64Type)
	smp = protowire.AppendFixed64(smp, math.Float64bits(1))
	smp = protowire.AppendTag(smp, 2, protowire.VarintType)
	smp = protowire.AppendVarint(smp, 1_700_000_000_000)
	ts = protowire.AppendTag(ts, 2, protowire.BytesType)
	ts = protowire.AppendBytes(ts, smp)
	req := protowire.AppendTag(nil, 1, protowire.BytesType)
	return s2.EncodeSnappy(nil, protowire.AppendBytes(req, ts))
}

// Zipkin spans and remote-write samples arrive on the OTLP/HTTP port and
// are forwarded to the backend as OTLP.
func TestBridges(t *testing.T) {
	backend := start(t, "async")
	proxy := start(t, "primary", grpcDest("main", backend.grpcAddr))
	base := "http://" + proxy.httpAddr
	zipkin := `[{"traceId":"463ac35c9f6413ad48485a3953bb6124","id":"a2fb4a1d1a96d312","name":"get",
		"timestamp":1700000000000000,"duration":100,"localEndpoint":{"serviceName":"web"}}]`
	if code := post(t, base+"/api/v2/spans", "application/json", []byte(zipkin)); code != http.StatusAccepted {
		t.Errorf("zipkin: %d", code)
	}
	if code := post(t, base+"/api/v1/write", "application/x-protobuf", sampleRemoteWrite()); code != http.StatusNoContent {
		t.Errorf("remote write: %d", code)
	}
	if code := post(t, base+"/api/traces", "application/x-thrift", []byte{0}); code != http.StatusAccepted {
		t.Errorf("empty jaeger batch: %d", code)
	}
	if code := post(t, base+"/api/v2/spans", "application/json", []byte("{")); code != http.StatusBadRequest {
		t.Errorf("bad zipkin: %d", code)
	}
	eventually(t, "backend got the span", func() bool { return backend.p.Stats.Get(model.Traces).Summary().Items == 1 })
	eventually(t, "backend got the sample", func() bool { return backend.p.Stats.Get(model.Metrics).Summary().Items == 1 })
	if d := proxy.p.Stats.Get(model.Traces).Detail(5); d.ByTransport["zipkin"] != 1 {
		t.Errorf("by transport %v", d.ByTransport)
	}
}
