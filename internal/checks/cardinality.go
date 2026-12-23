package checks

import (
	"cmp"
	"hash/maphash"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// CardinalityWindow is the time in which the cardinality limits count. A
// count that never starts again would pass each limit at some time, as
// each new pod adds series.
const CardinalityWindow = time.Hour

const (
	maxWindowMetrics = 2000 // metric names counted in one window
	maxWindowKeys    = 100  // attribute keys counted for each metric
)

// window counts the different series of each metric, and the different
// values of its attributes, since start. It is not in the durable
// snapshots: a restart starts a new window.
type window struct {
	mu      sync.Mutex
	start   time.Time
	rows    int // the most metrics counted
	metrics map[string]*metricWindow
}

type attrID struct {
	key      string
	resource bool
}

type metricWindow struct {
	series map[uint64]struct{}
	values map[attrID]map[uint64]struct{}
}

// overLimit is one count over its limit: of the series (key is then the
// attribute with the most values) or of the values of key.
type overLimit struct {
	rule string
	attrID
	count int
}

// attrHash identifies one attribute with its value.
type attrHash struct {
	attrID
	hash uint64
}

var hashSeed = maphash.MakeSeed()

func hashAttrs(kvs []*commonpb.KeyValue, resource bool) []attrHash {
	out := make([]attrHash, len(kvs))
	for i, kv := range kvs {
		k := kv.GetKey()
		h := maphash.Comparable(hashSeed, [2]string{k, model.AnyToString(kv.GetValue())})
		out[i] = attrHash{attrID{k, resource}, h}
	}
	return out
}

// seriesHash does not depend on the order of the attributes.
func seriesHash(resource, point []attrHash) uint64 {
	var r, p uint64
	for _, a := range resource {
		r += a.hash
	}
	for _, a := range point {
		p += a.hash
	}
	return r*31 + p
}

// limitCardinality counts the series and the values of one data point, and
// adds an issue for each limit that its metric is over.
func (s *Session) limitCardinality(v *model.View) {
	if s.lim.MaxMetricSeries <= 0 && s.lim.MaxAttributeValues <= 0 {
		return
	}
	if s.resHashes == nil {
		s.resHashes = hashAttrs(v.Resource.GetAttributes(), true)
	}
	for _, o := range s.c.window.add(v.Name, s.resHashes, hashAttrs(v.Attrs, false), s.lim, time.Now()) {
		if o.rule == TooManySeries {
			s.addIssue(v, hit{
				rule: o.rule, where: "metric", subject: v.Name, size: o.count, cause: o.key,
				detail: over(int64(s.lim.MaxMetricSeries)) + " series in 1 hour",
			})
			continue
		}
		where := itemWhere(v.Signal)
		if o.resource {
			where = "resource"
		}
		s.addIssue(v, hit{
			rule: o.rule, where: where, subject: o.key, size: o.count,
			detail: over(int64(s.lim.MaxAttributeValues)) + " values on one metric in 1 hour",
		})
	}
}

// add counts one data point and returns the limits that its metric is over.
func (w *window) add(name string, resource, point []attrHash, lim config.Limits, now time.Time) []overLimit {
	w.mu.Lock()
	defer w.mu.Unlock()
	if now.Sub(w.start) >= CardinalityWindow {
		w.start, w.metrics = now, map[string]*metricWindow{}
	}
	m := w.metrics[name]
	if m == nil {
		if len(w.metrics) >= w.rows {
			return nil
		}
		m = &metricWindow{series: map[uint64]struct{}{}, values: map[attrID]map[uint64]struct{}{}}
		w.metrics[strings.Clone(name)] = m
	}
	series := seriesHash(resource, point)
	// The values of a known series are known too.
	if _, ok := m.series[series]; !ok {
		put(m.series, series, config.MaxMetricSeries)
		m.addValues(resource)
		m.addValues(point)
	}
	return m.over(resource, point, lim)
}

// put adds h to a set that keeps one entry more than the largest limit, so
// a set at that limit can still go over it.
func put(set map[uint64]struct{}, h uint64, limit int) {
	if len(set) <= limit {
		set[h] = struct{}{}
	}
}

func (m *metricWindow) addValues(attrs []attrHash) {
	for _, a := range attrs {
		set := m.values[a.attrID]
		if set == nil {
			if len(m.values) >= maxWindowKeys {
				continue
			}
			set = map[uint64]struct{}{}
			m.values[attrID{strings.Clone(a.key), a.resource}] = set
		}
		put(set, a.hash, config.MaxAttributeValues)
	}
}

func (m *metricWindow) over(resource, point []attrHash, lim config.Limits) []overLimit {
	var out []overLimit
	if l := lim.MaxMetricSeries; l > 0 && len(m.series) > l {
		out = append(out, overLimit{TooManySeries, m.top(), len(m.series)})
	}
	l := lim.MaxAttributeValues
	if l <= 0 {
		return out
	}
	for _, attrs := range [...][]attrHash{resource, point} {
		for _, a := range attrs {
			if n := len(m.values[a.attrID]); n > l {
				out = append(out, overLimit{TooManyValues, a.attrID, n})
			}
		}
	}
	return out
}

// top is the attribute with the most values: the one that makes the most
// series. With the same count, a data point attribute comes first.
func (m *metricWindow) top() attrID {
	if len(m.values) == 0 {
		return attrID{}
	}
	return slices.MaxFunc(slices.Collect(maps.Keys(m.values)), func(a, b attrID) int {
		return cmp.Or(cmp.Compare(len(m.values[a]), len(m.values[b])), cmp.Compare(b.order(), a.order()))
	})
}

func (a attrID) order() string {
	if a.resource {
		return "1" + a.key
	}
	return "0" + a.key
}

// ShareWindow makes c count the cardinality together with o. The partitions
// of an analyzer do so: the requests go to the partitions in turn, so the
// count of one partition misses most values that never repeat. Call it
// before the first Begin.
func (c *Checker) ShareWindow(o *Checker) { c.window = o.window }

// reset starts a new window.
func (w *window) reset() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.metrics = map[string]*metricWindow{}
}
