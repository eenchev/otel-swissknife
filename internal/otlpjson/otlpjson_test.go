package otlpjson

import (
	"bytes"
	"strings"
	"testing"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
)

func TestHexIDsRoundTrip(t *testing.T) {
	in := `{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"5b8efff798038103d269b633813fc60c","spanId":"eee19b7ec3c1b174","parentSpanId":"eee19b7ec3c1b173","name":"x","kind":2,"startTimeUnixNano":"1"}]}]}]}`
	var req coltracepb.ExportTraceServiceRequest
	if err := Unmarshal([]byte(in), &req); err != nil {
		t.Fatal(err)
	}
	sp := req.ResourceSpans[0].ScopeSpans[0].Spans[0]
	if len(sp.TraceId) != 16 || sp.TraceId[0] != 0x5b || len(sp.ParentSpanId) != 8 {
		t.Fatalf("ids not decoded as hex: %x %x", sp.TraceId, sp.ParentSpanId)
	}
	out, err := Marshal(&req)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte(`"traceId":"5b8efff798038103d269b633813fc60c"`)) {
		t.Errorf("trace id not hex in output: %s", out)
	}
	var again coltracepb.ExportTraceServiceRequest
	if err := Unmarshal(out, &again); err != nil || !proto.Equal(&req, &again) {
		t.Errorf("round trip changed the request: %v", err)
	}
}

func TestUnmarshalErrors(t *testing.T) {
	var req coltracepb.ExportTraceServiceRequest
	if err := Unmarshal([]byte(`{"resourceSpans": 3}`), &req); err == nil {
		t.Error("expected an error")
	}
	if err := Unmarshal([]byte(`{`), &req); err == nil || !strings.Contains(err.Error(), "JSON") && !strings.Contains(err.Error(), "unexpected") {
		t.Errorf("unexpected error %v", err)
	}
}
