package capture

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
)

// Limits bound a capture's buffer.
type Limits struct {
	MaxItems     int  `json:"max_items,omitempty" yaml:"max_items,omitempty"`
	StopWhenFull bool `json:"stop_when_full,omitempty" yaml:"stop_when_full,omitempty"`
}

// Spec is the definition of a capture session: a filter plus limits.
type Spec struct {
	ID     string       `json:"id" yaml:"id,omitempty"`
	Name   string       `json:"name" yaml:"name"`
	Signal model.Signal `json:"signal" yaml:"signal"`
	Match  []Rule       `json:"match,omitempty" yaml:"match,omitempty"`
	Any    []Rule       `json:"any,omitempty" yaml:"any,omitempty"`
	Limits Limits       `json:"limits" yaml:"limits,omitempty"`
	// Sampling limits how many matching items are kept.
	Sampling *Sampling `json:"sampling,omitempty" yaml:"sampling,omitempty"`
	Paused   bool      `json:"paused,omitempty" yaml:"paused,omitempty"`
	// Persist keeps the capture (and its items) on disk across restarts
	// when a data directory is configured.
	Persist bool `json:"persist,omitempty" yaml:"persist,omitempty"`
}

const defaultMaxItems = 1000

// Record is one captured item.
type Record struct {
	Seq      uint64       `json:"seq"`
	Captured time.Time    `json:"captured"`
	Signal   model.Signal `json:"signal"`
	Service  string       `json:"service"`
	Name     string       `json:"name"`
	Type     string       `json:"type"`
	Error    bool         `json:"error"`
	TraceID  string       `json:"trace_id,omitempty"`
	// ExemplarTraceIDs are the traces a metric data point's exemplars
	// point to.
	ExemplarTraceIDs []string `json:"exemplar_trace_ids,omitempty"`
	// SampleRatio is the probability an item like this was kept (1 when
	// the capture does not sample probabilistically).
	SampleRatio float64 `json:"sample_ratio"`
	// maps are the resource, scope and item as JSON maps. They are made
	// at the first read, not when the item is captured: most captured
	// items are never read. Copies of the record share them.
	maps *recordMaps

	// Request is the export request the item came in, with what every
	// destination answered. Shared by all items of the request.
	Request *flow.Request `json:"-"`
	// requestJSON is used for records loaded from disk.
	requestJSON json.RawMessage
	// view keeps the original protobuf item for edit and resend; otlp is
	// its single-item OTLP/JSON request, used for records loaded from disk.
	view *model.View
	otlp json.RawMessage
}

// recordMaps are the JSON maps of a record, made once from its view.
type recordMaps struct {
	once                  sync.Once
	view                  *model.View
	resource, scope, item map[string]any
}

func (m *recordMaps) get() *recordMaps {
	m.once.Do(func() {
		if v := m.view; v != nil {
			m.resource, m.scope, m.item = model.AttrsToMap(v.Resource.GetAttributes()), v.ScopeMap(), v.Item()
		}
		m.view = nil
	})
	return m
}

// readyMaps are maps that need no view, such as the maps of a saved record.
func readyMaps(resource, scope, item map[string]any) *recordMaps {
	m := &recordMaps{resource: resource, scope: scope, item: item}
	m.once.Do(func() {})
	return m
}

var noMaps = readyMaps(nil, nil, nil)

func (r *Record) lazy() *recordMaps {
	if r.maps == nil {
		return noMaps
	}
	return r.maps.get()
}

// Resource returns the resource attributes as a JSON map.
func (r *Record) Resource() map[string]any { return r.lazy().resource }

// Scope returns the scope (name, version, attributes) as a JSON map.
func (r *Record) Scope() map[string]any { return r.lazy().scope }

// Item returns the item as a JSON map.
func (r *Record) Item() map[string]any { return r.lazy().item }

// OTLP returns the item as a single-item export request.
func (r *Record) OTLP() (proto.Message, error) {
	if r.view != nil {
		return model.BuildRequest(r.Signal, []*model.View{r.view}), nil
	}
	if len(r.otlp) == 0 {
		return nil, fmt.Errorf("item %d has no OTLP data", r.Seq)
	}
	m := model.NewRequest(r.Signal)
	return m, otlpjson.Unmarshal(r.otlp, m)
}

// BuildRequest groups records (of one signal) into one export request.
func BuildRequest(sig model.Signal, recs []*Record) (proto.Message, error) {
	var views []*model.View
	out := model.NewRequest(sig)
	for _, r := range recs {
		if r.Signal != sig {
			return nil, fmt.Errorf("item %d is %s, not %s", r.Seq, r.Signal, sig)
		}
		if r.view != nil {
			views = append(views, r.view)
			continue
		}
		m, err := r.OTLP()
		if err != nil {
			return nil, err
		}
		model.Merge(out, m)
	}
	model.Merge(out, model.BuildRequest(sig, views))
	return out, nil
}

