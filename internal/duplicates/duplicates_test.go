package duplicates

import (
	"testing"
	"time"

	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

var base = time.Unix(1_700_000_000, 0)

func feed(d *Detector, msg proto.Message, recv time.Time) {
	s := d.Begin(recv)
	model.Walk(msg, s.Item)
	s.Done()
}

func find(r Report, sig model.Signal, svc string) *Source {
	for i := range r.Sources {
		if r.Sources[i].Signal == sig && r.Sources[i].Service == svc {
			return &r.Sources[i]
		}
	}
	return nil
}

func span(id byte) *tracepb.Span {
	return testutil.Span(1, id, 0, "GET /", tracepb.Span_SPAN_KIND_SERVER, 10, false)
}

func TestDuplicates(t *testing.T) {
	d := New()
	// A retry: the same spans in a second request. One span twice in one request.
	feed(d, testutil.Traces("api", span(1), span(2)), base)
	feed(d, testutil.Traces("api", span(1), span(2), span(3), span(3)), base.Add(time.Second))
	// The same gauge from one resource two times, and from another resource.
	feed(d, testutil.Gauge("db", "conns", 2), base)
	feed(d, testutil.Gauge("db", "conns", 2), base)
	feed(d, testutil.Gauge("db2", "conns", 2), base)
	// Logs: the same body two times is a duplicate, other bodies are not.
	info := logspb.SeverityNumber_SEVERITY_NUMBER_INFO
	feed(d, testutil.Logs("web", info, "a", "b"), base)
	feed(d, testutil.Logs("web", info, "a", "c"), base)
	// A span without an ID is not counted.
	noID := span(4)
	noID.SpanId = nil
	feed(d, testutil.Traces("api", noID), base)

	r := d.Report("")
	if s := find(r, model.Traces, "api"); s == nil || s.Items != 6 || s.Duplicates != 3 || s.SameRequest != 1 ||
		s.Example != "GET /" {
		t.Errorf("api: %+v", s)
	}
	if s := find(r, model.Metrics, "db"); s == nil || s.Items != 4 || s.Duplicates != 2 || s.SameRequest != 0 {
		t.Errorf("db: %+v", s)
	}
	if s := find(r, model.Metrics, "db2"); s == nil || s.Duplicates != 0 {
		t.Errorf("db2: %+v", s)
	}
	if s := find(r, model.Logs, "web"); s == nil || s.Items != 4 || s.Duplicates != 1 {
		t.Errorf("web: %+v", s)
	}
	if r.Sources[0].Service != "api" || r.Remembered != 10 {
		t.Errorf("order or remembered: %+v", r)
	}
	if got := len(d.Report(model.Logs).Sources); got != 1 {
		t.Errorf("logs only: %d", got)
	}
	if d.Total(model.Traces) != 3 || d.Total(model.Metrics) != 2 {
		t.Errorf("totals %d %d", d.Total(model.Traces), d.Total(model.Metrics))
	}
	d.Reset("")
	if r := d.Report(""); len(r.Sources) != 0 || r.Remembered != 0 || d.Total(model.Traces) != 3 {
		t.Errorf("after reset %+v", r)
	}
}

func TestWindowAndMaxItems(t *testing.T) {
	d := New()
	if err := d.SetSettings(config.Duplicates{Window: config.Duration(time.Minute), MaxItems: 2}); err != nil {
		t.Fatal(err)
	}
	feed(d, testutil.Traces("api", span(1)), base)
	// After the window, the same span is not a duplicate.
	feed(d, testutil.Traces("api", span(1)), base.Add(2*time.Minute))
	if s := find(d.Report(""), model.Traces, "api"); s.Duplicates != 0 {
		t.Errorf("after window: %+v", s)
	}
	// MaxItems 2: span 1 is forgotten early.
	at := base.Add(2*time.Minute + time.Second)
	feed(d, testutil.Traces("api", span(2)), at)
	feed(d, testutil.Traces("api", span(3)), at)
	feed(d, testutil.Traces("api", span(1)), at)
	r := d.Report("")
	if r.Forgotten == 0 || r.Remembered > 2 || r.Sources[0].Duplicates != 0 {
		t.Errorf("max items: %+v", r)
	}
}

func TestOverflowAndEmpty(t *testing.T) {
	d := New()
	feed(d, testutil.Traces("x"), base) // no items
	for i := range maxSources + 1 {
		feed(d, testutil.Traces(string(rune('a'+i%26))+string(rune(i)), span(1)), base)
	}
	r := d.Report("")
	if len(r.Sources) != maxSources || r.Overflow != 1 || d.Total(model.Traces) != maxSources {
		t.Errorf("overflow %d %d %d", len(r.Sources), r.Overflow, d.Total(model.Traces))
	}
}

func TestSettings(t *testing.T) {
	d := New()
	if err := d.SetSettings(config.Duplicates{Window: -1}); err == nil {
		t.Error("negative window")
	}
	if err := d.SetSettings(config.Duplicates{}); err != nil || d.Settings() != config.DefaultDuplicates() {
		t.Errorf("defaults %v %+v", err, d.Settings())
	}
}

func TestOneLargeRequestStaysInMaxItems(t *testing.T) {
	d := New()
	if err := d.SetSettings(config.Duplicates{Window: config.Duration(time.Minute), MaxItems: 3}); err != nil {
		t.Fatal(err)
	}
	feed(d, testutil.Traces("api", span(1), span(2), span(3), span(4), span(5), span(6)), base)
	if r := d.Report(""); r.Remembered != 3 || r.Forgotten != 3 {
		t.Errorf("one bulk request: remembered %d, forgotten %d", r.Remembered, r.Forgotten)
	}
}
