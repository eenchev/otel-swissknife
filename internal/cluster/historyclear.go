package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/par"
	"github.com/eenchev/otel-swissknife/internal/registry"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// The removal of the stats history on Main
// (docs/cluster.md#remove-the-stats-history). Main writes a record with the
// time. Each ingestor and analyzer then removes its own history, and marks
// that it did so. Until an ingestor did it, Main hides its steps from
// before that time: also for ever, when the ingestor does not run any more.

// clearedMax is the largest record or mark.
const clearedMax = 64 << 10

// clearMark tells that an instance removed its history.
type clearMark struct {
	// Time is the time of the record that the instance obeyed.
	Time time.Time `json:"time"`
	// Done is when it removed its history, by its own clock.
	Done time.Time `json:"done"`
}

func (s *ResetStore) historyKey() string { return "resets/v1/" + s.tenant + "/history.json" }

func clearMarkKey(tenant, role, instance string) string {
	return StatsPrefix(tenant, role) + instance + "/cleared.json"
}

// ClearHistory tells all instances to remove their stats history (Main only).
func (s *ResetStore) ClearHistory(ctx context.Context, actor string, now time.Time) error {
	return putJSON(ctx, s.st, s.historyKey(), Epoch{Time: now.UTC(), Actor: actor})
}

// HistoryCleared is the last removal of the stats history; zero for none.
func (s *ResetStore) HistoryCleared(ctx context.Context) (Epoch, error) {
	return readJSON[Epoch](ctx, s.st, s.historyKey())
}

func putJSON(ctx context.Context, st objstore.Store, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = st.Put(ctx, key, b)
	return err
}

// readJSON reads a small record; the zero value when there is none.
func readJSON[T any](ctx context.Context, st objstore.Store, key string) (out T, err error) {
	b, _, err := st.Get(ctx, key, clearedMax)
	if errors.Is(err, objstore.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return out, fmt.Errorf("%s: %w", key, err)
	}
	return out, nil
}

// HistoryCleaner removes the stats history of one instance when Main tells
// it.
type HistoryCleaner struct {
	Resets         *ResetStore
	Role, Instance string
	// Clear removes the history of the instance up to the time.
	Clear func(time.Time) error
	// obeyed is the time of the last record that the instance obeyed.
	obeyed time.Time
}

// Step reads the record of Main and removes the history once for each
// record, also when the instance did not run at that time.
func (c *HistoryCleaner) Step(ctx context.Context) error {
	e, err := c.Resets.HistoryCleared(ctx)
	if err != nil || !e.Time.After(c.obeyed) {
		return err
	}
	key := clearMarkKey(c.Resets.tenant, c.Role, c.Instance)
	m, err := readJSON[clearMark](ctx, c.Resets.st, key)
	if err != nil {
		return err
	}
	if m.Time.Before(e.Time) {
		if err := c.Clear(e.Time); err != nil {
			return err
		}
		if err := putJSON(ctx, c.Resets.st, key, clearMark{Time: e.Time, Done: time.Now().UTC()}); err != nil {
			return err
		}
		slog.InfoContext(ctx, "stats history removed", "actor", e.Actor, "time", e.Time)
	}
	c.obeyed = e.Time
	return nil
}

// historyClears is the last record of Main with the marks of the ingestors.
type historyClears struct {
	at    time.Time
	marks map[string]clearMark
}

// done tells whether the ingestor id removed its history.
func (c historyClears) done(id string) bool { return !c.marks[id].Time.Before(c.at) }

// hide drops the steps of the ingestor id from before the removal, when the
// ingestor did not remove them yet. updated is the time of its live record;
// zero for stored steps.
func (c historyClears) hide(id string, rows []storage.HistoryRow, updated time.Time) []storage.HistoryRow {
	if c.done(id) && (updated.IsZero() || updated.After(c.marks[id].Done)) {
		return rows
	}
	return storage.InRows(rows, c.at, time.Time{})
}

// ClearAll removes the history of all ingestors and analyzers.
func (h *History) ClearAll(ctx context.Context, actor string, now time.Time) error {
	r, err := NewResetStore(h.st, h.tenant)
	if err != nil {
		return err
	}
	if err := r.ClearHistory(ctx, actor, now); err != nil {
		return err
	}
	slog.InfoContext(ctx, "stats history removed on Main", "actor", actor)
	h.c.clears.Forget()
	h.c.usage.Forget()
	return nil
}

// clears reads the last removal, at most once each clearsTTL. An error with
// no value yet is an error: the removed steps must not show again.
func (h *History) clears(ctx context.Context) (historyClears, error) {
	c, ok, err := h.c.clears.Get(ctx, h.now(), h.readClears)
	if !ok {
		return c, fmt.Errorf("stats history: %w", err)
	}
	return c, nil
}

func (h *History) readClears(ctx context.Context) (historyClears, error) {
	r, err := NewResetStore(h.st, h.tenant)
	if err != nil {
		return historyClears{}, err
	}
	e, err := r.HistoryCleared(ctx)
	if err != nil || e.Time.IsZero() {
		return historyClears{}, err
	}
	all := *h
	all.only = ""
	ids, err := all.Instances() //nolint:contextcheck // it has its own time limit
	if err != nil && len(ids) == 0 {
		return historyClears{}, err
	}
	h.c.mu.Lock()
	last := h.c.cleared
	h.c.mu.Unlock()
	marks, errs := make([]clearMark, len(ids)), make([]error, len(ids))
	par.Each(len(ids), historyReads, func(i int) {
		if m := last.marks[ids[i]]; !m.Time.Before(e.Time) { // it does not change
			marks[i] = m
			return
		}
		marks[i], errs[i] = readJSON[clearMark](ctx, h.st, clearMarkKey(h.tenant, registry.RoleIngestor, ids[i]))
	})
	out := historyClears{at: e.Time, marks: map[string]clearMark{}}
	for i, id := range ids {
		out.marks[id] = marks[i]
	}
	if err := errors.Join(errs...); err != nil {
		return historyClears{}, err
	}
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	h.c.cleared = out
	return out, nil
}
