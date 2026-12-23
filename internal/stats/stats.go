// Package stats counts what passes through the troubleshooter: requests,
// items and bytes per signal, a per-second history, top names and services,
// and a catalog of attribute keys and sample values.
package stats

import (
	"maps"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/findings"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/numutil"
)

const (
	historySeconds = 300 // per-second history of the charts
	// ringSeconds are the seconds kept: the stats history reads a step of 5m
	// up to one minute after its end.
	ringSeconds   = historySeconds + 90
	maxTopKeys    = 2000 // distinct names/services tracked before folding into "(other)"
	maxAttrKeys   = 500  // distinct attribute keys tracked per location
	maxAttrValues = 20   // sample values kept per attribute key
	otherKey      = "(other)"
)

// Registry holds the statistics of every signal.
type Registry struct {
	signals map[model.Signal]*Signal
}

// NewRegistry creates an empty registry.
func NewRegistry() *Registry {
	r := &Registry{signals: map[model.Signal]*Signal{}}
	for _, s := range model.AllSignals {
		r.signals[s] = newSignal(s)
	}
	return r
}

// Get returns the statistics of one signal.
func (r *Registry) Get(s model.Signal) *Signal { return r.signals[s] }

type bucket struct {
	sec      int64
	requests uint64
	items    uint64
	bytes    uint64
	errors   uint64
	rejected uint64 // requests refused
	failed   uint64 // items that destinations failed or refused
	latency  [latencyBuckets]uint32
	duration [latencyBuckets]uint32 // span durations (traces)
	samples  uint64                 // samples in profiles (profiles)
}

// Signal holds the statistics of one signal type.
type Signal struct {
	signal model.Signal

	mu        sync.Mutex
	requests  uint64
	items     uint64
	bytes     uint64
	errItems  uint64 // items flagged as errors (span status / log severity)
	rejected  uint64 // requests we refused
	byReason  map[string]uint64
	byTrans   map[string]uint64
	lastSeen  time.Time
	history   [ringSeconds]bucket
	names     findings.Counts
	services  findings.Counts
	types     findings.Counts
	resAttrs  map[string]*attrStat
	itemAttrs map[string]*attrStat
	events    []Event
	dests     map[string]*destWindow // sends per destination, by name
}

type attrStat struct {
	count  uint64
	values findings.Counts
}

func newSignal(s model.Signal) *Signal {
	sig := &Signal{signal: s}
	sig.resetLocked()
	return sig
}

func (s *Signal) resetLocked() {
	s.requests, s.items, s.bytes, s.errItems, s.rejected = 0, 0, 0, 0, 0
	s.byTrans = map[string]uint64{}
	s.byReason = map[string]uint64{}
	s.lastSeen = time.Time{}
	s.history = [ringSeconds]bucket{}
	s.names, s.services, s.types = findings.Counts{}, findings.Counts{}, findings.Counts{}
	s.resAttrs = map[string]*attrStat{}
	s.itemAttrs = map[string]*attrStat{}
	s.events = nil
	s.dests = map[string]*destWindow{}
}

// Reset clears all counters of the signal.
func (s *Signal) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetLocked()
}

// The reasons of a refused request.
const (
	ReasonDecode          = "decode"          // the request could not be read or decoded
	ReasonTooLarge        = "too_large"       // over the size limit of the receiver
	ReasonUnauthenticated = "unauthenticated" // no valid bearer token
	ReasonIngest          = "ingest"          // not committed to the ingress archive (ingestor role)
)

// RejectReasons are all reasons, in a fixed order.
var RejectReasons = []string{ReasonDecode, ReasonTooLarge, ReasonUnauthenticated, ReasonIngest}

// Rejected counts a request that the proxy refused, with the reason.
func (s *Signal) Rejected(transport, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rejected++
	s.bucketLocked(time.Now()).rejected++
	s.byReason[reason]++
	s.byTrans[transport+" (rejected)"]++
}

// Request is an in-progress recording of one export request. Call Item for
// every item and then Done.
type Request struct {
	s       *Signal
	now     time.Time
	items   uint64
	errs    uint64
	seenRes map[any]bool
}

// Begin starts recording one request and holds the signal's lock until Done.
func (s *Signal) Begin(transport string, size int) *Request {
	s.mu.Lock()
	now := time.Now()
	s.requests++
	s.bytes += numutil.U64(int64(size))
	s.byTrans[transport]++
	s.lastSeen = now
	b := s.bucketLocked(now)
	b.requests++
	b.bytes += numutil.U64(int64(size))
	return &Request{s: s, now: now, seenRes: map[any]bool{}}
}

