// Package findings is the bounded table of rows that the live analysers
// keep: checks, PII, duplicates, clock skew and the pipeline map. A table
// keeps at most a fixed number of rows. When it is full, a new key is not
// added and counts as overflow, so memory stays bounded.
package findings

import (
	"slices"
	"strings"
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
	return append(list, strings.Clone(svc))
}

// Merge adds up the rows of more than one process (Main merges the
// analyzers; docs/cluster.md). The rows with the same key become one row:
// add adds src to dst. The result is sorted by cmp and is never nil.
func Merge[R any](lists [][]R, key func(*R) string, add func(dst, src *R), cmp func(a, b R) int) []R {
	byKey := map[string]*R{}
	for _, l := range lists {
		for i := range l {
			r := &l[i]
			k := key(r)
			if d, ok := byKey[k]; ok {
				add(d, r)
				continue
			}
			cp := *r
			byKey[k] = &cp
		}
	}
	out := make([]R, 0, len(byKey))
	for _, r := range byKey {
		out = append(out, *r)
	}
	slices.SortFunc(out, cmp)
	return out
}

// MergeServices adds the services of src to dst, up to MaxServices.
func MergeServices(dst, src []string) []string {
	out := slices.Clone(dst)
	for _, s := range src {
		out = AddService(out, s)
	}
	return out
}

// State is the rows and the overflow of a table, for a durable snapshot
// of the analyzer (docs/analyzer.md#durable-findings).
type State[K comparable, R any] struct {
	Rows     map[K]R `json:"rows"`
	Overflow uint64  `json:"overflow"`
}

// State returns copies of the rows and the overflow.
func (t *Table[K, R]) State() State[K, R] {
	out := State[K, R]{Rows: make(map[K]R, len(t.rows)), Overflow: t.overflow}
	for k, r := range t.rows {
		out.Rows[k] = *r
	}
	return out
}

// Restore replaces the rows with the rows of st, at most the maximum of
// the table: the rows over it count as overflow.
func (t *Table[K, R]) Restore(st State[K, R]) {
	t.rows, t.overflow = make(map[K]*R, len(st.Rows)), st.Overflow
	for k, r := range st.Rows {
		if len(t.rows) >= t.max {
			t.overflow++
			continue
		}
		t.rows[k] = &r
	}
}

// Cap is the most rows that the table keeps.
func (t *Table[K, R]) Cap() int { return t.max }

// Usage is how full a table is: its rows, its maximum, and the weight of
// the keys that did not fit.
type Usage struct {
	Rows     int    `json:"rows"`
	Cap      int    `json:"cap"`
	Overflow uint64 `json:"overflow"`
}

// Usage returns how full the table is.
func (t *Table[K, R]) Usage() Usage {
	return Usage{Rows: len(t.rows), Cap: t.max, Overflow: t.overflow}
}

// AddNested adds the counts of src to dst.
func AddNested[A, B comparable](dst, src map[A]map[B]uint64) {
	for a, m := range src {
		if dst[a] == nil {
			dst[a] = map[B]uint64{}
		}
		for b, n := range m {
			dst[a][b] += n
		}
	}
}

// CloneNested is a copy of m.
func CloneNested[A, B comparable](m map[A]map[B]uint64) map[A]map[B]uint64 {
	out := make(map[A]map[B]uint64, len(m))
	for a, x := range m {
		out[a] = make(map[B]uint64, len(x))
		for b, n := range x {
			out[a][b] = n
		}
	}
	return out
}
