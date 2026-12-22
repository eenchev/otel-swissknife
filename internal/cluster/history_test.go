package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/history"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
	"github.com/eenchev/otel-swissknife/internal/registry"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

var testLevels = []history.Level{{Step: time.Minute, Keep: 48 * time.Hour}, {Step: time.Hour, Keep: 30 * 24 * time.Hour}}

// writeHistory writes one step of traffic of a process to its history in
// the shared storage: items items, one send of the latency.
func writeHistory(tb testing.TB, st objstore.Store, role, id string, items int, latency time.Duration, now time.Time) {
	tb.Helper()
	b, err := StatsBlobs(st, "default", role, id)
	if err != nil {
		tb.Fatal(err)
	}
	reg := stats.NewRegistry()
	e, err := history.New(reg, storage.SharedHistory(b), testLevels, 10)
	if err != nil {
		tb.Fatal(err)
	}
	e.Start(now)
	s := reg.Get(model.Traces)
	r := s.Begin("grpc", 100)
	r.AddItems(items)
	r.Done()
	s.Sent("sink", int64(items), 0, latency)
	e.Tick(now.Add(2 * time.Minute))
}

func mainEngine(tb testing.TB, h storage.History) *history.Engine {
	tb.Helper()
	e, err := history.New(stats.NewRegistry(), h, testLevels, 10)
	if err != nil {
		tb.Fatal(err)
	}
	e.Start(time.Now())
	return e
}

// Main sums the histories of the ingestors at aligned steps and computes
// the percentiles from the summed latency buckets. The analyzers count
// the same items again: their histories are not in the sums.
func TestClusterHistory(t *testing.T) {
	for name, open := range objstoretest.Backends(t) {
		t.Run(name, func(t *testing.T) {
			st := open()
			now := time.Now()
			writeHistory(t, st, registry.RoleIngestor, "ing-a", 7, 20*time.Millisecond, now)
			writeHistory(t, st, registry.RoleIngestor, "ing-b", 3, 900*time.Millisecond, now)
			writeHistory(t, st, registry.RoleAnalyzer, "an-1", 10, time.Millisecond, now)
			e := mainEngine(t, NewHistory(st, "default"))
			q := history.Query{Signal: model.Traces, From: now.Add(-10 * time.Minute)}
			at := now.Add(2 * time.Minute)
			res, err := e.Query(q, at)
			if err != nil {
				t.Fatal(err)
			}
			if res.Totals.Items != 10 || res.Totals.Requests != 2 {
				t.Fatalf("sums: %+v", res.Totals)
			}
			if !slices.Equal(res.Instances, []string{"ing-a", "ing-b"}) || res.Missing != nil {
				t.Fatalf("instances %v, missing %v", res.Instances, res.Missing)
			}
			// One point has both ingestors; the p95 of the merged buckets is
			// the slow send (an average of the two p95s would be ~460 ms).
			n := 0
			for _, p := range res.Points {
				if p.Items > 0 {
					n++
				}
			}
			if n != 1 || res.Totals.LatencyP95Ms == nil || *res.Totals.LatencyP95Ms < 800 {
				t.Fatalf("points with data %d, p95 %v", n, res.Totals.LatencyP95Ms)
			}
			if len(res.Totals.Destinations) != 1 || res.Totals.Destinations[0].Items != 10 {
				t.Errorf("destinations: %+v", res.Totals.Destinations)
			}

			// Drill-down to one ingestor.
			q.Instance = "ing-a"
			if res, err = e.Query(q, at); err != nil || res.Totals.Items != 7 || *res.Totals.LatencyP95Ms > 100 {
				t.Fatalf("ing-a: %+v %v", res.Totals, err)
			}
			q.Instance = "an-1"
			if _, err := e.Query(q, at); !errors.Is(err, history.ErrInstance) {
				t.Fatalf("an analyzer is no ingestor: %v", err)
			}

			us, err := e.Usage()
			if err != nil || us[0].Bytes == 0 || us[0].From.IsZero() {
				t.Fatalf("usage: %+v %v", us, err)
			}
			if err := e.Clear(); !errors.Is(err, ErrHistoryReadOnly) {
				t.Fatalf("clear: %v", err)
			}
		})
	}
}

