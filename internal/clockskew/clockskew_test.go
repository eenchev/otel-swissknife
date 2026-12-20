package clockskew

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

// The test items happen at 1_700_000_000 s (+ their duration).
var base = time.Unix(1_700_000_000, 0)

func feed(t *Tracker, msg proto.Message, recv time.Time) {
	model.Walk(msg, func(v *model.View) { t.Observe(v, recv) })
}

func find(r Report, sig model.Signal, svc string) *Source {
	for i := range r.Sources {
		if r.Sources[i].Signal == sig && r.Sources[i].Service == svc {
			return &r.Sources[i]
		}
	}
	return nil
}

func TestClockSkew(t *testing.T) {
	tr := New()
	span := testutil.Traces("ahead", testutil.Span(1, 1, 0, "GET /", tracepb.Span_SPAN_KIND_SERVER, 10_000, false))
	feed(tr, span, base) // the span ends 10 s after the receive time
	feed(tr, testutil.Gauge("late", "queue", 2), base.Add(10*time.Minute))
	feed(tr, testutil.Logs("fine", logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "a"), base.Add(time.Second))
	noTime := testutil.Logs("fine", logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "b")
	noTime.ResourceLogs[0].ScopeLogs[0].LogRecords[0].TimeUnixNano = 0
	feed(tr, noTime, base)
	observed := testutil.Logs("obs", logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "c")
	lr := observed.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	lr.TimeUnixNano, lr.ObservedTimeUnixNano = 0, uint64(base.UnixNano())
	feed(tr, observed, base)

	r := tr.Report("")
	if len(r.Sources) != 4 || r.NoTime != 1 || r.Sources[0].Status == StatusOK {
		t.Fatalf("report %+v", r)
	}
	if s := find(r, model.Traces, "ahead"); s == nil || s.Status != StatusAhead || s.Ahead != 1 ||
		s.MinOffsetMs != -10_000 || s.Example != "GET /" {
		t.Errorf("ahead: %+v", s)
	}
	if s := find(r, model.Metrics, "late"); s == nil || s.Status != StatusLate || s.Late != 2 || s.AvgOffsetMs != 600_000 {
		t.Errorf("late: %+v", s)
	}
	if s := find(r, model.Logs, "fine"); s == nil || s.Status != StatusOK || s.MaxOffsetMs != 1000 {
		t.Errorf("fine: %+v", s)
	}
	if s := find(r, model.Logs, "obs"); s == nil || s.Items != 1 {
		t.Errorf("observed time: %+v", s)
	}
	if got := tr.Report(model.Metrics); len(got.Sources) != 1 {
		t.Errorf("metrics only: %+v", got.Sources)
	}
	if a, l := tr.Totals(model.Metrics); a != 0 || l != 2 {
		t.Errorf("totals %d %d", a, l)
	}

	// A larger tolerance accepts the span.
	if err := tr.SetSettings(config.ClockSkew{FutureTolerance: config.Duration(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if tr.Settings().MaxDelay.D() != 5*time.Minute {
		t.Errorf("default max delay %+v", tr.Settings())
	}
	tr.Reset("")
	feed(tr, span, base)
	if s := find(tr.Report(""), model.Traces, "ahead"); s == nil || s.Status != StatusOK {
		t.Errorf("after reset and tolerance: %+v", s)
	}
	if a, _ := tr.Totals(model.Traces); a != 1 {
		t.Errorf("reset must keep the totals, got %d", a)
	}
	if err := tr.SetSettings(config.ClockSkew{MaxDelay: -1}); err == nil {
		t.Error("negative max delay")
	}
}

func TestMaxSources(t *testing.T) {
	tr := New()
	for i := range maxSources + 3 {
		feed(tr, testutil.Gauge(string(rune('a'+i%26))+string(rune(i)), "m", 1), base)
	}
	if r := tr.Report(""); len(r.Sources) != maxSources || r.Overflow != 3 {
		t.Errorf("%d sources, overflow %d", len(r.Sources), r.Overflow)
	}
}
