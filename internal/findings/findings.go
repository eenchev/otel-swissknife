// Package findings is the bounded table of rows that the live analysers
// keep: checks, PII, duplicates, clock skew and the pipeline map. A table
// keeps at most a fixed number of rows. When it is full, a new key is not
// added and counts as overflow, so memory stays bounded.
package findings

import (
	"slices"
)

// MaxServices is the number of services that a row lists.
const MaxServices = 5

// Table keeps at most max rows by key. It is not safe for concurrent use:
// its owner holds its own lock.
type Table[K comparable, R any] struct {
	max      int
	rows     map[K]*R
	overflow uint64
}

// New makes a table of at most maxRows rows.
func New[K comparable, R any](maxRows int) Table[K, R] {
	return Table[K, R]{max: maxRows, rows: map[K]*R{}}
}

// Row returns the row of k. A new key gets the row that mk makes. When
// the table is full, Row adds weight to the overflow and returns nil.
func (t *Table[K, R]) Row(k K, weight uint64, mk func() *R) *R {
	if r, ok := t.rows[k]; ok {
		return r
	}
	if len(t.rows) >= t.max {
		t.overflow += weight
		return nil
	}
	r := mk()
	t.rows[k] = r
	return r
}

// Overflow is the weight of the keys that did not fit.
func (t *Table[K, R]) Overflow() uint64 { return t.overflow }

// Len is the number of rows.
func (t *Table[K, R]) Len() int { return len(t.rows) }

// Rows returns copies of the rows that keep accepts (nil keeps all),
// changed by view (nil: as they are), sorted by cmp. The result is never
// nil.
func (t *Table[K, R]) Rows(keep func(*R) bool, view func(R) R, cmp func(a, b R) int) []R {
	out := make([]R, 0, len(t.rows))
	for _, r := range t.rows {
		if keep != nil && !keep(r) {
			continue
		}
		cp := *r
		if view != nil {
			cp = view(cp)
		}
		out = append(out, cp)
	}
	slices.SortFunc(out, cmp)
	return out
}

// Each calls fn for every row, in no order.
func (t *Table[K, R]) Each(fn func(*R)) {
	for _, r := range t.rows {
		fn(r)
	}
}

// Remove removes the rows that drop accepts.
func (t *Table[K, R]) Remove(drop func(*R) bool) {
	for k, r := range t.rows {
		if drop(r) {
			delete(t.rows, k)
		}
	}
}

// Reset removes the rows and sets the overflow to 0.
func (t *Table[K, R]) Reset() {
	t.rows, t.overflow = map[K]*R{}, 0
}

// AddService adds svc to the list of a row, up to MaxServices services.
func AddService(list []string, svc string) []string {
	if svc == "" || len(list) >= MaxServices || slices.Contains(list, svc) {
		return list
	}
	return append(list, svc)
}
