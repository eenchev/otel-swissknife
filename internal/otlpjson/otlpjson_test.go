package otlpjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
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

// The ids change without a decoding of the JSON: the result is the same as
// with one.
func TestRewriteIDsLikeADecoding(t *testing.T) {
	for _, in := range []string{
		`{"traceId":"5b8efff798038103d269b633813fc60c","spanId" : "eee19b7ec3c1b174"}`,
		`{"a":["traceId","00ff"],"b":{"key":"spanId","value":{"stringValue":"00ff"}},"trace_id":null,"span_id":7}`,
		`{ "x\"traceId": "00ff", "links":[{"traceId":"00ff"},{"spanId":""}], "s":"a \\" }`,
		`{"traceId":"not hex","parentSpanId":{"traceId":"00ff"}}`,
		`[]`, `"traceId"`, `7`,
	} {
		want, err := lenient([]byte(in))
		if err != nil {
			t.Fatal(err)
		}
		for _, compact := range []bool{true, false} {
			var g, w any
			got := rewriteIDs([]byte(in), hexToB64, compact)
			if err := errors.Join(json.Unmarshal(got, &g), json.Unmarshal(want, &w)); err != nil || !reflect.DeepEqual(g, w) {
				t.Errorf("%s\n got %s\nwant %s (%v)", in, got, want, err)
			}
		}
	}
}

// Input that protojson refuses and encoding/json reads still works, and
// broken input is an error, not a panic.
func TestUnmarshalLenientAndBroken(t *testing.T) {
	var req coltracepb.ExportTraceServiceRequest
	for _, in := range []string{
		`{"resourceSpans":[],"resourceSpans":[{"schemaUrl":"x"}]}`,
		"{\"resourceSpans\":[{\"schemaUrl\":\"\xff\"}]}",
	} {
		if err := Unmarshal([]byte(in), &req); err != nil || len(req.ResourceSpans) != 1 {
			t.Errorf("%q: %v", in, err)
		}
	}
	whole := `{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"5b8efff798038103d269b633813fc60c","name":"a\\"}]}]}]}`
	for i := range len(whole) {
		if err := Unmarshal([]byte(whole[:i]), &req); err == nil {
			t.Errorf("%q: no error", whole[:i])
		}
	}
}
