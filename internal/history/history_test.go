package history

import (
	"encoding/json"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

func traffic(reg *stats.Registry, items int) {
	s := reg.Get(model.Traces)
	r := s.Begin("grpc", 100)
	r.AddItems(items)
	r.Done()
	s.Sent("main", int64(items), 1, 20*time.Millisecond)
	s.Rejected("grpc", stats.ReasonDecode)
}

func counter(vals map[string]uint64) TopSource {
	return TopSource{Dim: "service", Read: func(sig model.Signal) map[string]uint64 {
		if sig != model.Traces {
			return nil
		}
		return maps.Clone(vals)
	}}
}

func TestValidate(t *testing.T) {
	m, h := time.Minute, time.Hour
	for _, bad := range [][]Level{
		nil,
		{{Step: 30 * time.Second, Keep: h}},
		{{Step: m, Keep: time.Second}},
		{{Step: 10 * m, Keep: h}},
		{{Step: m, Keep: h}, {Step: m, Keep: h}},
		{{Step: 2 * m, Keep: h}, {Step: 3 * m, Keep: h}},
	} {
		if Validate(bad) == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if err := Validate([]Level{{m, 7 * 24 * h}, {h, 90 * 24 * h}}); err != nil {
		t.Error(err)
	}
}

func TestEngine(t *testing.T) {
	reg := stats.NewRegistry()
	store := storage.NewMemHistory()
	svc := map[string]uint64{"a": 5}
	e, err := New(reg, store, []Level{{time.Minute, 24 * time.Hour}, {time.Hour, 30 * 24 * time.Hour}}, 10, counter(svc))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	e.Start(now)
	traffic(reg, 7)
	svc["a"], svc["b"] = 8, 2 // a counted 3 since the start, b 2
	reg.Event(stats.EventReload, "x", model.Traces)
	// The traffic can be in the next second: the queries see it then.
	now = time.Now()

	// Before the step ends, nothing is written, but a query sees the step
	// in progress.
	e.Tick(now)
	res, err := e.Query(Query{Signal: model.Traces, From: now.Add(-10 * time.Minute)}, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.StepSeconds != 60 || res.Totals.Items != 7 || res.Totals.Rejected != 1 || res.Totals.Failed != 1 {
		t.Fatalf("pending: %+v", res.Totals)
	}
	if len(res.Totals.Destinations) != 1 || res.Totals.LatencyP95Ms == nil || len(res.Totals.Events) != 1 {
		t.Errorf("pending dests/latency/events: %+v", res.Totals)
	}
	if got := res.Top["service"]; len(got) != 2 || got[0] != (stats.Count{Key: "a", Count: 3}) {
		t.Errorf("pending top: %v", got)
	}

	// After an hour of ticks, the minute and the hour rows are stored.
	later := now.Add(61 * time.Minute)
	e.Tick(later)
	if rows, _ := store.Read(time.Minute, time.Time{}, time.Time{}); len(rows) != 1 {
		t.Errorf("minute rows: %d", len(rows))
	}
	if rows, _ := store.Read(time.Hour, time.Time{}, time.Time{}); len(rows) != 1 {
		t.Errorf("hour rows: %d", len(rows))
	}
	res, err = e.Query(Query{Signal: model.Traces, From: now.Add(-time.Hour), To: later, Step: time.Hour}, later)
	if err != nil || res.Totals.Items != 7 || res.StepSeconds != 3600 {
		t.Fatalf("hour query: %+v %v", res.Totals, err)
	}
	if got := res.Top["service"]; len(got) != 2 || got[0].Count != 3 || got[1] != (stats.Count{Key: "b", Count: 2}) {
		t.Errorf("hour top: %v", got)
	}
	var withItems int
	for _, p := range res.Points {
		if p.Items > 0 {
			withItems++
		}
	}
	if withItems != 1 {
		t.Errorf("hour points %+v", res.Points)
	}
	// The automatic step for 30 days is the hour.
	res, _ = e.Query(Query{Signal: model.Traces, From: later.Add(-30 * 24 * time.Hour)}, later)
	if res.StepSeconds != 3600 || res.HistoryFrom.IsZero() {
		t.Errorf("30d step %d from %v", res.StepSeconds, res.HistoryFrom)
	}
	if ok, failed := e.Writes(); ok != 2 || failed != 0 {
		t.Errorf("writes %d %d", ok, failed)
	}
	u, err := e.Usage()
	if err != nil || len(u) != 2 || u[0].Rows != 1 || u[1].Step != "1h" || Short(90*time.Second) != "1m30s" || u[1].Bytes == 0 {
		t.Errorf("usage %+v %v", u, err)
	}
	// Old rows go: one day later the minute row is pruned.
	e.Tick(later.Add(25 * time.Hour))
	if rows, _ := store.Read(time.Minute, time.Time{}, time.Time{}); len(rows) != 0 {
		t.Errorf("minute rows after a day: %d", len(rows))
	}
	if err := e.Clear(time.Now()); err != nil {
		t.Fatal(err)
	}
	if rows, _ := store.Read(time.Hour, time.Time{}, time.Time{}); len(rows) != 0 {
		t.Errorf("after clear: %d", len(rows))
	}
}

func TestQueryErrors(t *testing.T) {
	e, _ := New(stats.NewRegistry(), storage.NewMemHistory(), []Level{{time.Minute, time.Hour}}, 0)
	now := time.Now()
	e.Start(now)
	if _, err := e.Query(Query{Signal: model.Logs, From: now.Add(time.Hour)}, now); err == nil {
		t.Error("from after to accepted")
	}
	if _, err := e.Query(Query{Signal: model.Logs, From: now.Add(-time.Hour), Step: time.Hour}, now); !errors.Is(err, ErrStep) {
		t.Errorf("unknown step: %v", err)
	}
	if _, err := e.Query(Query{Signal: model.Logs, From: now.Add(-365 * 24 * time.Hour)}, now); err == nil {
		t.Error("too many points accepted")
	}
	res, err := e.Query(Query{Signal: model.Logs, From: now.Add(-time.Hour)}, now)
	if err != nil || len(res.Points) < 60 || res.Totals.Items != 0 || len(res.Top) != 0 {
		t.Errorf("empty: %d points %+v %v", len(res.Points), res.Totals, err)
	}
	if _, err := New(nil, nil, nil, 0); err == nil {
		t.Error("no levels accepted")
	}
}

// After a restart, the hour in progress gets the minutes that the store
// already has.
func TestStartResumesHour(t *testing.T) {
	store := storage.NewMemHistory()
	reg := stats.NewRegistry()
	levels := []Level{{time.Minute, time.Hour}, {time.Hour, 24 * time.Hour}}
	e, _ := New(reg, store, levels, 5)
	now := time.Now()
	e.Start(now)
	traffic(reg, 4)
	e.Tick(now.Add(time.Minute))
	e2, _ := New(stats.NewRegistry(), store, levels, 5)
	e2.Start(now.Add(2 * time.Minute))
	start, w := e2.pending(levels[1], model.Traces, now.Add(2*time.Minute))
	if w.Items != 4 || start != floorTo(now.Unix(), time.Hour) {
		// The test can run over an hour boundary; then the hour is new.
		if floorTo(now.Unix(), time.Hour) == floorTo(now.Add(2*time.Minute).Unix(), time.Hour) {
			t.Errorf("resumed hour: %d %+v", start, w)
		}
	}
}

func TestWindowAdd(t *testing.T) {
	var w stats.Window
	w.Add(stats.Window{Items: 1, Dests: []stats.DestFailed{{Name: "b", Items: 1}, {Name: "a", Items: 2}}})
	w.Add(stats.Window{Items: 2, Dests: []stats.DestFailed{{Name: "a", Items: 1, Failed: 1}}, Latency: make([]uint64, 17)})
	if w.Items != 3 || len(w.Dests) != 2 || w.Dests[0] != (stats.DestFailed{Name: "a", Items: 3, Failed: 1}) || w.Latency == nil {
		t.Errorf("%+v", w)
	}
	if stats.PercentilesOf([]uint64{1}) != nil || len(stats.LatencyBoundsMs()) != 16 {
		t.Error("percentiles of a bad slice")
	}
}

func TestGaugeTop(t *testing.T) {
	reg := stats.NewRegistry()
	store := storage.NewMemHistory()
	series := map[string]uint64{"m1": 10}
	src := TopSource{Dim: "metric_series", Gauge: true, Read: func(model.Signal) map[string]uint64 { return maps.Clone(series) }}
	e, _ := New(reg, store, []Level{{time.Minute, time.Hour}, {time.Hour, 24 * time.Hour}}, 5, src)
	now := time.Now()
	e.Start(now)
	e.Tick(now.Add(time.Minute))
	series["m1"] = 4
	e.Tick(now.Add(2 * time.Minute))
	res, _ := e.Query(Query{Signal: model.Metrics, From: now.Add(-time.Minute)}, now.Add(2*time.Minute))
	if got := res.Top["metric_series"]; len(got) != 1 || got[0].Count != 10 {
		t.Errorf("gauge keeps the highest: %v", got)
	}
}

// A query that ends just after a step boundary sees the step that
// starts at the boundary.
func TestQueryAtStepBoundary(t *testing.T) {
	reg := stats.NewRegistry()
	e, err := New(reg, storage.NewMemHistory(), []Level{{time.Minute, time.Hour}}, 10)
	if err != nil {
		t.Fatal(err)
	}
	m := time.Now().Truncate(time.Minute)
	e.Start(m.Add(-time.Minute))
	e.Tick(m) // the step before m is written; the step at m is in progress
	traffic(reg, 7)
	res, err := e.Query(Query{Signal: model.Traces, From: m.Add(-10 * time.Minute), To: m.Add(100 * time.Millisecond)},
		time.Now())
	if err != nil || res.Totals.Items != 7 {
		t.Fatalf("boundary: %+v %v", res.Totals, err)
	}
}

// failing is a store that refuses its writes while down is true.
type failing struct {
	storage.History
	down bool
}

func (f *failing) Append(step time.Duration, rows []storage.HistoryRow) error {
	if f.down {
		return errors.New("the store is down")
	}
	return f.History.Append(step, rows)
}

// The rows of a store outage go to the store after it.
func TestOutageKeepsRows(t *testing.T) {
	st := &failing{History: storage.NewMemHistory(), down: true}
	reg := stats.NewRegistry()
	e, err := New(reg, st, []Level{{time.Minute, time.Hour}}, 5)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	e.Start(now)
	traffic(reg, 4)
	e.Tick(now.Add(time.Minute + time.Second))
	st.down = false
	reg.Event(stats.EventReload, "x") // data for the next row, at the time now
	e.mu.Lock()
	e.write(time.Minute, floorTo(now.Unix(), time.Minute)+60, map[model.Signal]*SignalRow{model.Logs: {}})
	e.mu.Unlock()
	rows, err := st.Read(time.Minute, time.Time{}, time.Time{})
	if err != nil || len(rows) != 2 || signalRow(rows[0], model.Traces).Items != 4 {
		t.Errorf("rows %v, %v", rows, err)
	}
	if len(e.unsaved) != 0 {
		t.Errorf("unsaved %v", e.unsaved)
	}
}

// The step in progress is older than the seconds after it: the events stay
// in the order of their times.
func TestEventsInOrder(t *testing.T) {
	var w stats.Window
	w.Add(stats.Window{Events: []stats.Event{{Time: 9}}})
	w.Add(stats.Window{Events: []stats.Event{{Time: 3}, {Time: 5}}})
	if w.Events[0].Time != 3 || w.Events[2].Time != 9 {
		t.Errorf("events %v", w.Events)
	}
}

// A removal also takes the seconds since the last step, and keeps the ones
// after its time.
func TestClearInProgress(t *testing.T) {
	reg, names := stats.NewRegistry(), map[string]uint64{"a": 1}
	e, err := New(reg, storage.NewMemHistory(), []Level{{time.Minute, time.Hour}, {time.Hour, 24 * time.Hour}}, 5, counter(names))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	e.Start(now)
	names["a"] = 5
	r := reg.Get(model.Traces).Begin("grpc", 10)
	r.AddItems(3)
	r.Done()
	items := func() uint64 {
		res, err := e.Query(Query{Signal: model.Traces, From: now.Add(-time.Hour)}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if res.Totals.Items == 0 && len(res.Top["service"]) > 0 {
			t.Errorf("no items, but the top lists %v", res.Top)
		}
		return res.Totals.Items
	}
	for _, c := range []struct {
		at   time.Time
		want uint64
	}{{now.Add(-time.Minute), 3}, {time.Now(), 0}, {now.Add(time.Hour), 0}} {
		if err := e.Clear(c.at); err != nil {
			t.Fatal(err)
		}
		if n := items(); n != c.want {
			t.Errorf("removed up to %v: %d items, want %d", c.at.Sub(now), n, c.want)
		}
	}
}

// A clear during a query must not race with it.
func TestClearDuringQuery(t *testing.T) {
	reg := stats.NewRegistry()
	e, err := New(reg, storage.NewMemHistory(), []Level{{time.Minute, time.Hour}, {time.Hour, 24 * time.Hour}}, 5,
		counter(map[string]uint64{"a": 1}))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	e.Start(now)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100 {
			_ = e.Clear(time.Now())
		}
	}()
	for range 100 {
		if _, err := e.Query(Query{Signal: model.Traces, From: now.Add(-time.Minute)}, now); err != nil {
			t.Error(err)
		}
	}
	<-done
}

// An hour that ended while the proxy was stopped gets its row at the next
// start, one time.
func TestStartWritesEndedHours(t *testing.T) {
	store := storage.NewMemHistory()
	levels := []Level{{time.Minute, 7 * 24 * time.Hour}, {time.Hour, 90 * 24 * time.Hour}}
	hour := time.Now().Truncate(time.Hour)
	for _, at := range []time.Duration{-5 * time.Hour, -3*time.Hour + 10*time.Minute, -3*time.Hour + 20*time.Minute, 0} {
		row := []byte(`{"signals":{"traces":{"items":2}}}`)
		if err := store.Append(time.Minute, []storage.HistoryRow{{Time: hour.Add(at), Data: row}}); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		e, _ := New(stats.NewRegistry(), store, levels, 5)
		e.Start(hour.Add(time.Minute))
		rows, _ := store.Read(time.Hour, time.Time{}, time.Time{})
		if len(rows) != 2 || !rows[0].Time.Equal(hour.Add(-5*time.Hour)) || !rows[1].Time.Equal(hour.Add(-3*time.Hour)) {
			t.Fatalf("hour rows %+v", rows)
		}
		var r Row
		if err := json.Unmarshal(rows[1].Data, &r); err != nil || r.Signals[model.Traces].Items != 4 {
			t.Errorf("row %s %v", rows[1].Data, err)
		}
		if start, w := e.pending(levels[1], model.Traces, hour.Add(time.Minute)); w.Items != 2 || start != hour.Unix() {
			t.Errorf("hour in progress: %d %+v", start, w)
		}
	}
}
