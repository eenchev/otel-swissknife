package cardinality

import (
	"cmp"
	"slices"
	"time"
)

// The series and the distinct values of more than one process cannot be
// added up: two processes can see the same series. A merged count is the
// largest count of one process, a lower bound. The data points add up.

// MergeOverviews merges the overviews of more than one process.
func MergeOverviews(os []Overview) Overview {
	out := Overview{Metrics: []Metric{}}
	byName := map[string]*Metric{}
	for _, o := range os {
		out.Dropped += o.Dropped
		if out.Since.IsZero() || (!o.Since.IsZero() && o.Since.Before(out.Since)) {
			out.Since = o.Since
		}
		for _, m := range o.Metrics {
			d := byName[m.Name]
			if d == nil {
				cp := m
				byName[m.Name] = &cp
				continue
			}
			mergeMetric(d, &m)
		}
	}
	for _, m := range byName {
		out.Metrics = append(out.Metrics, *m)
	}
	slices.SortFunc(out.Metrics, func(a, b Metric) int {
		return cmp.Or(cmp.Compare(b.Series, a.Series), cmp.Compare(a.Name, b.Name))
	})
	return out
}

func mergeMetric(d, s *Metric) {
	d.Points += s.Points
	d.Series = max(d.Series, s.Series)
	d.SeriesCapped = d.SeriesCapped || s.SeriesCapped
	d.Attributes = max(d.Attributes, s.Attributes)
	d.LastSeen = latest(d.LastSeen, s.LastSeen)
}

func latest(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// MergeDetails merges the details of one metric; ok is false when no
// process has it.
func MergeDetails(ds []Detail) (Detail, bool) {
	if len(ds) == 0 {
		return Detail{}, false
	}
	out := Detail{Metric: ds[0].Metric}
	type keyID struct {
		name     string
		resource bool
	}
	keys := map[keyID]*Attribute{}
	vals := map[keyID]map[string]uint64{}
	for i, d := range ds {
		if i > 0 {
			mergeMetric(&out.Metric, &d.Metric)
		}
		for _, a := range d.Keys {
			id := keyID{a.Key, a.Resource}
			k := keys[id]
			if k == nil {
				k = &Attribute{Key: a.Key, Resource: a.Resource}
				keys[id], vals[id] = k, map[string]uint64{}
			}
			k.Distinct = max(k.Distinct, a.Distinct)
			k.Capped = k.Capped || a.Capped
			for _, v := range a.Top {
				vals[id][v.Value] += v.Points
			}
		}
	}
	out.Keys = make([]Attribute, 0, len(keys))
	for id, k := range keys {
		k.Top = top(vals[id])
		out.Keys = append(out.Keys, *k)
	}
	slices.SortFunc(out.Keys, func(a, b Attribute) int {
		return cmp.Or(cmp.Compare(b.Distinct, a.Distinct), cmp.Compare(a.Key, b.Key))
	})
	return out, true
}
