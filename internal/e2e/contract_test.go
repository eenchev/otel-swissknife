package e2e

import (
	"encoding/json"
	"net/http"
	"testing"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/contract"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// A contract checked on the traces tail through the API.
func TestContractCheck(t *testing.T) {
	proxy := start(t, "async")
	url := proxy.api.URL + "/api/v1/contracts/check"
	tail := tailOf(t, proxy.p.Captures, model.Traces)
	exportTraces(t, proxy.grpcAddr, testutil.Traces("shop",
		testutil.Span(1, 1, 0, "GET /a", tracepb.Span_SPAN_KIND_SERVER, 3, false, testutil.Str("http.route", "/a")),
		testutil.Span(1, 2, 0, "GET /b", tracepb.Span_SPAN_KIND_SERVER, 3, false),
	))
	eventually(t, "2 spans in the tail", func() bool { return tail.Info().Buffered == 2 })

	const c = `rules: [{name: route, signal: traces, require: [attributes.http.route]}]`
	code, out := postJSON(t, url, map[string]any{"contract": c, "capture": "tail-traces"})
	if code != http.StatusOK {
		t.Fatalf("check: %d %s", code, out)
	}
	var res contract.Result
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatal(err)
	}
	r := res.Rules[0]
	if res.Passed || r.Checked != 2 || r.Failed != 1 || r.Problems[0].Item != "GET /b" || r.Problems[0].Seq == 0 {
		t.Fatalf("result %+v", res)
	}
	for _, tc := range []struct {
		body map[string]any
		code int
	}{
		{map[string]any{"contract": c}, 400},
		{map[string]any{"contract": "rules: []", "capture": "tail-traces"}, 400},
		{map[string]any{"contract": c, "capture": "nope"}, 404},
		{map[string]any{"contract": c, "capture": "tail-traces", "source": "disk"}, 400},
	} {
		if code, out := postJSON(t, url, tc.body); code != tc.code {
			t.Errorf("%v: %d %s, want %d", tc.body, code, out, tc.code)
		}
	}
}
