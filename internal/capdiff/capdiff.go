// Package capdiff compares two sets of captured items of one signal. It
// finds the attribute keys that only one side has, the names (span
// names, metric names, log severities, profile sample types) and scopes
// that only one side has, and the changes in cardinality: the distinct
// values of each attribute key and the series of each metric.
package capdiff

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// Limits keep memory bounded; a capped count reads as "at least".
const (
	maxValues = 10000 // distinct values counted per attribute key
	maxSeries = 10000 // distinct series counted per metric
	// MaxRows is the maximum number of rows in each list of a result.
	MaxRows = 500
)

// Levels of an attribute.
const (
	LevelResource = "resource"
	LevelScope    = "scope"
	LevelItem     = "item"
)

// Changes of a row.
const (
	// Missing: A has it, B does not.
	Missing = "missing"
	// New: B has it, A does not.
	New = "new"
	// Changed: both have it, with a different cardinality.
	Changed = "changed"
)

// Item is one captured item, as the capture shows it.
type Item struct {
	// Name is the span name, metric name, log body or profile sample type.
	Name string
	// Type is the span kind, metric type, log severity or sample type.
	Type     string
	Resource map[string]any
	// Scope has the name, the version and the attributes of the scope.
	Scope map[string]any
	// Attrs are the item's own attributes.
	Attrs map[string]any
}

// Side sums up one side.
type Side struct {
	Items  int `json:"items"`
	Names  int `json:"names"`
	Scopes int `json:"scopes"`
	Keys   int `json:"keys"`
}

// Attribute is one attribute key that differs between the sides.
type Attribute struct {
	Level  string `json:"level"`
	Key    string `json:"key"`
	Change string `json:"change"`
	// ItemsA and ItemsB are the items that have the key.
	ItemsA int `json:"items_a"`
	ItemsB int `json:"items_b"`
	// DistinctA and DistinctB are the distinct values of the key.
	DistinctA int `json:"distinct_a"`
	DistinctB int `json:"distinct_b"`
	// Delta is DistinctB - DistinctA.
	Delta int `json:"delta"`
	// Capped: a side has more distinct values than counted.
	Capped bool `json:"capped,omitempty"`
}

// Name is one name (or scope) that differs between the sides.
type Name struct {
	Name   string `json:"name"`
	Change string `json:"change"`
	CountA int    `json:"count_a"`
	CountB int    `json:"count_b"`
	// SeriesA and SeriesB are the series of a metric; Delta is
	// SeriesB - SeriesA.
	SeriesA int  `json:"series_a,omitempty"`
	SeriesB int  `json:"series_b,omitempty"`
	Delta   int  `json:"delta,omitempty"`
	Capped  bool `json:"capped,omitempty"`
	// MissingKeys and NewKeys are the item attribute keys of this name
	// that only A or only B has.
	MissingKeys []string `json:"missing_keys,omitempty"`
	NewKeys     []string `json:"new_keys,omitempty"`
}

// Result is the difference between side A and side B.
type Result struct {
	Signal model.Signal `json:"signal"`
	// NameKind says what the names are: span name, metric, severity or
	// sample type.
	NameKind   string      `json:"name_kind"`
	A          Side        `json:"a"`
	B          Side        `json:"b"`
	Attributes []Attribute `json:"attributes"`
	Names      []Name      `json:"names"`
	Scopes     []Name      `json:"scopes"`
	// Truncated: a list had more than MaxRows rows.
	Truncated bool `json:"truncated,omitempty"`
}

// NameKind says what the names of a signal are.
func NameKind(sig model.Signal) string {
	switch sig {
	case model.Metrics:
		return "metric"
	case model.Logs:
		return "severity"
	case model.Profiles:
		return "sample type"
	case model.Traces:
	}
	return "span name"
}

type keyID struct{ level, key string }

type keyStat struct {
	items  int
	values map[string]struct{}
	capped bool
}

type nameStat struct {
	count  int
	series map[string]struct{}
	capped bool
	keys   map[string]struct{}
}

// summary is what one side has.
type summary struct {
	items  int
	keys   map[keyID]*keyStat
	names  map[string]*nameStat
	scopes map[string]int
}

func summarize(sig model.Signal, items []Item) *summary {
	s := &summary{items: len(items), keys: map[keyID]*keyStat{}, names: map[string]*nameStat{}, scopes: map[string]int{}}
	for i := range items {
		it := &items[i]
		s.count(LevelResource, it.Resource)
		scopeAttrs, _ := it.Scope["attributes"].(map[string]any)
		s.count(LevelScope, scopeAttrs)
		s.count(LevelItem, it.Attrs)
		s.scopes[scopeName(it.Scope)]++
		s.name(sig, it)
	}
	return s
}

func scopeName(sc map[string]any) string {
	name, _ := sc["name"].(string)
	if v, _ := sc["version"].(string); v != "" {
		name += "@" + v
	}
	return name
}

func (s *summary) count(level string, attrs map[string]any) {
	for k, v := range attrs {
		id := keyID{level, k}
		st := s.keys[id]
		if st == nil {
			st = &keyStat{values: map[string]struct{}{}}
			s.keys[id] = st
		}
		st.items++
		val := valueString(v)
		if _, ok := st.values[val]; !ok {
			if len(st.values) < maxValues {
				st.values[val] = struct{}{}
			} else {
				st.capped = true
			}
		}
	}
}

