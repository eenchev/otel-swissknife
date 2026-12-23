// Package cardinality tracks how many series each metric has and which
// attributes make them: per attribute, the number of distinct values and
// the most frequent ones. It answers "which attribute is exploding my
// series count?".
package cardinality

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/findings"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// Limits keep memory bounded; a capped count reads as "at least".
const (
	maxMetrics = 2000                      // metric names tracked
	maxSeries  = config.MaxMetricSeries    // distinct series counted per metric
	maxKeys    = 100                       // attribute keys tracked per metric
	maxValues  = config.MaxAttributeValues // distinct values counted per attribute
	topValues  = 10                        // values listed per attribute
)

type keyID struct {
	name     string
	resource bool
}

type keyStat struct {
	values findings.Counts
	capped bool
}

type metric struct {
	typ          string
	points       uint64
	series       map[uint64]struct{}
	seriesCapped bool
	keys         map[keyID]*keyStat
	lastSeen     time.Time
}

// Tracker holds the cardinality of every metric seen.
type Tracker struct {
	mu      sync.Mutex
	metrics map[string]*metric
	// dropped counts data points of metrics not tracked (over maxMetrics).
	dropped uint64
	since   time.Time
	rows    int // the most metrics tracked
}

// New returns an empty tracker.
func New() *Tracker { return NewSized(maxMetrics) }

// NewSized returns an empty tracker that tracks at most rows metrics.
func NewSized(rows int) *Tracker {
	return &Tracker{metrics: map[string]*metric{}, since: time.Now(), rows: max(rows, 1)}
}

// Session tracks the data points of one request. Not safe for
// concurrent use.
type Session struct {
	t       *Tracker
	lastRes *resourcepb.Resource
	resVals []string
	resHash uint64
	started bool
	vals    []string // memory for the values of one point
	// same is the metric of the last point, and more are the next points
	// with the same metric and resource: their resource attributes are
	// counted together.
	same *metric
	more uint64
}

// Begin starts a request.
func (t *Tracker) Begin() *Session { return &Session{t: t} }

// attrHash is FNV-1a over key, 0 and value. It is the same in every
// process, so a restored snapshot keeps its series
// (docs/analyzer.md#durable-findings).
func attrHash(kv *commonpb.KeyValue, val string) uint64 {
	h := uint64(14695981039346656037)
	for _, s := range [...]string{kv.GetKey(), "\x00", val} {
		for i := range len(s) {
			h ^= uint64(s[i])
			h *= 1099511628211
		}
	}
	return h
}

// setHash combines attribute hashes independent of their order.
func setHash(kvs []*commonpb.KeyValue, vals []string) uint64 {
	var sum, xor uint64
	for i, kv := range kvs {
		a := attrHash(kv, vals[i])
		sum += a
		xor ^= a * 0x9E3779B97F4A7C15
	}
	return sum ^ (xor << 1)
}

// appendValues adds the values of kvs to out.
func appendValues(out []string, kvs []*commonpb.KeyValue) []string {
	for _, kv := range kvs {
		out = append(out, model.AnyToString(kv.GetValue()))
	}
	return out
}

// Item tracks one metric data point; other items are ignored. Call Done
// after the last one.
func (s *Session) Item(v *model.View) {
	if v.Signal != model.Metrics {
		return
	}
	resAttrs := v.Resource.GetAttributes()
	if !s.started || v.Resource != s.lastRes {
		s.Done()
		s.started, s.lastRes = true, v.Resource
		s.resVals = appendValues(s.resVals[:0], resAttrs)
		s.resHash = setHash(resAttrs, s.resVals)
	}
	s.vals = appendValues(s.vals[:0], v.Attrs)
	series := s.resHash*31 + setHash(v.Attrs, s.vals)

	t := s.t
	t.mu.Lock()
	defer t.mu.Unlock()
	m := t.metrics[v.Name]
	if m == nil {
		if len(t.metrics) >= t.rows {
			t.dropped++
			return
		}
		m = &metric{series: map[uint64]struct{}{}, keys: map[keyID]*keyStat{}}
		t.metrics[strings.Clone(v.Name)] = m
	}
	m.typ, m.lastSeen = v.Type, time.Now()
	m.points++
	if _, ok := m.series[series]; !ok {
		if len(m.series) < maxSeries {
			m.series[series] = struct{}{}
		} else {
			m.seriesCapped = true
		}
	}
	m.count(v.Attrs, s.vals, false, 1)
	if m == s.same {
		s.more++
		return
	}
	s.countMore()
	s.same = m
	m.count(resAttrs, s.resVals, true, 1)
}

