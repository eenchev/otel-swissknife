package cluster

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/arrow"
	"github.com/eenchev/otel-swissknife/internal/checks"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
	"github.com/eenchev/otel-swissknife/internal/pipemap"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

func countsOf(instance, boot string, started time.Time, req, items uint64) *Live {
	return &Live{Instance: instance, Boot: boot, Started: started, Updated: time.Now(), Signals: map[model.Signal]LiveSignal{
		model.Traces: {Detail: stats.Detail{Summary: stats.Summary{
			Signal: model.Traces, Requests: req, Items: items, RequestsPerSec: 2,
			ByTransport: map[string]uint64{"grpc": req},
		}}},
	}}
}

func resetView(t *testing.T, st objstore.Store) (*LiveStore, *LiveView) {
	t.Helper()
	ls, err := NewLiveStore(st, "default")
	if err != nil {
		t.Fatal(err)
	}
	rs, err := NewResetStore(st, "default")
	if err != nil {
		t.Fatal(err)
	}
	v := NewLiveView(ls, 0, time.Minute)
	v.Resets = rs
	return ls, v
}

func publishAll(t *testing.T, ls *LiveStore, lives ...*Live) {
	t.Helper()
	for _, l := range lives {
		if err := ls.Publish(t.Context(), l); err != nil {
			t.Fatal(err)
		}
	}
}

// A stats reset takes the counters at the reset off: an ingestor that
// restarts after the reset counts in full, one without a baseline that
// started before is approximate.
func TestStatsReset(t *testing.T) {
	ls, v := resetView(t, store(t))
	old := time.Now().Add(-time.Hour)
	publishAll(t, ls, countsOf("ing-a", "b1", old, 10, 100), countsOf("ing-b", "b1", old, 5, 50))
	if err := v.ResetStats(t.Context(), model.Traces, "basic:ann", time.Now()); err != nil {
		t.Fatal(err)
	}
	d, err := v.Detail(t.Context(), model.Traces, 10)
	if err != nil || d.Requests != 0 || d.Items != 0 || d.RequestsPerSec != 4 || d.Reset == nil ||
		d.Reset.Approximate || d.Reset.Actor != "basic:ann" || len(d.Reset.NotReset) == 0 {
		t.Fatalf("right after the reset: %+v %+v %v", d.Summary, d.Reset, err)
	}
	// ing-a counts 3 more; ing-b restarts and counts 2.
	publishAll(t, ls, countsOf("ing-a", "b1", old, 13, 130), countsOf("ing-b", "b2", time.Now(), 2, 20))
	d, _ = v.Detail(t.Context(), model.Traces, 10)
	if d.Requests != 5 || d.Items != 50 || d.ByTransport["grpc"] != 5 || d.Reset.Approximate {
		t.Fatalf("after: %+v %+v", d.Summary, d.Reset)
	}
	// ing-c ran before the reset but had no record then.
	publishAll(t, ls, countsOf("ing-c", "b1", old, 7, 70))
	d, _ = v.Detail(t.Context(), model.Traces, 10)
	if d.Requests != 12 || !d.Reset.Approximate {
		t.Fatalf("an ingestor without a baseline: %+v %+v", d.Summary, d.Reset)
	}
	// Other signals keep their counters.
	if d, _ := v.Detail(t.Context(), model.Logs, 10); d.Reset != nil {
		t.Fatalf("logs: %+v", d.Reset)
	}
}