func (s *Signal) bucketLocked(now time.Time) *bucket {
	sec := now.Unix()
	b := &s.history[sec%ringSeconds]
	if b.sec != sec {
		*b = bucket{sec: sec}
	}
	return b
}

// Item records one item of the request.
func (r *Request) Item(v *model.View) {
	s := r.s
	r.items++
	if v.Error {
		r.errs++
	}
	bump(&s.names, v.Label())
	bump(&s.types, v.Type)
	svc := v.Service()
	if svc == "" {
		svc = "(no service)"
	}
	bump(&s.services, svc)
	if !r.seenRes[v.Resource] {
		r.seenRes[v.Resource] = true
		for _, kv := range v.Resource.GetAttributes() {
			catalog(s.resAttrs, kv.GetKey(), model.AnyToString(kv.GetValue()))
		}
	}
	for _, kv := range v.Attrs {
		catalog(s.itemAttrs, kv.GetKey(), model.AnyToString(kv.GetValue()))
	}
	r.shape(v)
}

// shape counts what the views of one signal chart: the span duration
// and the samples of a profile.
func (r *Request) shape(v *model.View) {
	if sp := v.Span(); sp != nil {
		ms := 0.0
		if sp.GetEndTimeUnixNano() > sp.GetStartTimeUnixNano() {
			ms = float64(sp.GetEndTimeUnixNano()-sp.GetStartTimeUnixNano()) / 1e6
		}
		r.s.bucketLocked(r.now).duration[bucketOf(ms)]++
	}
	if p := v.Profile(); p != nil {
		r.s.bucketLocked(r.now).samples += numutil.U64(int64(len(p.GetSamples())))
	}
}

// AddItems counts items without per-item breakdowns.
func (r *Request) AddItems(n int) { r.items += numutil.U64(int64(n)) }

// Done finishes the request and releases the lock.
func (r *Request) Done() {
	s := r.s
	s.items += r.items
	s.errItems += r.errs
	b := s.bucketLocked(r.now)
	b.items += r.items
	b.errors += r.errs
	s.mu.Unlock()
}

func bump(c *findings.Counts, k string) {
	if !c.Add(k, 1, maxTopKeys) {
		c.Add(otherKey, 1, maxTopKeys+1)
	}
}

func catalog(m map[string]*attrStat, key, val string) {
	a, ok := m[key]
	if !ok {
		if len(m) >= maxAttrKeys {
			return
		}
		a = &attrStat{}
		m[strings.Clone(key)] = a
	}
	a.count++
	if len(val) > 200 {
		val = val[:200] + "…"
	}
	a.values.Add(val, 1, maxAttrValues)
}

// Point is one second of history.
type Point struct {
	Time     int64  `json:"t"`
	Requests uint64 `json:"requests"`
	Items    uint64 `json:"items"`
	Bytes    uint64 `json:"bytes"`
	Errors   uint64 `json:"errors"`
	// Rejected counts the requests that the proxy refused.
	Rejected uint64 `json:"rejected"`
	// Failed counts the items that destinations failed or refused.
	Failed uint64 `json:"failed"`
	// Samples counts the samples of the profiles (profiles only).
	Samples uint64 `json:"samples,omitempty"`
	// DurationP50Ms, DurationP95Ms and DurationP99Ms are span duration
	// percentiles of the second (traces only; absent with no spans).
	DurationP50Ms float64 `json:"duration_p50_ms,omitempty"`
	DurationP95Ms float64 `json:"duration_p95_ms,omitempty"`
	DurationP99Ms float64 `json:"duration_p99_ms,omitempty"`
}

// Count is a key with a counter.
type Count struct {
	Key   string `json:"key"`
	Count uint64 `json:"count"`
}

// Summary is the JSON-friendly snapshot of a signal's counters.
type Summary struct {
	Signal     model.Signal `json:"signal"`
	ItemNoun   string       `json:"item_noun"`
	Requests   uint64       `json:"requests"`
	Items      uint64       `json:"items"`
	Bytes      uint64       `json:"bytes"`
	ErrorItems uint64       `json:"error_items"`
	Rejected   uint64       `json:"rejected"`
	// RejectedBy counts the refused requests by reason.
	RejectedBy  map[string]uint64 `json:"rejected_by_reason"`
	ByTransport map[string]uint64 `json:"by_transport"`
	LastSeen    *time.Time        `json:"last_seen,omitempty"`
	// Rates over the last 10 seconds.
	RequestsPerSec float64 `json:"requests_per_sec"`
	ItemsPerSec    float64 `json:"items_per_sec"`
	BytesPerSec    float64 `json:"bytes_per_sec"`
}