// MarshalJSON adds the request (live or as saved).
func (r *Record) MarshalJSON() ([]byte, error) {
	type alias Record
	var req any
	if r.Request != nil {
		req = r.Request
	} else if len(r.requestJSON) > 0 {
		req = r.requestJSON
	}
	m := r.lazy()
	return json.Marshal(struct {
		*alias
		Resource map[string]any `json:"resource"`
		Scope    map[string]any `json:"scope"`
		Item     map[string]any `json:"item"`
		Request  any            `json:"request,omitempty"`
	}{(*alias)(r), m.resource, m.scope, m.item, req})
}

// savedRecord is a record with its OTLP data, for persistence.
type savedRecord struct {
	*Record
	OTLP json.RawMessage `json:"otlp,omitempty"`
}

func (r *Record) saved() savedRecord {
	sr := savedRecord{Record: r, OTLP: r.otlp}
	if m, err := r.OTLP(); err == nil {
		if b, err := otlpjson.Marshal(m); err == nil {
			sr.OTLP = b
		}
	}
	return sr
}

// UnmarshalJSON reads a record saved to disk.
func (r *Record) UnmarshalJSON(b []byte) error {
	type alias Record
	aux := struct {
		*alias
		Resource map[string]any  `json:"resource"`
		Scope    map[string]any  `json:"scope"`
		Item     map[string]any  `json:"item"`
		Request  json.RawMessage `json:"request"`
		OTLP     json.RawMessage `json:"otlp"`
	}{alias: (*alias)(r)}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	r.maps = readyMaps(aux.Resource, aux.Scope, aux.Item)
	r.requestJSON = aux.Request
	r.otlp = aux.OTLP
	return nil
}

// Status is the overall destination state of the record's request.
func (r *Record) Status() string {
	if r.Request != nil {
		return r.Request.Overall()
	}
	var s struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal(r.requestJSON, &s)
	return s.Status
}

// RequestID is the id of the export request the item came in (0 when not
// known). Ids start again at 1 when the proxy restarts.
func (r *Record) RequestID() uint64 {
	if r.Request != nil {
		return r.Request.ID
	}
	var s struct {
		ID uint64 `json:"id"`
	}
	_ = json.Unmarshal(r.requestJSON, &s)
	return s.ID
}

var seq atomic.Uint64

func newRecord(v *model.View, req *flow.Request) *Record {
	vc := *v
	r := &Record{
		view:     &vc,
		Seq:      seq.Add(1),
		Captured: time.Now(),
		Signal:   v.Signal,
		Service:  v.Service(),
		Name:     v.Name,
		Type:     v.Type,
		Error:    v.Error,
		Request:  req,
		maps:     &recordMaps{view: &vc},

		SampleRatio: 1,
	}
	if v.Signal == model.Metrics {
		r.ExemplarTraceIDs = v.ExemplarTraceIDs()
	} else {
		r.TraceID = v.TraceID()
	}
	if len(r.Name) > 300 {
		r.Name = r.Name[:300] + "…"
	}
	return r
}

// Session is a running capture.
type Session struct {
	spec    Spec
	filter  *Filter
	sampler *sampler
	created time.Time
	tail    bool

	mu      sync.Mutex
	ring    []*Record
	next    int
	size    int
	matched uint64
	stored  uint64
	skipped uint64 // matched but not kept (sampling, paused or full)
	// imported is set for a capture made from a bundle.
	imported *Imported
}

func newSession(spec Spec) (*Session, error) {
	if _, err := model.ParseSignal(string(spec.Signal)); err != nil {
		return nil, err
	}
	f, err := Compile(spec.Signal, spec.Match, spec.Any)
	if err != nil {
		return nil, err
	}
	if spec.Limits.MaxItems <= 0 {
		spec.Limits.MaxItems = defaultMaxItems
	}
	if spec.Limits.MaxItems > 1_000_000 {
		return nil, errors.New("limits.max_items must be at most 1000000")
	}
	sm, err := newSampler(spec.Signal, spec.Sampling)
	if err != nil && !errors.Is(err, errNoSampling) {
		return nil, err
	}
	if strings.TrimSpace(spec.Name) == "" {
		spec.Name = spec.ID
	}
	return &Session{
		spec: spec, filter: f, sampler: sm, created: time.Now(),
		ring: make([]*Record, spec.Limits.MaxItems),
	}, nil
}

// wants reports whether the session keeps this item. It counts matches.
func (s *Session) wants(v *model.View, reqID uint64) bool {
	if !s.filter.Match(v) {
		return false
	}
	s.mu.Lock()
	s.matched++
	full := s.size == len(s.ring)
	paused := s.spec.Paused || (full && s.spec.Limits.StopWhenFull)
	s.mu.Unlock()
	if paused || !s.sampler.keep(v, reqID) {
		s.mu.Lock()
		s.skipped++
		s.mu.Unlock()
		return false
	}
	return true
}

func (s *Session) add(r *Record) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ring[s.next] = r
	s.next = (s.next + 1) % len(s.ring)
	if s.size < len(s.ring) {
		s.size++
	}
	s.stored++
}

