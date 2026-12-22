package capture

import (
	"bytes"
	"encoding/json"
	"reflect"
	"runtime"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/storage"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// oneOf captures the items of req and returns their records.
func oneOf(tb testing.TB, sig model.Signal, req proto.Message) []*Record {
	tb.Helper()
	m := NewManager(10000, "")
	model.Walk(req, func(v *model.View) { m.Offer(v, flow.NewRequest(sig, "grpc", "", "", 0, 100)) })
	return tailOf(tb, m, sig).Records()
}

// A loaded record makes its maps from its OTLP data at the first read. They
// are the maps of the captured item.
func TestLoadedMapsAreThoseOfTheItem(t *testing.T) {
	for sig, req := range map[model.Signal]proto.Message{
		model.Traces: testutil.Traces("svc", testutil.Span(1, 2, 0, "op", tracepb.Span_SPAN_KIND_SERVER, 1, true,
			testutil.Str("http.route", "/api"), testutil.Int("n", 7))),
		model.Logs:     testutil.Logs("svc", logspb.SeverityNumber_SEVERITY_NUMBER_WARN, "hello"),
		model.Metrics:  testutil.Gauge("svc", "queue.size", 1),
		model.Profiles: testutil.Profiles("svc", "cpu", 1, testutil.Stack{Frames: []string{"a", "b"}, Value: 3}),
	} {
		live := oneOf(t, sig, req)[0]
		b, err := live.Encode()
		if err != nil {
			t.Fatal(err)
		}
		var keys map[string]json.RawMessage
		if err := json.Unmarshal(b, &keys); err != nil || keys["item"] != nil || keys["resource"] != nil || keys["scope"] != nil {
			t.Errorf("%s: the stored item has its content twice: %s", sig, b)
		}
		var got Record
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		if got.maps != nil || got.loaded.maps.Value() != nil {
			t.Errorf("%s: the load made the maps", sig)
		}
		if !reflect.DeepEqual(got.Item(), live.Item()) || !reflect.DeepEqual(got.Resource(), live.Resource()) ||
			!reflect.DeepEqual(got.Scope(), live.Scope()) {
			t.Errorf("%s: item %v, want %v", sig, got.Item(), live.Item())
		}
		if got.searchText() != live.searchText() {
			t.Errorf("%s: search text %q, want %q", sig, got.searchText(), live.searchText())
		}
	}
}

func TestLoadedWithoutOTLP(t *testing.T) {
	var r Record
	if err := json.Unmarshal([]byte(`{"seq":1,"signal":"logs","item":{"body":"x"}}`), &r); err != nil {
		t.Fatal(err)
	}
	if r.Item()["body"] != "x" {
		t.Errorf("item %v", r.Item())
	}
	if b, err := r.Encode(); err != nil || !bytes.Contains(b, []byte(`"body":"x"`)) {
		t.Errorf("a new save loses the item: %s, %v", b, err)
	}
	if err := json.Unmarshal([]byte(`{"seq":1,"signal":"logs","item":{"body":"x"},"otlp":{"resourceLogs":7}}`), &r); err != nil {
		t.Fatal(err)
	}
	if r.Item()["error"] == nil {
		t.Errorf("bad OTLP data: item %v", r.Item())
	}
}

// storedSpans are n stored spans, 10 of each request.
func storedSpans(tb testing.TB, n int) storage.Capture {
	tb.Helper()
	m := NewManager(n, "")
	for i := 0; i < n; i += 10 {
		spans := make([]*tracepb.Span, 10)
		for j := range spans {
			spans[j] = testutil.Span(byte(i), byte(j), 0, "GET /api/orders", tracepb.Span_SPAN_KIND_SERVER, 1, false,
				testutil.Str("http.route", "/api/orders"), testutil.Str("url.full", "https://shop.example.com/api/orders?page=1"),
				testutil.Str("user_agent.original", "Mozilla/5.0"), testutil.Int("http.response.status_code", 200))
		}
		offerTraces(m, flow.NewRequest(model.Traces, "grpc", "10.0.0.1:4317", "otel-go", 1000, 100), spans...)
	}
	c := storage.Capture{ID: "c"}
	for _, r := range tailOf(tb, m, model.Traces).Records() {
		b, err := r.Encode()
		if err != nil {
			tb.Fatal(err)
		}
		it, err := storage.NewItem(b)
		if err != nil {
			tb.Fatal(err)
		}
		c.Items = append(c.Items, it)
	}
	return c
}

// The items of one request share its record.
func TestLoadedItemsShareRequest(t *testing.T) {
	recs := NewManager(10, "").decodePart(storedSpans(t, 20), true, time.Time{}, nil)
	if len(recs) != 20 {
		t.Fatalf("%d records", len(recs))
	}
	if &recs[0].loaded.request[0] != &recs[9].loaded.request[0] || &recs[9].loaded.request[0] == &recs[10].loaded.request[0] {
		t.Error("the items of one request do not share it, or share the wrong one")
	}
}

// BenchmarkLoadedMemory is the memory of one loaded item (B/item): Main
// keeps all captured items of the cluster. Run:
// go test ./internal/capture -run xxx -bench LoadedMemory
func BenchmarkLoadedMemory(b *testing.B) {
	const n = 10_000
	c := storedSpans(b, n)
	m := NewManager(n, "")
	heap := func() uint64 {
		var ms runtime.MemStats
		runtime.GC()
		runtime.GC()
		runtime.ReadMemStats(&ms)
		return ms.HeapAlloc
	}
	for b.Loop() {
		before := heap()
		recs := m.decodePart(c, true, time.Time{}, nil)
		b.ReportMetric(float64(heap()-before)/n, "B/item")
		for _, r := range recs {
			_ = r.searchText()
		}
		b.ReportMetric(float64(heap()-before)/n, "B/item-after-read")
		runtime.KeepAlive(recs)
	}
	runtime.KeepAlive(c)
}