// A findings reset hides the rows last seen before it, per signal.
func TestFindingsReset(t *testing.T) {
	ls, v := resetView(t, store(t))
	before := time.Now().Add(-time.Minute)
	f := &Findings{Checks: checks.Report{Issues: []checks.Issue{
		{Signal: model.Traces, Rule: "a", Count: 3, LastSeen: before},
		{Signal: model.Logs, Rule: "b", Count: 1, LastSeen: before},
	}}}
	publishAll(t, ls, &Live{Instance: "an-1", Boot: "b1", Updated: time.Now(), Findings: f})
	if err := v.ResetFindings(t.Context(), "checks", model.Traces, "basic:ann", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := v.ResetFindings(t.Context(), "nope", "", "basic:ann", time.Now()); err == nil {
		t.Fatal("an unknown detector")
	}
	r := v.Checks(t.Context(), "")
	if len(r.Issues) != 1 || r.Issues[0].Signal != model.Logs || r.ResetAt == nil {
		t.Fatalf("all signals: %+v", r)
	}
	if r := v.Checks(t.Context(), model.Logs); len(r.Issues) != 1 || r.ResetAt != nil {
		t.Fatalf("logs: %+v", r)
	}
	// A row seen again after the reset shows again, with its whole count.
	f.Checks.Issues[0].LastSeen, f.Checks.Issues[0].Count = time.Now().Add(time.Second), 4
	publishAll(t, ls, &Live{Instance: "an-1", Boot: "b1", Updated: time.Now(), Findings: f})
	if r := v.Checks(t.Context(), model.Traces); len(r.Issues) != 1 || r.Issues[0].Count != 4 {
		t.Fatalf("seen again: %+v", r)
	}
	if err := v.ResetFindings(t.Context(), "cardinality", "", "a", time.Now()); err != nil {
		t.Fatal(err)
	}
	if o := v.Cardinality(t.Context()); o.ResetAt == nil {
		t.Fatalf("cardinality: %+v", o)
	}
}

// A storage error is an error; the reset record keeps the last version.
func TestResetStorageErrors(t *testing.T) {
	st := &objstoretest.Faulty{Store: store(t)}
	ls, v := resetView(t, st)
	publishAll(t, ls, countsOf("ing-a", "b1", time.Now().Add(-time.Hour), 10, 100))
	if err := v.ResetStats(t.Context(), model.Traces, "a", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Detail(t.Context(), model.Traces, 10); err != nil {
		t.Fatal(err)
	}
	st.SetFail(func(op, key string) error {
		if op == "get" && strings.HasPrefix(key, "resets/") {
			return errors.New("storage down")
		}
		return nil
	})
	if err := v.ResetStats(t.Context(), model.Logs, "a", time.Now()); err == nil {
		t.Fatal("a reset with the storage down must fail")
	}
	if d, _ := v.Detail(t.Context(), model.Traces, 10); d.Reset == nil || d.Requests != 0 {
		t.Fatalf("the last record stays: %+v %+v", d.Summary, d.Reset)
	}
	// A view that never read the record does not show the counters as
	// if no reset happened.
	_, fresh := resetView(t, st)
	if _, err := fresh.Detail(t.Context(), model.Traces, 10); err == nil {
		t.Fatal("no reset record read: the detail must fail")
	}
}

// The Arrow sizes of the ingestors add up. A reset takes the counts at the
// reset off.
func TestArrowSizesAndReset(t *testing.T) {
	ls, v := resetView(t, store(t))
	report := func(boot string, batches uint64) *Live {
		return &Live{Instance: "ing-" + boot, Boot: boot, Updated: time.Now(), Arrow: &arrow.Report{Rows: []arrow.SizeRow{
			{Side: "receiver", Signal: model.Traces, Batches: batches, ArrowBytes: 10 * batches, OTLPBytes: 40 * batches},
		}}}
	}
	rows := func(want ...uint64) {
		t.Helper()
		r, err := v.Arrow(t.Context(), "")
		if err != nil || len(r.Rows) != len(want) || (len(want) > 0 && r.Rows[0].Batches != want[0]) {
			t.Fatalf("%+v %v, want %v", r, err, want)
		}
	}
	rows()
	publishAll(t, ls, report("a", 2), report("b", 3), &Live{Instance: "ing-c", Boot: "c", Updated: time.Now()})
	rows(5)
	if err := v.ResetArrow(t.Context(), "basic:ann", time.Now()); err != nil {
		t.Fatal(err)
	}
	rows()
	publishAll(t, ls, report("a", 6), report("d", 1)) // d is a new boot
	rows(5)
	v.Resets = nil
	if v.ResetArrow(t.Context(), "a", time.Now()) == nil {
		t.Error("a reset without a store")
	}
}

// A clear of the requests and of the map hides what is from before it.
func TestClearRequestsAndMap(t *testing.T) {
	ls, v := resetView(t, store(t))
	now := time.Now()
	live := func(at ...time.Time) *Live {
		l := &Live{Instance: "ing-a", Boot: "b1", Updated: time.Now(), Map: &LiveMap{
			Pipelines: []pipemap.Pipeline{
				{Signal: model.Traces, Steps: []pipemap.Step{
					{Type: "filter", Name: "old", Kept: 5, LastSeen: now.Add(-time.Minute)},
					{Type: "filter", Name: "new", Kept: 7, LastSeen: now.Add(time.Minute)},
				}},
				{Signal: model.Logs},
			},
		}}
		reqs := make([]flow.RequestView, 0, len(at))
		for i, x := range at {
			reqs = append(reqs, flow.RequestView{ID: uint64(i + 1), Received: x})
			l.Map.Flows.Flows = append(l.Map.Flows.Flows, pipemap.Flow{
				Signal: model.Traces, Service: strconv.Itoa(i), LastSeen: x,
			})
		}
		l.Signals = map[model.Signal]LiveSignal{model.Traces: {Requests: reqs}}
		return l
	}
	publishAll(t, ls, live(now.Add(-time.Minute), now.Add(time.Minute)))
	for _, what := range []string{resetRequests, resetMap} {
		if err := v.ResetFindings(t.Context(), what, "", "a", now); err != nil {
			t.Fatal(err)
		}
	}
	reqs, err := v.Requests(t.Context(), model.Traces, "", 0)
	if err != nil || len(reqs) != 1 {
		t.Errorf("requests %+v %v", reqs, err)
	}
	m := v.Map(t.Context(), model.Traces)
	if fs := m.Flows; len(fs.Flows) != 1 || fs.Flows[0].Service != "1" || fs.ResetAt == nil {
		t.Errorf("map %+v", fs)
	}
	if ps := m.Pipelines; len(ps) != 1 || ps[0].Steps[0].Kept != 0 || ps[0].Steps[1].Kept != 7 {
		t.Errorf("pipelines %+v", ps)
	}
}
