package cluster

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/cached"
	"github.com/eenchev/otel-swissknife/internal/history"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/par"
	"github.com/eenchev/otel-swissknife/internal/registry"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// historyIDsTTL is how long the list of the ingestors with a history is
// kept before it is read again.
const historyIDsTTL = time.Minute

// usageTTL is how long Main uses the sizes of all histories: to find them, it
// lists the keys of each ingestor.
const usageTTL = 5 * time.Minute

// clearsTTL is how old the last removal of the history can be: until a new
// one, Main shows which ingestors did it.
const clearsTTL = 5 * time.Second

// historyReads is the most ingestors that one Read or Usage reads at the same
// time.
const historyReads = 32

// historyCache is the most segments that the cache keeps, each one
// summed over the ingestors.
const historyCache = 1024

// History is Main's stats history of the cluster: the histories of the
// ingestors in the shared storage (stats/v1/<tenant>/ingestor/<id>/).
// Read returns the rows of all ingestors; rows with the same time are
// summed by the reader (history.Engine). The analyzers count the same
// items again, so their histories are not in it.
//
// A read gets only the segments of the range, by key: it lists no keys
// (docs/cluster.md#cluster-stats-history). The steps that ended do not change,
// so a bounded cache keeps their sums over the ingestors: a query does not get
// slower with each ingestor.
type History struct {
	st     objstore.Store
	tenant string
	now    func() time.Time
	// only is the ingestor of a drill-down view; empty for all.
	only string
	// Live reads the live records: the steps in progress of the ingestors
	// are there. nil: only the stored steps.
	Live func(context.Context) ([]Live, error)
	c    *historyState
}

type historyState struct {
	mu    sync.Mutex
	ids   []string
	idsAt time.Time
	cache map[string]mergedSegment
	order []string // cache keys, oldest first
	usage cached.Value[[]storage.HistoryUsage]
	// clears is the last removal of the history; cleared is its last good
	// read.
	clears  cached.Value[historyClears]
	cleared historyClears
}

// mergedSegment is one segment, summed over ingestors.
type mergedSegment struct {
	rows []storage.HistoryRow
	// ids are the ingestors in the sum; false: without rows.
	ids map[string]bool
}

// NewHistory returns the cluster history of a tenant in st.
func NewHistory(st objstore.Store, tenant string) *History {
	return &History{
		st: st, tenant: tenant, now: time.Now,
		c: &historyState{
			cache: map[string]mergedSegment{}, usage: cached.Value[[]storage.HistoryUsage]{TTL: usageTTL},
			clears: cached.Value[historyClears]{TTL: clearsTTL},
		},
	}
}

// For returns the history of one ingestor; all ingestors for "".
func (h *History) For(instance string) storage.History {
	v := *h
	v.only = instance
	return &v
}

func (h *History) prefix() string { return StatsPrefix(h.tenant, registry.RoleIngestor) }

