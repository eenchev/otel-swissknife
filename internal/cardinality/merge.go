package cardinality

import (
	"cmp"
	"maps"
	"slices"
	"time"
)

// MergeTrackers returns a tracker with the state of all ts: the series and
// the values that more than one has count one time. The limits are the ones
// of New.
func MergeTrackers(ts []*Tracker) *Tracker {
	out := New()
	for i, t := range ts {
		t.mu.Lock()
		if i == 0 || t.since.Before(out.since) {
			out.since = t.since
		}
		out.dropped += t.dropped
		for _, name := range slices.Sorted(maps.Keys(t.metrics)) {
			m := t.metrics[name]
			d := out.metrics[name]
			if d == nil {
				if len(out.metrics) >= out.rows {
					out.dropped += m.points
					continue
				}
				d = &metric{series: make(map[uint64]struct{}, len(m.series)), keys: map[keyID]*keyStat{}}
				out.metrics[name] = d
			}
			d.addAll(m)
		}
		t.mu.Unlock()
	}
	return out
}

// addAll adds the counts of m, the same metric in another tracker.
func (d *metric) addAll(m *metric) {
	if d.typ == "" || m.lastSeen.After(d.lastSeen) {
		d.typ, d.lastSeen = m.typ, m.lastSeen
	}
	d.points += m.points
	d.seriesCapped = d.seriesCapped || m.seriesCapped
	for h := range m.series {
		if _, ok := d.series[h]; !ok && len(d.series) >= maxSeries {
			d.seriesCapped = true
			break
		}
		d.series[h] = struct{}{}
	}
	for id, k := range m.keys {
		dk := d.keys[id]
		if dk == nil {
			if len(d.keys) >= maxKeys {
				continue
			}
			dk = &keyStat{values: make(map[string]uint64, len(k.values))}
			d.keys[id] = dk
		}
		dk.addAll(k)
	}
}

func (d *keyStat) addAll(k *keyStat) {
	d.capped = d.capped || k.capped
	for v, n := range k.values {
		if _, ok := d.values[v]; !ok && len(d.values) >= maxValues {
			d.capped = true
			continue
		}
		d.values[v] += n
	}
}

// The live record of an analyzer has only the counts. The series and the
// distinct values of more than one process cannot be added up: two processes
// can see the same series. A merged count is the largest count of one
// process, a lower bound. The data points add up.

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