// Info is the JSON view of a session.
type Info struct {
	Spec
	Tail     bool      `json:"tail"`
	Created  time.Time `json:"created"`
	Buffered int       `json:"buffered"`
	Capacity int       `json:"capacity"`
	Matched  uint64    `json:"matched"`
	Stored   uint64    `json:"stored"`
	Skipped  uint64    `json:"skipped"`
	// KeptRatio is stored / matched since the capture started.
	KeptRatio float64 `json:"kept_ratio"`
	// Imported is set for a capture made from a bundle.
	Imported *Imported `json:"imported,omitempty"`
}

// Info returns the session's definition and counters.
func (s *Session) Info() Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	info := Info{
		Spec: s.spec, Tail: s.tail, Created: s.created, Buffered: s.size, Capacity: len(s.ring),
		Matched: s.matched, Stored: s.stored, Skipped: s.skipped, KeptRatio: 1, Imported: s.imported,
	}
	if s.matched > 0 {
		info.KeptRatio = float64(s.stored) / float64(s.matched)
	}
	return info
}

func (s *Session) setPaused(p bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.spec.Paused = p
}

func (s *Session) clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ring = make([]*Record, len(s.ring))
	s.next, s.size = 0, 0
}

// records returns the buffered records, newest first.
func (s *Session) records() []*Record {
	s.mu.Lock()
	out := make([]*Record, 0, s.size)
	s.mu.Unlock()
	s.each(func(r *Record) bool {
		out = append(out, r)
		return true
	})
	return out
}

// each calls fn for the buffered records, newest first, until fn returns
// false. It holds the lock: fn must be fast.
func (s *Session) each(fn func(*Record) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.size {
		if !fn(s.ring[(s.next-1-i+len(s.ring))%len(s.ring)]) {
			return
		}
	}
}

func (s *Session) load(recs []*Record) {
	// recs are newest first.
	for i := len(recs) - 1; i >= 0; i-- {
		s.add(recs[i])
	}
}

// InTrace reports whether the record belongs to the trace (hex id, any
// case): its trace id, or one of its exemplars'.
func (r *Record) InTrace(id string) bool {
	if strings.EqualFold(r.TraceID, id) {
		return true
	}
	for _, e := range r.ExemplarTraceIDs {
		if strings.EqualFold(e, id) {
			return true
		}
	}
	return false
}

// Query selects records from a session.
type Query struct {
	Before  uint64 // only records with seq < Before (0 = newest)
	Limit   int
	Text    string // case-insensitive substring over the record JSON
	TraceID string
	Status  string // request status: ok, error, pending, partial, none
	Errors  bool   // only items flagged as error
	// From and To limit the records by capture time (inclusive); zero is
	// no limit.
	From, To time.Time
}

// Page is a page of query results.
type Page struct {
	Items      []*Record `json:"items"`
	NextBefore uint64    `json:"next_before,omitempty"`
	Total      int       `json:"total"` // buffered records in the session
}

// maxPage is the most items that one Find returns.
const maxPage = 1000

// Find runs a query, newest first.
func (s *Session) Find(q Query) Page {
	if q.Limit <= 0 {
		q.Limit = 100
	}
	q.Limit = min(q.Limit, maxPage) // a larger limit gets the largest page, not the default
	text := strings.ToLower(strings.TrimSpace(q.Text))
	page := Page{Items: []*Record{}}
	visit := func(r *Record) bool {
		if !q.matches(r, text) {
			return true
		}
		if len(page.Items) == q.Limit {
			page.NextBefore = page.Items[len(page.Items)-1].Seq
			return false
		}
		page.Items = append(page.Items, r)
		return true
	}
	if text != "" {
		// The text search encodes each record: not under the lock.
		recs := s.records()
		page.Total = len(recs)
		for _, r := range recs {
			if !visit(r) {
				break
			}
		}
		return page
	}
	s.each(visit)
	page.Total = s.Info().Buffered
	return page
}

// Get returns one record by seq.
func (s *Session) Get(seq uint64) (found *Record) {
	s.each(func(r *Record) bool {
		if r.Seq == seq {
			found = r
		}
		return found == nil
	})
	return found
}

// MarshalJSON adds the OTLP data to the record's JSON (the embedded
// Record's MarshalJSON would otherwise hide it).
func (s savedRecord) MarshalJSON() ([]byte, error) {
	b, err := s.Record.MarshalJSON()
	if err != nil || len(s.OTLP) == 0 {
		return b, err
	}
	out := make([]byte, 0, len(b)+len(s.OTLP)+9)
	out = append(out, b[:len(b)-1]...)
	out = append(out, `,"otlp":`...)
	out = append(out, s.OTLP...)
	return append(out, '}'), nil
}

// matches reports whether r passes the query's filters; text is the
// lower-cased search text.
func (q Query) matches(r *Record, text string) bool {
	switch {
	case q.Before != 0 && r.Seq >= q.Before,
		q.TraceID != "" && !r.InTrace(q.TraceID),
		q.Errors && !r.Error,
		!q.From.IsZero() && r.Captured.Before(q.From),
		!q.To.IsZero() && r.Captured.After(q.To),
		q.Status != "" && r.Status() != q.Status:
		return false
	case text == "":
		return true
	}
	b, err := json.Marshal(r)
	return err == nil && strings.Contains(strings.ToLower(string(b)), text)
}
