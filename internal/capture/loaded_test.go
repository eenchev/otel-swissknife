package capture

import (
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
	"github.com/eenchev/otel-swissknife/internal/wire"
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
		got, err := decodeRecord(b)
		if err != nil {
			t.Fatal(err)
		}
		if got.maps != nil || got.body.maps.Value() != nil {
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
	if err := json.Unmarshal([]byte(`{"seq":1,"signal":"logs","item":{"body":"x"},"otlp":{"resourceLogs":7}}`), &r); err == nil {
		t.Error("bad OTLP data works")
	}
}

// A stored item and an item of a bundle have all fields of the captured one.
func TestRecordRoundTrip(t *testing.T) {
	want := oneOf(t, model.Traces, testutil.Traces("svc",
		testutil.Span(1, 2, 0, "op", tracepb.Span_SPAN_KIND_SERVER, 1, true, testutil.Str("http.route", "/api"))))[0]
	want.ExemplarTraceIDs, want.EventID, want.SampleRatio = []string{"a", "b"}, "ev-1", 0.25
	js := func(r *Record) string {
		t.Helper()
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	want.origin = nil // the partition of a stored item and a bundle do not have it
	b, err := want.Encode()
	if err != nil {
		t.Fatal(err)
	}
	stored, err := decodeRecord(b)
	if err != nil {
		t.Fatal(err)
	}
	stored.Seq, stored.Captured = want.Seq, want.Captured
	if js(stored) != js(want) {
		t.Errorf("stored\n%s, want\n%s", js(stored), js(want))
	}
	if b, err = json.Marshal(want.saved()); err != nil {
		t.Fatal(err)
	}
	var bundled Record
	if err := json.Unmarshal(b, &bundled); err != nil {
		t.Fatal(err)
	}
	if js(&bundled) != js(want) {
		t.Errorf("bundled\n%s, want\n%s", js(&bundled), js(want))
	}
	for _, bad := range [][]byte{nil, []byte("{}"), b[:len(b)/2], wire.PutString(nil, fSignal, "x"), wire.PutString(nil, fSignal, "logs")} {
		if _, err := decodeRecord(bad); err == nil {
			t.Errorf("%q decodes", bad)
		}
	}
}

// The items of the store are the items only, without the updates.
func TestDecodeStoredLeavesOutUpdates(t *testing.T) {
	c := storedSpans(t, 10)
	meta, err := json.Marshal(savedSession{Spec: Definition{ID: "c", Signal: model.Traces}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := (&update{Delivery: &flow.Delivery{}}).encode()
	if err != nil {
		t.Fatal(err)
	}
	c.Meta = meta
	c.Items = append(c.Items, storage.Item{Seq: 99, Time: time.Now(), Data: b})
	if sig, recs, err := decodeStored([]storage.Capture{c}); err != nil || sig != model.Traces || len(recs) != 10 {
		t.Errorf("%s: %d records, %v", sig, len(recs), err)
	}
}

func TestUpdateRoundTrip(t *testing.T) {
	want := &flow.Delivery{}
	b, err := (&update{Delivery: want}).encode()
	if err != nil || !isUpdate(b) {
		t.Fatalf("%q %v", b, err)
	}
	if got, err := decodeUpdate(b); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v %v", got, err)
	}
	for _, bad := range [][]byte{nil, wire.PutString(nil, fDelivery, "{"), wire.PutString(nil, fDelivery, "null")} {
		if _, err := decodeUpdate(bad); err == nil {
			t.Errorf("%q decodes", bad)
		}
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
		c.Items = append(c.Items, storage.Item{Seq: r.Seq, Time: r.Captured, Data: b})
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
