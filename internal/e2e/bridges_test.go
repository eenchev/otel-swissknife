package e2e

import (
	"bytes"
	"math"
	"net/http"
	"testing"

	"github.com/klauspost/compress/s2"
	"google.golang.org/protobuf/encoding/protowire"

	"github.com/eenchev/otel-swissknife/internal/config"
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
	eventually(t, "zipkin counted", func() bool { return proxy.p.Stats.Get(model.Traces).Detail(5).ByTransport["zipkin"] == 1 })
}

// Prometheus sets Content-Encoding: snappy on each remote write.
func TestRemoteWriteContentEncoding(t *testing.T) {
	proxy := start(t, "primary", config.Destination{Name: "main", Type: config.TypeBlackhole, Primary: true})
	for enc, want := range map[string]int{"snappy": http.StatusNoContent, "": http.StatusNoContent, "gzip": http.StatusBadRequest} {
		req, err := http.NewRequest(http.MethodPost, "http://"+proxy.httpAddr+"/api/v1/write", bytes.NewReader(sampleRemoteWrite()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-protobuf")
		req.Header.Set("Content-Encoding", enc)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("encoding %q: status %d, want %d", enc, res.StatusCode, want)
		}
	}
}

// Remote write 2.0 is chosen by the content type and answers with the
// written counts.
func TestRemoteWriteV2(t *testing.T) {
	backend := start(t, "async")
	proxy := start(t, "primary", grpcDest("main", backend.grpcAddr))
	var req []byte
	for _, s := range []string{"", "__name__", "up", "job", "api"} {
		req = protowire.AppendBytes(protowire.AppendTag(req, 4, protowire.BytesType), []byte(s))
	}
	ts := protowire.AppendBytes(protowire.AppendTag(nil, 1, protowire.BytesType), []byte{1, 2, 3, 4})
	smp := protowire.AppendFixed64(protowire.AppendTag(nil, 1, protowire.Fixed64Type), math.Float64bits(1))
	ts = protowire.AppendBytes(protowire.AppendTag(ts, 2, protowire.BytesType), smp)
	req = protowire.AppendBytes(protowire.AppendTag(req, 5, protowire.BytesType), ts)
	res, err := http.Post("http://"+proxy.httpAddr+"/api/v1/write",
		"application/x-protobuf;proto=io.prometheus.write.v2.Request", bytes.NewReader(s2.EncodeSnappy(nil, req)))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent || res.Header.Get("X-Prometheus-Remote-Write-Samples-Written") != "1" {
		t.Errorf("status %d headers %v", res.StatusCode, res.Header)
	}
	eventually(t, "backend got the sample", func() bool { return backend.p.Stats.Get(model.Metrics).Summary().Items == 1 })
}
