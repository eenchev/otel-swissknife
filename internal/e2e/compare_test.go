package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc/codes"

	"github.com/eenchev/otel-swissknife/internal/compare"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// A comparison sends the captured spans to two real OTLP backends, one
// over gRPC that accepts and one over HTTP that refuses, and shows the
// difference.
func TestCompareDestinations(t *testing.T) {
	good := newFakeBackend(t, nil)
	bad := newFakeBackend(t, func(int) reply { return reply{code: codes.InvalidArgument} })
	a := backendDest(good, tGRPC, "", false)
	b := backendDest(bad, "http/protobuf", "", false)
	b.Name, b.Primary = "vendor", false
	n := start(t, "primary", a, b)

	tail := tailOf(t, n.p.Captures, model.Traces)
	for i := range 3 {
		exportTraces(t, n.grpcAddr, testutil.Traces("shop",
			testutil.Span(1, byte(i+1), 0, "GET /a", tracepb.Span_SPAN_KIND_SERVER, 3, false)))
	}
	eventually(t, "3 spans in the tail", func() bool { return tail.Info().Buffered == 3 })

	code, out := postJSON(t, n.api.URL+"/api/v1/compare", map[string]any{
		"capture": "tail-traces", "destinations": []string{"backend", "vendor"}, "batch_size": 2,
	})
	var res compare.Result
	if code != http.StatusOK || json.Unmarshal(out, &res) != nil {
		t.Fatalf("compare: %d %s", code, out)
	}
	if res.Items != 3 || res.Requests != 2 {
		t.Fatalf("result %+v", res)
	}
	if d := res.Destinations[0]; d.OK != 2 || d.Accepted != 3 {
		t.Errorf("backend %+v", d)
	}
	if d := res.Destinations[1]; d.Failed != 2 || d.Codes[0].Value != "400" {
		t.Errorf("vendor %+v", d)
	}
	if !strings.Contains(strings.Join(res.Differences, " "), "backend accepted 3 items, vendor accepted 0.") {
		t.Errorf("differences %v", res.Differences)
	}
	if code, out := postJSON(t, n.api.URL+"/api/v1/compare", map[string]any{
		"capture": "tail-traces", "destinations": []string{"backend"},
	}); code != http.StatusBadRequest {
		t.Errorf("one destination: %d %s", code, out)
	}
	if code, _ := postJSON(t, n.api.URL+"/api/v1/compare", map[string]any{
		"capture": "nope", "destinations": []string{"backend", "vendor"},
	}); code != http.StatusNotFound {
		t.Errorf("unknown capture: %d", code)
	}
}