// A segment that cannot be read leaves out its ingestor: the answer has
// the others and names the missing one.
func TestClusterHistoryPartial(t *testing.T) {
	st := objstoretest.Backends(t)["file"]()
	now := time.Now()
	writeHistory(t, st, registry.RoleIngestor, "ing-a", 7, time.Millisecond, now)
	writeHistory(t, st, registry.RoleIngestor, "ing-b", 3, time.Millisecond, now)
	objs, err := st.List(t.Context(), StatsPrefix("default", registry.RoleIngestor)+"ing-b/60/", "", 10)
	if err != nil || len(objs) == 0 {
		t.Fatal(objs, err)
	}
	if _, err := st.Put(t.Context(), objs[0].Key, []byte("not gzip")); err != nil {
		t.Fatal(err)
	}
	e := mainEngine(t, NewHistory(st, "default"))
	res, err := e.Query(history.Query{Signal: model.Traces, From: now.Add(-10 * time.Minute)}, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if res.Totals.Items != 7 || !slices.Equal(res.Missing, []string{"ing-b"}) {
		t.Fatalf("items %d, missing %v", res.Totals.Items, res.Missing)
	}
}

// A closed segment is read once; Main reads only the segments of the
// range.
func TestClusterHistoryCache(t *testing.T) {
	st := objstoretest.Backends(t)["file"]()
	old := time.Now().Add(-5 * time.Hour).Truncate(time.Minute)
	b, err := StatsBlobs(st, "default", registry.RoleIngestor, "ing-a")
	if err != nil {
		t.Fatal(err)
	}
	row, err := json.Marshal(history.Row{Signals: map[model.Signal]*history.SignalRow{
		model.Traces: {Window: stats.Window{Items: 4}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.SharedHistory(b).Append(time.Minute, []storage.HistoryRow{{Time: old, Data: row}}); err != nil {
		t.Fatal(err)
	}
	h := NewHistory(st, "default")
	from, to := old.Add(-time.Minute), old.Add(time.Minute)
	rows, err := h.Read(time.Minute, from, to)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	objs, _ := st.List(t.Context(), StatsPrefix("default", registry.RoleIngestor)+"ing-a/60/", "", 10)
	for _, o := range objs {
		if err := st.Delete(t.Context(), o.Key); err != nil {
			t.Fatal(err)
		}
	}
	if rows, err = h.Read(time.Minute, from, to); err != nil || len(rows) != 1 {
		t.Fatalf("closed segment not cached: %v %v", rows, err)
	}
	// A range without segments reads nothing and is no error.
	if rows, err = h.Read(time.Minute, old.Add(-48*time.Hour), old.Add(-47*time.Hour)); err != nil || len(rows) != 0 {
		t.Fatalf("empty range: %v %v", rows, err)
	}
}

// The ingestor ids are the folders, also ids that share a prefix.
func TestClusterHistoryInstances(t *testing.T) {
	st := objstoretest.Backends(t)["file"]()
	now := time.Now()
	for _, id := range []string{"a", "a-b", "a_b", "ab", "b"} {
		writeHistory(t, st, registry.RoleIngestor, id, 1, time.Millisecond, now)
	}
	ids, err := NewHistory(st, "default").Instances()
	if err != nil || !slices.Equal(ids, []string{"a", "a-b", "a_b", "ab", "b"}) {
		t.Fatalf("ids %v %v", ids, err)
	}
}

var _ history.Many = (*History)(nil)

// BenchmarkClusterHistory reads 24 hours of 1m steps of 10 ingestors;
// the closed segments come from the cache after the first read.
func BenchmarkClusterHistory(b *testing.B) {
	st := objstoretest.Backends(b)["file"]()
	end := time.Now().Add(-2 * time.Hour).Truncate(time.Hour)
	row, err := json.Marshal(history.Row{Signals: map[model.Signal]*history.SignalRow{
		model.Traces: {Window: stats.Window{Requests: 1, Items: 5, Latency: make([]uint64, 20)}},
	}})
	if err != nil {
		b.Fatal(err)
	}
	for i := range 10 {
		blobs, err := StatsBlobs(st, "default", registry.RoleIngestor, "ing-"+strconv.Itoa(i))
		if err != nil {
			b.Fatal(err)
		}
		var rows []storage.HistoryRow
		for t := end.Add(-24 * time.Hour); t.Before(end); t = t.Add(time.Minute) {
			rows = append(rows, storage.HistoryRow{Time: t, Data: row})
		}
		if err := storage.SharedHistory(blobs).Append(time.Minute, rows); err != nil {
			b.Fatal(err)
		}
	}
	e := mainEngine(b, NewHistory(st, "default"))
	q := history.Query{Signal: model.Traces, From: end.Add(-24 * time.Hour), To: end, Step: time.Minute}
	b.ResetTimer()
	for b.Loop() {
		res, err := e.Query(q, time.Now())
		if err != nil || res.Totals.Items != 10*24*60*5 {
			b.Fatal(res.Totals, err)
		}
	}
}

// Main adds the step in progress of each ingestor from its live record,
// with the top lists. When the ingestor stored the step in the meantime,
// it counts one time.
func TestClusterHistoryInProgress(t *testing.T) {
	st := objstoretest.Backends(t)["file"]()
	now := time.Now()
	names := map[string]uint64{}
	src := history.TopSource{Dim: "name", Read: func(sig model.Signal) map[string]uint64 {
		if sig != model.Traces {
			return nil
		}
		return names
	}}
	b, err := StatsBlobs(st, "default", registry.RoleIngestor, "ing-a")
	if err != nil {
		t.Fatal(err)
	}
	reg := stats.NewRegistry()
	ing, err := history.New(reg, storage.SharedHistory(b), testLevels, 10, src)
	if err != nil {
		t.Fatal(err)
	}
	ing.Start(now)
	r := reg.Get(model.Traces).Begin("grpc", 100)
	r.AddItems(7)
	r.Done()
	names = map[string]uint64{"GET /pay": 7}

	h := NewHistory(st, "default")
	lives := []Live{{Instance: "ing-a", History: ing.Progress(time.Now().Add(time.Second))}}
	h.Live = func(context.Context) ([]Live, error) { return lives, nil }
	e, err := history.New(stats.NewRegistry(), h, testLevels, 10, src)
	if err != nil {
		t.Fatal(err)
	}
	e.Start(now)
	names = nil // Main has no traffic of its own
	check := func(what string, q history.Query) {
		t.Helper()
		q.Signal, q.From = model.Traces, now.Add(-2*time.Hour)
		res, err := e.Query(q, time.Now().Add(time.Second))
		if err != nil {
			t.Fatal(err)
		}
		top := res.Top["name"]
		if res.Totals.Items != 7 || len(top) != 1 || top[0] != (stats.Count{Key: "GET /pay", Count: 7}) {
			t.Errorf("%s: items %d, top %v; want 7", what, res.Totals.Items, top)
		}
	}
	check("minutes", history.Query{Step: time.Minute})
	check("hours", history.Query{Step: time.Hour})
	check("one ingestor", history.Query{Step: time.Hour, Instance: "ing-a"})

	for _, p := range lives[0].History { // the steps ended
		if err := storage.SharedHistory(b).Append(time.Duration(p.StepSeconds)*time.Second, []storage.HistoryRow{p.StoreRow()}); err != nil {
			t.Fatal(err)
		}
	}
	check("stored and in the live record", history.Query{Step: time.Hour})
}

// The sums that Main keeps of the ended steps are the same as the ones of the
// rows, a later query does not read them for each ingestor again, and a new or
// a removed ingestor changes them.
func TestClusterHistoryKeepsSums(t *testing.T) {
	st := newMemStore()
	day := time.Now().Truncate(24 * time.Hour).Add(-48 * time.Hour)
	add := func(id string, items uint64) {
		b, err := StatsBlobs(st, "default", registry.RoleIngestor, id)
		if err != nil {
			t.Fatal(err)
		}
		rows := make([]storage.HistoryRow, 0, 24)
		for h := range 24 {
			row, err := json.Marshal(history.Row{Signals: map[model.Signal]*history.SignalRow{model.Metrics: {
				Window: stats.Window{Items: items, Dests: []stats.DestFailed{{Name: "sink", Items: items}}},
				Top: map[string][]stats.Count{
					"service": {{Key: "shop", Count: items}}, history.SeriesDim: {{Key: "m", Count: items}},
				},
			}}})
			if err != nil {
				t.Fatal(err)
			}
			rows = append(rows, storage.HistoryRow{Time: day.Add(time.Duration(h) * time.Hour), Data: row})
		}
		if err := storage.SharedHistory(b).Append(time.Hour, rows); err != nil {
			t.Fatal(err)
		}
	}
	add("ing-a", 3)
	add("ing-b", 4)
	h := NewHistory(st, "default")
	now := day.Add(30*time.Hour + 5*time.Minute)
	h.now = func() time.Time { return now }
	src := history.TopSource{Dim: history.SeriesDim, Gauge: true, Read: func(model.Signal) map[string]uint64 { return nil }}
	e, err := history.New(stats.NewRegistry(), h, testLevels, 10, src)
	if err != nil {
		t.Fatal(err)
	}
	e.Start(time.Now())
	check := func(what string, items, series uint64, reads int) {
		t.Helper()
		st.taken()
		res, err := e.Query(history.Query{Signal: model.Metrics, From: day, To: day.Add(24 * time.Hour), Step: time.Hour}, now)
		if err != nil {
			t.Fatal(err)
		}
		if res.Totals.Items != 24*items || res.Top["service"][0].Count != 24*items ||
			res.Top[history.SeriesDim][0].Count != series || res.Totals.Destinations[0].Items != 24*items {
			t.Errorf("%s: %+v %v", what, res.Totals, res.Top)
		}
		if calls, _ := st.taken(); calls["get stats"] != reads {
			t.Errorf("%s: %v, want %d reads of the history", what, calls, reads)
		}
	}
	// The range is in one or two segments of 60 hours.
	segs := len(storage.HistorySegmentStarts(time.Hour, day, day.Add(24*time.Hour)))
	check("first", 7, 4, 2*segs)
	check("again", 7, 4, 0)
	now = now.Add(2 * time.Minute)
	check("later", 7, 4, 0)
	add("ing-c", 5)
	now = now.Add(2 * time.Minute) // the list of the ingestors is older than a minute
	check("a new ingestor", 12, 5, segs)
	objs, err := objstore.ListAll(t.Context(), st, StatsPrefix("default", registry.RoleIngestor)+"ing-c/")
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range objs {
		if err := st.Delete(t.Context(), o.Key); err != nil {
			t.Fatal(err)
		}
	}
	now = now.Add(2 * time.Minute)
	check("a removed ingestor", 7, 4, 2*segs)
}

// In the first minute after a step, and one step after the end of a segment,
// Main reads the rows again: an ingestor can write them late.
func TestClusterHistoryLateRows(t *testing.T) {
	st := newMemStore()
	b, err := StatsBlobs(st, "default", registry.RoleIngestor, "ing-a")
	if err != nil {
		t.Fatal(err)
	}
	seg := time.Unix(storage.HistorySegmentStarts(time.Hour, time.Now(), time.Now().Add(time.Second))[0], 0)
	row := func(at time.Time) {
		if err := storage.SharedHistory(b).Append(time.Hour, []storage.HistoryRow{{Time: at, Data: []byte(`{"signals":{"logs":{}}}`)}}); err != nil {
			t.Fatal(err)
		}
	}
	h := NewHistory(st, "default")
	count := func(at time.Time) int {
		t.Helper()
		h.now = func() time.Time { return at }
		rows, err := h.Read(time.Hour, seg, seg.Add(61*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	row(seg)
	if n := count(seg.Add(time.Hour + 5*time.Minute)); n != 1 {
		t.Fatalf("%d rows, want 1", n)
	}
	if n := count(seg.Add(2*time.Hour + 5*time.Second)); n != 1 {
		t.Fatalf("%d rows, want 1", n)
	}
	row(seg.Add(time.Hour))
	if n := count(seg.Add(2*time.Hour + 15*time.Second)); n != 2 {
		t.Errorf("a row in the first minute: %d rows, want 2", n)
	}
	if n := count(seg.Add(60*time.Hour + 5*time.Minute)); n != 2 {
		t.Fatalf("%d rows, want 2", n)
	}
	row(seg.Add(59 * time.Hour)) // 5 minutes late
	if n := count(seg.Add(61*time.Hour + 5*time.Minute)); n != 3 {
		t.Errorf("a late last row: %d rows, want 3", n)
	}
}