// Instances returns the ingestors whose histories Read sums: the ones
// with stored steps, and the running ones with a step in progress.
func (h *History) Instances() ([]string, error) {
	if h.only != "" {
		return []string{h.only}, nil
	}
	ids, err := h.storedIDs()
	out := slices.Clone(ids)
	for _, l := range h.lives() {
		if len(l.History) > 0 {
			out = append(out, l.Instance)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), err
}

// storedIDs are the ingestors with a history in the store.
func (h *History) storedIDs() ([]string, error) {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	if h.c.ids != nil && h.now().Sub(h.c.idsAt) < historyIDsTTL {
		return h.c.ids, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ids, err := h.listIDs(ctx)
	if err != nil {
		return h.c.ids, err
	}
	h.c.ids, h.c.idsAt = ids, h.now()
	return ids, nil
}

// listIDs reads the "folders" of the ingestors: no segment keys.
func (h *History) listIDs(ctx context.Context) ([]string, error) {
	ids, err := h.st.Dirs(ctx, h.prefix())
	if ids == nil {
		ids = []string{}
	}
	return ids, err
}

func (h *History) blobs(id string) (storage.Blobs, error) {
	return StatsBlobs(h.st, h.tenant, registry.RoleIngestor, id)
}

// segRead is one segment of one ingestor.
type segRead struct {
	id    string
	start int64
}

// Read implements storage.History. When the segments of some ingestors
// cannot be read, it returns the rows of the others and a
// *storage.PartialError.
func (h *History) Read(step time.Duration, from, to time.Time) ([]storage.HistoryRow, error) {
	ids, err := h.Instances()
	if err != nil && len(ids) == 0 {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cl, err := h.clears(ctx)
	if err != nil {
		return nil, err
	}
	if to.IsZero() {
		to = h.now()
	}
	starts := storage.HistorySegmentStarts(step, from, to)
	last, settled := h.settled(step)
	open := 0
	for open < len(starts) && starts[open] < settled {
		open++
	}
	// Before the stored steps: a step that ends now is then in one of the two.
	prog := h.progress(step, cl)
	var out []storage.HistoryRow
	missing := map[string]error{}
	for _, s := range starts[:open] {
		// One step after its end, the segment is read a last time: a write can
		// be late.
		upTo := min(last, storage.HistorySegmentEnd(step, s)+int64(step/time.Second))
		out = append(out, storage.InRows(h.merged(cl, step, s, upTo, ids, missing), from, to)...)
	}
	rows, stored := h.open(cl, step, starts[open:], ids, missing)
	out = append(out, storage.InRows(rows, from, to)...)
	for id, rs := range prog {
		rs = slices.DeleteFunc(rs, func(r storage.HistoryRow) bool {
			return stored[id][r.Time.Unix()] || r.Time.Unix() < settled
		})
		out = append(out, storage.InRows(rs, from, to)...)
	}
	slices.SortStableFunc(out, func(a, b storage.HistoryRow) int { return a.Time.Compare(b.Time) })
	if len(missing) > 0 {
		names := slices.Sorted(maps.Keys(missing))
		return out, &storage.PartialError{Missing: names, Err: missing[names[0]]}
	}
	return out, nil
}

// open reads the segments of all ids that can still change. stored has the
// times of the rows of each id; missing gets the ids that failed.
func (h *History) open(
	cl historyClears, step time.Duration, starts []int64, ids []string, missing map[string]error,
) (out []storage.HistoryRow, stored map[string]map[int64]bool) {
	reads := make([]segRead, 0, len(starts)*len(ids))
	for _, s := range starts {
		for _, id := range ids {
			reads = append(reads, segRead{id, s})
		}
	}
	rows, errs := h.segments(cl, step, reads)
	stored = map[string]map[int64]bool{}
	for i, r := range reads {
		if errs[i] != nil {
			missing[r.id] = errs[i]
			continue
		}
		if stored[r.id] == nil {
			stored[r.id] = map[int64]bool{}
		}
		for _, row := range rows[i] {
			stored[r.id][row.Time.Unix()] = true
		}
		out = append(out, rows[i]...)
	}
	return out, stored
}

// segments reads segments at the same time.
func (h *History) segments(cl historyClears, step time.Duration, reads []segRead) ([][]storage.HistoryRow, []error) {
	rows, errs := make([][]storage.HistoryRow, len(reads)), make([]error, len(reads))
	par.Each(len(reads), historyReads, func(i int) {
		rows[i], errs[i] = h.segment(step, reads[i])
		rows[i] = cl.hide(reads[i].id, rows[i], time.Time{})
	})
	return rows, errs
}

// merged is the sum over ids of the segments that start at start, as they are
// after the step that ended at upTo. Only the first query reads the segment of each
// ingestor; a new ingestor adds its rows later. The ingestors whose segment
// cannot be read go to missing.
func (h *History) merged(
	cl historyClears, step time.Duration, start, upTo int64, ids []string, missing map[string]error,
) []storage.HistoryRow {
	key := fmt.Sprintf("%s/%s/%d-%d/%d", h.only, step, start, upTo, cl.at.UnixNano())
	h.c.mu.Lock()
	m := h.c.cache[key]
	h.c.mu.Unlock()
	for id, had := range m.ids {
		if had && !slices.Contains(ids, id) { // its history is gone: sum the others again
			m = mergedSegment{}
			break
		}
	}
	var reads []segRead
	for _, id := range ids {
		if _, ok := m.ids[id]; !ok {
			reads = append(reads, segRead{id, start})
		}
	}
	if len(reads) == 0 {
		return m.rows
	}
	rows, errs := h.segments(cl, step, reads)
	next := mergedSegment{ids: maps.Clone(m.ids)}
	if next.ids == nil {
		next.ids = map[string]bool{}
	}
	sum := slices.Clone(m.rows)
	for i, r := range reads {
		if errs[i] != nil {
			missing[r.id] = errs[i]
			continue
		}
		next.ids[r.id] = len(rows[i]) > 0
		sum = append(sum, rows[i]...)
	}
	next.rows = history.MergeRows(sum)
	slices.SortFunc(next.rows, func(a, b storage.HistoryRow) int { return a.Time.Compare(b.Time) })
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	if _, ok := h.c.cache[key]; !ok {
		h.c.order = append(h.c.order, key)
	}
	h.c.cache[key] = next
	for len(h.c.order) > historyCache {
		delete(h.c.cache, h.c.order[0])
		h.c.order = h.c.order[1:]
	}
	return next.rows
}

// lives are the live records; none without Live or after an error.
func (h *History) lives() []Live {
	if h.Live == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	lives, err := h.Live(ctx)
	if err != nil {
		return nil
	}
	return lives
}

// progress is the step in progress of each running ingestor of the view.
// Without the live records, the history has the stored steps only.
func (h *History) progress(step time.Duration, cl historyClears) map[string][]storage.HistoryRow {
	out := map[string][]storage.HistoryRow{}
	for _, l := range h.lives() {
		if h.only != "" && h.only != l.Instance {
			continue
		}
		for _, p := range l.History {
			if p.Is(step) {
				out[l.Instance] = append(out[l.Instance],
					cl.hide(l.Instance, []storage.HistoryRow{p.StoreRow()}, l.Updated)...)
			}
		}
	}
	return out
}

// settled returns the end of the last step, and the time up to which all steps
// are stored: the segments that start before it do not change until the next
// step ends. An ingestor writes a step when it ends; in the first minute after
// that, the segment of the step can change.
func (h *History) settled(step time.Duration) (last, settled int64) {
	sec := int64(step / time.Second)
	now := h.now().Unix()
	last = now - now%sec
	if now-last >= 60 {
		return last, last
	}
	return last, storage.HistorySegmentStarts(step, time.Unix(last-sec, 0), time.Unix(last, 0))[0]
}

// segment reads one segment of an ingestor.
func (h *History) segment(step time.Duration, r segRead) ([]storage.HistoryRow, error) {
	b, err := h.blobs(r.id)
	if err != nil {
		return nil, err
	}
	return storage.ReadHistorySegment(b, step, r.start)
}

// Append implements storage.History: Main writes no history rows (it
// has no traffic).
func (*History) Append(time.Duration, []storage.HistoryRow) error { return nil }

// Prune implements storage.History: each ingestor prunes its own.
func (*History) Prune(time.Duration, time.Time) error { return nil }

// Clear implements storage.History; use ClearAll to name the user.
func (h *History) Clear() error { return h.ClearAll(context.Background(), "anonymous", h.now()) }

// Usage implements storage.History: the sums of the ingestors, with the
// oldest segment of each step. The sums of all ingestors can be usageTTL old.
func (h *History) Usage() ([]storage.HistoryUsage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if h.only != "" {
		return h.readUsage(ctx)
	}
	us, _, err := h.c.usage.Get(ctx, h.now(), h.readUsage)
	return us, err
}

func (h *History) readUsage(ctx context.Context) ([]storage.HistoryUsage, error) {
	ids, err := h.Instances() //nolint:contextcheck // it has its own time limit
	if err != nil && len(ids) == 0 {
		return nil, err
	}
	// The steps of an ingestor that ended before the removal do not show.
	cl, err := h.clears(ctx)
	if err != nil {
		return nil, err
	}
	ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !cl.done(id) })
	lists, errs := make([][]storage.Blob, len(ids)), make([]error, len(ids))
	par.Each(len(ids), historyReads, func(i int) {
		b, err := h.blobs(ids[i])
		if err == nil {
			lists[i], err = b.List(ctx, "")
		}
		errs[i] = err
	})
	sum := map[time.Duration]storage.HistoryUsage{}
	for i, list := range lists {
		if errs[i] != nil {
			continue
		}
		for _, u := range storage.HistoryUsageOf(list) {
			t, ok := sum[u.Step]
			if !ok || u.From.Before(t.From) {
				t.From = u.From
			}
			t.Step, t.Rows, t.Bytes = u.Step, -1, t.Bytes+u.Bytes
			sum[u.Step] = t
		}
	}
	return slices.SortedFunc(maps.Values(sum), func(a, b storage.HistoryUsage) int {
		return int(a.Step - b.Step)
	}), errors.Join(errs...)
}
