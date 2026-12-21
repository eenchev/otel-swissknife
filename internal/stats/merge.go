package stats

import (
	"maps"
	"sort"
)

// MergeDetails adds up the details of more than one process (the
// ingestors, for Main; docs/cluster.md). The counters, the rates and the
// top lists add up. A percentile cannot be added up: the merged one is the
// largest of the processes, an upper bound.
func MergeDetails(ds []Detail, top int) Detail {
	if len(ds) == 0 {
		return Detail{History: []Point{}, Events: []Event{}, Destinations: []DestFailed{}}
	}
	out := Detail{Summary: MergeSummaries(summaries(ds))}
	names, services, types := map[string]uint64{}, map[string]uint64{}, map[string]uint64{}
	points := map[int64]*Point{}
	dests := map[string]*DestFailed{}
	for i := range ds {
		d := &ds[i]
		addTop(names, d.Names)
		addTop(services, d.Services)
		addTop(types, d.Types)
		addPoints(points, d.History)
		out.Events = append(out.Events, d.Events...)
		out.LatencyP95Ms = maxPtr(out.LatencyP95Ms, d.LatencyP95Ms)
		out.SpanDuration = maxPercentiles(out.SpanDuration, d.SpanDuration)
		for _, x := range d.Destinations {
			t := dests[x.Name]
			if t == nil {
				t = &DestFailed{Name: x.Name}
				dests[x.Name] = t
			}
			t.Items += x.Items
			t.Failed += x.Failed
		}
	}
	out.Names, out.Services, out.Types = topN(names, top), topN(services, top), topN(types, 0)
	out.History = sortedPoints(points)
	sort.SliceStable(out.Events, func(i, j int) bool { return out.Events[i].Time < out.Events[j].Time })
	if out.Events == nil {
		out.Events = []Event{}
	}
	out.Destinations = make([]DestFailed, 0, len(dests))
	for _, k := range sortedKeys(dests) {
		out.Destinations = append(out.Destinations, *dests[k])
	}
	return out
}

func summaries(ds []Detail) []Summary {
	out := make([]Summary, len(ds))
	for i := range ds {
		out[i] = ds[i].Summary
	}
	return out
}

// MergeSummaries adds up the summaries of one signal.
func MergeSummaries(ss []Summary) Summary {
	out := Summary{RejectedBy: map[string]uint64{}, ByTransport: map[string]uint64{}}
	for i := range ss {
		s := &ss[i]
		out.Signal, out.ItemNoun = s.Signal, s.ItemNoun
		out.Requests += s.Requests
		out.Items += s.Items
		out.Bytes += s.Bytes
		out.ErrorItems += s.ErrorItems
		out.Rejected += s.Rejected
		out.RequestsPerSec += s.RequestsPerSec
		out.ItemsPerSec += s.ItemsPerSec
		out.BytesPerSec += s.BytesPerSec
		addMap(out.RejectedBy, s.RejectedBy)
		addMap(out.ByTransport, s.ByTransport)
		if s.LastSeen != nil && (out.LastSeen == nil || s.LastSeen.After(*out.LastSeen)) {
			t := *s.LastSeen
			out.LastSeen = &t
		}
	}
	return out
}

// MergeAttributes adds up the attribute catalogs.
func MergeAttributes(as []Attributes) Attributes {
	res, item := map[string]*attrSum{}, map[string]*attrSum{}
	for _, a := range as {
		addAttrs(res, a.Resource)
		addAttrs(item, a.Item)
	}
	return Attributes{Resource: attrsOf(res), Item: attrsOf(item)}
}

type attrSum struct {
	count  uint64
	values map[string]uint64
}

func addAttrs(m map[string]*attrSum, keys []AttrKey) {
	for _, k := range keys {
		s := m[k.Key]
		if s == nil {
			s = &attrSum{values: map[string]uint64{}}
			m[k.Key] = s
		}
		s.count += k.Count
		addTop(s.values, k.Values)
	}
}

func attrsOf(m map[string]*attrSum) []AttrKey {
	out := make([]AttrKey, 0, len(m))
	for k, s := range m {
		out = append(out, AttrKey{Key: k, Count: s.count, Values: topN(s.values, 0)})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Key < out[j].Key
	})
	return out
}

func addTop(m map[string]uint64, cs []Count) {
	for _, c := range cs {
		m[c.Key] += c.Count
	}
}

func addMap(dst, src map[string]uint64) {
	for k, v := range src {
		dst[k] += v
	}
}

func addPoints(m map[int64]*Point, ps []Point) {
	for _, p := range ps {
		t := m[p.Time]
		if t == nil {
			t = &Point{Time: p.Time}
			m[p.Time] = t
		}
		t.Requests += p.Requests
		t.Items += p.Items
		t.Bytes += p.Bytes
		t.Errors += p.Errors
		t.Rejected += p.Rejected
		t.Failed += p.Failed
		t.Samples += p.Samples
		t.DurationP50Ms = max(t.DurationP50Ms, p.DurationP50Ms)
		t.DurationP95Ms = max(t.DurationP95Ms, p.DurationP95Ms)
		t.DurationP99Ms = max(t.DurationP99Ms, p.DurationP99Ms)
	}
}

// sortedPoints are the points of the last history window, oldest first.
// The processes publish at different times: the window ends at the newest
// point.
func sortedPoints(m map[int64]*Point) []Point {
	keys := sortedKeys(m)
	out := make([]Point, 0, historySeconds)
	if len(keys) == 0 {
		return out
	}
	last := keys[len(keys)-1]
	for _, k := range keys {
		if k > last-historySeconds {
			out = append(out, *m[k])
		}
	}
	return out
}

func sortedKeys[K int64 | string, V any](m map[K]V) []K {
	keys := make([]K, 0, len(m))
	for k := range maps.Keys(m) {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	return keys
}

func maxPtr(a, b *float64) *float64 {
	if b == nil || (a != nil && *a >= *b) {
		return a
	}
	v := *b
	return &v
}

func maxPercentiles(a, b *Percentiles) *Percentiles {
	if b == nil {
		return a
	}
	if a == nil {
		c := *b
		return &c
	}
	return &Percentiles{P50Ms: max(a.P50Ms, b.P50Ms), P95Ms: max(a.P95Ms, b.P95Ms), P99Ms: max(a.P99Ms, b.P99Ms)}
}