func (s *summary) name(sig model.Signal, it *Item) {
	name := it.Name
	if sig == model.Logs {
		name = it.Type
	}
	n := s.names[name]
	if n == nil {
		n = &nameStat{series: map[string]struct{}{}, keys: map[string]struct{}{}}
		s.names[name] = n
	}
	n.count++
	for k := range it.Attrs {
		n.keys[k] = struct{}{}
	}
	if sig != model.Metrics {
		return
	}
	id := seriesKey(it.Resource) + "\x01" + seriesKey(it.Attrs)
	if _, ok := n.series[id]; !ok {
		if len(n.series) < maxSeries {
			n.series[id] = struct{}{}
		} else {
			n.capped = true
		}
	}
}

// seriesKey is the attributes in key order.
func seriesKey(attrs map[string]any) string {
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte(0)
		b.WriteString(valueString(attrs[k]))
		b.WriteByte(0)
	}
	return b.String()
}

func valueString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case map[string]any, []any:
		b, err := json.Marshal(x)
		if err == nil {
			return string(b)
		}
	}
	return fmt.Sprint(v)
}

func (s *summary) side() Side {
	return Side{Items: s.items, Names: len(s.names), Scopes: len(s.scopes), Keys: len(s.keys)}
}

// Compare returns the difference between the items of A and of B.
func Compare(sig model.Signal, a, b []Item) Result {
	sa, sb := summarize(sig, a), summarize(sig, b)
	res := Result{
		Signal: sig, NameKind: NameKind(sig), A: sa.side(), B: sb.side(),
		Attributes: compareKeys(sa, sb), Names: compareNames(sa, sb), Scopes: compareScopes(sa, sb),
	}
	res.Attributes, res.Truncated = truncate(res.Attributes, res.Truncated)
	res.Names, res.Truncated = truncate(res.Names, res.Truncated)
	res.Scopes, res.Truncated = truncate(res.Scopes, res.Truncated)
	return res
}

func truncate[T any](rows []T, was bool) ([]T, bool) {
	if len(rows) > MaxRows {
		return rows[:MaxRows], true
	}
	return rows, was
}

func change(inA, inB bool) string {
	switch {
	case !inB:
		return Missing
	case !inA:
		return New
	}
	return Changed
}

// rank puts missing first, then new, then changed; then the biggest
// change first.
func rank(c string) int {
	return map[string]int{Missing: 0, New: 1, Changed: 2}[c]
}

func abs(n int) int { return max(n, -n) }

func compareKeys(sa, sb *summary) []Attribute {
	out := []Attribute{}
	for _, id := range union(sa.keys, sb.keys) {
		ka, kb := sa.keys[id], sb.keys[id]
		var row Attribute
		row.Level, row.Key = id.level, id.key
		if ka != nil {
			row.ItemsA, row.DistinctA, row.Capped = ka.items, len(ka.values), ka.capped
		}
		if kb != nil {
			row.ItemsB, row.DistinctB = kb.items, len(kb.values)
			row.Capped = row.Capped || kb.capped
		}
		row.Change = change(ka != nil, kb != nil)
		row.Delta = row.DistinctB - row.DistinctA
		if row.Change == Changed && row.Delta == 0 {
			continue
		}
		out = append(out, row)
	}
	slices.SortFunc(out, func(x, y Attribute) int {
		return cmp.Or(cmp.Compare(rank(x.Change), rank(y.Change)), cmp.Compare(abs(y.Delta), abs(x.Delta)),
			cmp.Compare(x.Level, y.Level), cmp.Compare(x.Key, y.Key))
	})
	return out
}

func compareNames(sa, sb *summary) []Name {
	out := []Name{}
	for _, name := range union(sa.names, sb.names) {
		na, nb := sa.names[name], sb.names[name]
		row := Name{Name: name, Change: change(na != nil, nb != nil)}
		if na != nil {
			row.CountA, row.SeriesA, row.Capped = na.count, len(na.series), na.capped
		}
		if nb != nil {
			row.CountB, row.SeriesB = nb.count, len(nb.series)
			row.Capped = row.Capped || nb.capped
		}
		row.Delta = row.SeriesB - row.SeriesA
		if na != nil && nb != nil {
			row.MissingKeys, row.NewKeys = onlyIn(na.keys, nb.keys), onlyIn(nb.keys, na.keys)
			if row.Delta == 0 && len(row.MissingKeys) == 0 && len(row.NewKeys) == 0 {
				continue
			}
		}
		out = append(out, row)
	}
	slices.SortFunc(out, func(x, y Name) int {
		return cmp.Or(cmp.Compare(rank(x.Change), rank(y.Change)), cmp.Compare(abs(y.Delta), abs(x.Delta)),
			cmp.Compare(x.Name, y.Name))
	})
	return out
}

func compareScopes(sa, sb *summary) []Name {
	out := []Name{}
	for _, name := range union(sa.scopes, sb.scopes) {
		ca, inA := sa.scopes[name]
		cb, inB := sb.scopes[name]
		if inA && inB {
			continue
		}
		out = append(out, Name{Name: name, Change: change(inA, inB), CountA: ca, CountB: cb})
	}
	slices.SortFunc(out, func(x, y Name) int {
		return cmp.Or(cmp.Compare(rank(x.Change), rank(y.Change)), cmp.Compare(x.Name, y.Name))
	})
	return out
}

// union returns the keys of a and b.
func union[K comparable, V any](a, b map[K]V) []K {
	out := make([]K, 0, len(a)+len(b))
	for k := range a {
		out = append(out, k)
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			out = append(out, k)
		}
	}
	return out
}

// onlyIn returns the keys of a that b does not have, sorted.
func onlyIn(a, b map[string]struct{}) []string {
	var out []string
	for k := range a {
		if _, ok := b[k]; !ok {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}