// Done counts what is left of the request.
func (s *Session) Done() {
	s.t.mu.Lock()
	defer s.t.mu.Unlock()
	s.countMore()
}

func (s *Session) countMore() {
	if s.more > 0 {
		s.same.count(s.lastRes.GetAttributes(), s.resVals, true, s.more)
	}
	s.same, s.more = nil, 0
}

// count adds n points with the attributes kvs.
func (m *metric) count(kvs []*commonpb.KeyValue, vals []string, resource bool, n uint64) {
	for i, kv := range kvs {
		id := keyID{kv.GetKey(), resource}
		k := m.keys[id]
		if k == nil {
			if len(m.keys) >= maxKeys {
				continue
			}
			k = &keyStat{}
			id.name = strings.Clone(id.name)
			m.keys[id] = k
		}
		if !k.values.Add(vals[i], n, maxValues) {
			k.capped = true
		}
	}
}

// Metric is one metric's summary.
type Metric struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Points uint64 `json:"points"`
	Series int    `json:"series"`
	// SeriesCapped: there are more than Series series.
	SeriesCapped bool      `json:"series_capped"`
	Attributes   int       `json:"attributes"`
	LastSeen     time.Time `json:"last_seen"`
}

// Overview lists the metrics, most series first.
type Overview struct {
	Metrics []Metric  `json:"metrics"`
	Dropped uint64    `json:"dropped"`
	Since   time.Time `json:"since"`
	// ResetAt is the logical reset of Main: it hides the rows last seen
	// before it. The counts of a row seen again stay whole.
	ResetAt *time.Time `json:"reset_at,omitempty"`
}

// Value is one attribute value and its data points.
type Value struct {
	Value  string `json:"value"`
	Points uint64 `json:"points"`
}

// Attribute is one attribute key of a metric.
type Attribute struct {
	Key      string `json:"key"`
	Resource bool   `json:"resource"`
	Distinct int    `json:"distinct"`
	// Capped: there are more than Distinct values.
	Capped bool    `json:"capped"`
	Top    []Value `json:"top"`
}

// Detail is one metric with its attributes, most distinct values first.
type Detail struct {
	Metric
	Keys []Attribute `json:"keys"`
}

func (m *metric) summary(name string) Metric {
	return Metric{
		Name: name, Type: m.typ, Points: m.points, Series: len(m.series), SeriesCapped: m.seriesCapped,
		Attributes: len(m.keys), LastSeen: m.lastSeen,
	}
}

// Overview returns every metric, most series first.
func (t *Tracker) Overview() Overview {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := Overview{Metrics: make([]Metric, 0, len(t.metrics)), Dropped: t.dropped, Since: t.since}
	for name, m := range t.metrics {
		out.Metrics = append(out.Metrics, m.summary(name))
	}
	slices.SortFunc(out.Metrics, func(a, b Metric) int {
		return cmp.Or(cmp.Compare(b.Series, a.Series), cmp.Compare(a.Name, b.Name))
	})
	return out
}

// Detail returns one metric's attributes; false if it is not tracked.
func (t *Tracker) Detail(name string) (Detail, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	m, ok := t.metrics[name]
	if !ok {
		return Detail{}, false
	}
	d := Detail{Metric: m.summary(name), Keys: make([]Attribute, 0, len(m.keys))}
	for id, k := range m.keys {
		d.Keys = append(d.Keys, Attribute{
			Key: id.name, Resource: id.resource, Distinct: k.values.Len(), Capped: k.capped, Top: top(k.values.Map()),
		})
	}
	slices.SortFunc(d.Keys, func(a, b Attribute) int {
		return cmp.Or(cmp.Compare(b.Distinct, a.Distinct), cmp.Compare(a.Key, b.Key))
	})
	return d, true
}

func top(vals map[string]uint64) []Value {
	out := make([]Value, 0, len(vals))
	for v, n := range vals {
		out = append(out, Value{v, n})
	}
	slices.SortFunc(out, func(a, b Value) int {
		return cmp.Or(cmp.Compare(b.Points, a.Points), cmp.Compare(a.Value, b.Value))
	})
	return out[:min(len(out), topValues)]
}

// Reset forgets everything.
func (t *Tracker) Reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.metrics, t.dropped, t.since = map[string]*metric{}, 0, time.Now()
}