// Detail adds history and breakdowns to Summary.
type Detail struct {
	Summary
	History  []Point `json:"history"`
	Names    []Count `json:"top_names"`
	Services []Count `json:"top_services"`
	Types    []Count `json:"types"`
	// Events are the marks of the history window, oldest first.
	Events []Event `json:"events"`
	// LatencyP95Ms is the p95 send latency to destinations over the
	// history window; absent when nothing was sent.
	LatencyP95Ms *float64 `json:"latency_p95_ms,omitempty"`
	// SpanDuration has the span duration percentiles of the history
	// window; absent when there are no spans.
	SpanDuration *Percentiles `json:"span_duration,omitempty"`
	// Destinations are the items sent to each destination and the items
	// it failed or refused, over the history window.
	Destinations []DestFailed `json:"destinations"`
	// Reset is the logical reset of Main that applies, if any.
	Reset *ResetInfo `json:"reset,omitempty"`
}

// AttrKey describes one attribute key seen in traffic.
type AttrKey struct {
	Key    string  `json:"key"`
	Count  uint64  `json:"count"`
	Values []Count `json:"values"`
}

// Attributes lists attribute keys seen on resources and on items.
type Attributes struct {
	Resource []AttrKey `json:"resource"`
	Item     []AttrKey `json:"item"`
}

// Summary returns a snapshot of the counters.
func (s *Signal) Summary() Summary {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.summaryLocked()
}

func (s *Signal) summaryLocked() Summary {
	sum := Summary{
		Signal:      s.signal,
		ItemNoun:    s.signal.ItemNoun(),
		Requests:    s.requests,
		Items:       s.items,
		Bytes:       s.bytes,
		ErrorItems:  s.errItems,
		Rejected:    s.rejected,
		RejectedBy:  maps.Clone(s.byReason),
		ByTransport: map[string]uint64{},
	}
	for k, v := range s.byTrans {
		sum.ByTransport[k] = v
	}
	if !s.lastSeen.IsZero() {
		t := s.lastSeen
		sum.LastSeen = &t
	}
	// Rate over the last 10 complete seconds.
	now := time.Now().Unix()
	const window = 10
	var r, i, b uint64
	for sec := now - window; sec < now; sec++ {
		bk := s.history[sec%ringSeconds]
		if bk.sec == sec {
			r += bk.requests
			i += bk.items
			b += bk.bytes
		}
	}
	sum.RequestsPerSec = float64(r) / window
	sum.ItemsPerSec = float64(i) / window
	sum.BytesPerSec = float64(b) / window
	return sum
}

// Detail returns the summary plus history and top lists.
func (s *Signal) Detail(top int) Detail {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := Detail{Summary: s.summaryLocked()}
	now := time.Now().Unix()
	d.History = make([]Point, 0, historySeconds)
	for sec := now - historySeconds + 1; sec <= now; sec++ {
		bk := s.history[sec%ringSeconds]
		p := Point{Time: sec}
		if bk.sec == sec {
			p.Requests, p.Items, p.Bytes, p.Errors = bk.requests, bk.items, bk.bytes, bk.errors
			p.Rejected, p.Failed, p.Samples = bk.rejected, bk.failed, bk.samples
			p.DurationP50Ms, p.DurationP95Ms, p.DurationP99Ms = percentiles(bk.duration[:])
		}
		d.History = append(d.History, p)
	}
	s.timelineLocked(&d, now-historySeconds+1)
	d.Names = topN(s.names.Map(), top)
	d.Services = topN(s.services.Map(), top)
	d.Types = topN(s.types.Map(), 0)
	return d
}

// Attributes returns the attribute catalog.
func (s *Signal) Attributes() Attributes {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Attributes{Resource: attrList(s.resAttrs), Item: attrList(s.itemAttrs)}
}

func attrList(m map[string]*attrStat) []AttrKey {
	out := make([]AttrKey, 0, len(m))
	for k, a := range m {
		out = append(out, AttrKey{Key: k, Count: a.count, Values: topN(a.values.Map(), 0)})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Key < out[j].Key
	})
	return out
}

func topN(m map[string]uint64, n int) []Count {
	out := make([]Count, 0, len(m))
	for k, v := range m {
		out = append(out, Count{k, v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Key < out[j].Key
	})
	if n > 0 && len(out) > n {
		out = out[:n]
	}
	return out
}
