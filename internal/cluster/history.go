package cluster

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/registry"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// ErrHistoryReadOnly is returned for a change of the cluster history:
// each ingestor writes and prunes its own history.
var ErrHistoryReadOnly = errors.New("the cluster stats history is read-only on main: each ingestor keeps its own")

// historyIDsTTL is how long the list of the ingestors with a history is
// kept before it is read again.
const historyIDsTTL = time.Minute

// historyReads is the most segment reads of one Read at the same time.
const historyReads = 8

// historyCache is the most closed segments that the cache keeps.
const historyCache = 4096

// History is Main's stats history of the cluster: the histories of the
// ingestors in the shared storage (stats/v1/<tenant>/ingestor/<id>/).
// Read returns the rows of all ingestors; rows with the same time are
// summed by the reader (history.Engine). The analyzers count the same
// items again, so their histories are not in it.
//
// A read gets only the segments of the range, by key: it lists no keys
// (docs/cluster.md#cluster-stats-history). A closed segment does not
// change, so it is kept in a bounded cache.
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
	cache map[string][]storage.HistoryRow
	order []string // cache keys, oldest first
}

// NewHistory returns the cluster history of a tenant in st.
func NewHistory(st objstore.Store, tenant string) *History {
	return &History{
		st: st, tenant: tenant, now: time.Now,
		c: &historyState{cache: map[string][]storage.HistoryRow{}},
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
	if to.IsZero() {
		to = h.now()
	}
	var reads []segRead
	for _, id := range ids {
		for _, s := range storage.HistorySegmentStarts(step, from, to) {
			reads = append(reads, segRead{id, s})
		}
	}
	// Before the stored steps: a step that ends now is then in one of the two.
	prog := h.progress(step)
	rows := make([][]storage.HistoryRow, len(reads))
	errs := make([]error, len(reads))
	sem := make(chan struct{}, historyReads)
	var wg sync.WaitGroup
	for i, r := range reads {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			rows[i], errs[i] = h.segment(step, r)
		})
	}
	wg.Wait()
	var out []storage.HistoryRow
	var missing []string
	var first error
	stored := map[string]map[int64]bool{}
	for i, r := range reads {
		if errs[i] != nil {
			if !slices.Contains(missing, r.id) {
				missing = append(missing, r.id)
			}
			first = firstErr(first, errs[i])
			continue
		}
		for _, row := range rows[i] {
			if stored[r.id] == nil {
				stored[r.id] = map[int64]bool{}
			}
			stored[r.id][row.Time.Unix()] = true
		}
		out = append(out, storage.InRows(rows[i], from, to)...)
	}
	for id, rs := range prog {
		rs = slices.DeleteFunc(rs, func(r storage.HistoryRow) bool { return stored[id][r.Time.Unix()] })
		out = append(out, storage.InRows(rs, from, to)...)
	}
	slices.SortStableFunc(out, func(a, b storage.HistoryRow) int { return a.Time.Compare(b.Time) })
	if len(missing) > 0 {
		return out, &storage.PartialError{Missing: missing, Err: first}
	}
	return out, nil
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
func (h *History) progress(step time.Duration) map[string][]storage.HistoryRow {
	out := map[string][]storage.HistoryRow{}
	for _, l := range h.lives() {
		if h.only != "" && h.only != l.Instance {
			continue
		}
		for _, p := range l.History {
			if p.Is(step) {
				out[l.Instance] = append(out[l.Instance], p.StoreRow())
			}
		}
	}
	return out
}

func firstErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// segment reads one segment, from the cache when it is closed: its last
// step ended more than one step and one minute ago, so the ingestor
// writes it no more.
func (h *History) segment(step time.Duration, r segRead) ([]storage.HistoryRow, error) {
	key := r.id + "/" + step.String() + "/" + time.Unix(r.start, 0).UTC().Format(time.RFC3339)
	closed := h.now().Add(-step-time.Minute).Unix() >= storage.HistorySegmentEnd(step, r.start)
	if closed {
		h.c.mu.Lock()
		rows, ok := h.c.cache[key]
		h.c.mu.Unlock()
		if ok {
			return rows, nil
		}
	}
	b, err := h.blobs(r.id)
	if err != nil {
		return nil, err
	}
	rows, err := storage.ReadHistorySegment(b, step, r.start)
	if err != nil || !closed {
		return rows, err
	}
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	if _, ok := h.c.cache[key]; !ok {
		h.c.cache[key] = rows
		h.c.order = append(h.c.order, key)
		for len(h.c.order) > historyCache {
			delete(h.c.cache, h.c.order[0])
			h.c.order = h.c.order[1:]
		}
	}
	return rows, nil
}

// Append implements storage.History: Main writes no history rows (it
// has no traffic).
func (*History) Append(time.Duration, []storage.HistoryRow) error { return nil }

// Prune implements storage.History: each ingestor prunes its own.
func (*History) Prune(time.Duration, time.Time) error { return nil }

// Clear implements storage.History: it returns ErrHistoryReadOnly.
func (*History) Clear() error { return ErrHistoryReadOnly }

// Usage implements storage.History: the sums of the ingestors, with the
// oldest segment of each step. It lists the keys of the ingestors.
func (h *History) Usage() ([]storage.HistoryUsage, error) {
	ids, err := h.Instances()
	if err != nil && len(ids) == 0 {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	sum := map[time.Duration]storage.HistoryUsage{}
	var errs []error
	for _, id := range ids {
		b, err := h.blobs(id)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		list, err := b.List(ctx, "")
		if err != nil {
			errs = append(errs, err)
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
	out := make([]storage.HistoryUsage, 0, len(sum))
	for _, u := range sum {
		out = append(out, u)
	}
	slices.SortFunc(out, func(a, b storage.HistoryUsage) int { return int(a.Step - b.Step) })
	return out, errors.Join(errs...)
}
