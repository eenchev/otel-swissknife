package capture

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"weak"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// Record is one captured item.
type Record struct {
	Seq      uint64       `json:"seq"`
	Captured time.Time    `json:"captured"`
	Signal   model.Signal `json:"signal"`
	Service  string       `json:"service"`
	Name     string       `json:"name"`
	Type     string       `json:"type"`
	Error    bool         `json:"error"`
	// size is the size of the last encoding for the store (0: none yet).
	// Atomic: two saves can run at the same time.
	size    int32
	TraceID string `json:"trace_id,omitempty"`
	// ExemplarTraceIDs are the traces a metric data point's exemplars
	// point to.
	ExemplarTraceIDs []string `json:"exemplar_trace_ids,omitempty"`
	// EventID is the ingress event that the item came in, in the
	// distributed roles (docs/ingest.md): the same event processed two
	// times (after a lease takeover) gives items with the same EventID.
	EventID string `json:"event_id,omitempty"`
	// SampleRatio is the probability an item like this was kept (1 when
	// the capture does not sample probabilistically).
	SampleRatio float64 `json:"sample_ratio"`
	// maps are the resource, scope and item as JSON maps. They are made
	// at the first read, not when the item is captured: most captured
	// items are never read. Copies of the record share them.
	// nil for a loaded record with OTLP data (see loadedData.maps).
	maps *recordMaps

	// Request is the export request the item came in, with what every
	// destination answered. Shared by all items of the request.
	Request *flow.Request `json:"-"`
	// view keeps the original protobuf item for edit and resend.
	view *model.View
	// loaded is the request and the item of a record loaded from disk;
	// nil for a record captured by this process.
	loaded *loadedData
	// stored is the seq of the record in the store, when Main gave the
	// record another Seq (Manager.Refresh); else 0.
	stored uint64
	// origin is the process that captured the record: with the capture id
	// and Seq, it makes the record unique across instances. Records of
	// one partition share it.
	origin *storage.Identity
}

// loadedData is the stored request and the single-item OTLP/JSON request
// of a record loaded from disk. A pointer keeps the records that this
// process captures small.
type loadedData struct {
	request json.RawMessage
	otlp    json.RawMessage
	// pending is set when the stored request has no answer yet, and
	// delivery is the answer that came later (nil: none).
	pending  bool
	delivery atomic.Pointer[flow.Delivery]
	// maps are the maps made from otlp at the last read. The garbage
	// collector can remove them: they need many times the memory of otlp,
	// and Main keeps all items of the cluster.
	mu   sync.Mutex
	maps weak.Pointer[recordMaps]
}

func (r *Record) requestJSON() json.RawMessage {
	if r.loaded == nil {
		return nil
	}
	return r.loaded.request
}

func (r *Record) otlpJSON() json.RawMessage {
	if r.loaded == nil {
		return nil
	}
	return r.loaded.otlp
}

// Origin is the identity of the process that captured the record; nil
// for a record that was never in a manager.
func (r *Record) Origin() *storage.Identity { return r.origin }

// recordMaps are the JSON maps of a record, made once from its view.
type recordMaps struct {
	once                  sync.Once
	view                  *model.View
	resource, scope, item map[string]any
	// text is the search text of the item (searchText), made once.
	textOnce sync.Once
	text     string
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

// readyMaps are maps that need no view.
func readyMaps(resource, scope, item map[string]any) *recordMaps {
	m := &recordMaps{resource: resource, scope: scope, item: item}
	m.once.Do(func() {})
	return m
}

var noMaps = readyMaps(nil, nil, nil)

func (r *Record) lazy() *recordMaps {
	if r.maps != nil {
		return r.maps.get()
	}
	if len(r.otlpJSON()) == 0 {
		return noMaps
	}
	r.loaded.mu.Lock()
	defer r.loaded.mu.Unlock()
	m := r.loaded.maps.Value()
	if m == nil {
		m = r.decodeMaps()
		r.loaded.maps = weak.Make(m)
	}
	return m
}

// decodeMaps makes the maps of a loaded record from its OTLP data.
func (r *Record) decodeMaps() *recordMaps {
	vs, err := r.views()
	if err != nil || len(vs) == 0 {
		return readyMaps(nil, nil, map[string]any{"error": fmt.Sprintf("the stored OTLP data does not decode: %v", err)})
	}
	return (&recordMaps{view: vs[0]}).get()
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
	if len(r.otlpJSON()) == 0 {
		return nil, fmt.Errorf("item %d has no OTLP data", r.Seq)
	}
	m := model.NewRequest(r.Signal)
	return m, otlpjson.Unmarshal(r.otlpJSON(), m)
}

// BuildRequest groups records (of one signal) into one export request, in
// their order. Items with equal resources and scopes share one group, so
// the answer is the same for items in memory and for items from the
// storage.
func BuildRequest(sig model.Signal, recs []*Record) (proto.Message, error) {
	views := make([]*model.View, 0, len(recs))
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
		model.Walk(m, func(v *model.View) { views = append(views, v) })
	}
	return model.BuildRequest(sig, model.Unify(views)), nil
}

// MarshalJSON adds the request (live or as saved) and the origin.
func (r *Record) MarshalJSON() ([]byte, error) { return r.marshal(r.origin, r.content()) }

// content is the item as readable JSON.
type content struct {
	Resource map[string]any `json:"resource"`
	Scope    map[string]any `json:"scope"`
	Item     map[string]any `json:"item"`
}

func (r *Record) content() *content {
	m := r.lazy()
	return &content{Resource: m.resource, Scope: m.scope, Item: m.item}
}

// marshal encodes the record; origin nil leaves out the origin (the
// partition of a stored record has it), and c nil the content.
func (r *Record) marshal(origin *storage.Identity, c *content) ([]byte, error) {
	type alias Record
	var req any
	if r.Request != nil {
		req = r.Request
	} else {
		req = r.loadedRequest()
	}
	return json.Marshal(struct {
		*alias
		StoredBy *StoredBy `json:"stored_by,omitempty"`
		*content
		Request any `json:"request,omitempty"`
	}{(*alias)(r), storedByOf(origin, r.key().seq), c, req})
}

// StoredBy is the process that stored an item: in a distributed setup,
// the analyzer. The ingestor that received the item is in
// request.source.
type StoredBy struct {
	Tenant   string `json:"tenant_id"`
	Instance string `json:"instance_id"`
	Boot     string `json:"boot_id"`
	// Seq is the seq of the item in the store. On Main, the seq of the
	// item is another number: the analyzers count on their own.
	Seq uint64 `json:"seq"`
}

// storedKey tells the records of all partitions apart: each writer counts
// its records on its own.
type storedKey struct {
	part storage.Part
	seq  uint64
}

func (r *Record) key() storedKey {
	k := storedKey{seq: r.Seq}
	if r.stored != 0 {
		k.seq = r.stored
	}
	if r.origin != nil {
		k.part = r.origin.Part
	}
	return k
}

func storedByOf(id *storage.Identity, seq uint64) *StoredBy {
	if id == nil {
		return nil
	}
	return &StoredBy{Tenant: id.Tenant, Instance: id.Ingestor, Boot: id.Boot, Seq: seq}
}

// savedRecord is a record with its OTLP data, for persistence.
type savedRecord struct {
	*Record
	OTLP json.RawMessage `json:"otlp,omitempty"`
}

// Encode is the record as the store keeps it: without the content, which
// UnmarshalJSON makes again from the OTLP data.
func (r *Record) Encode() (json.RawMessage, error) {
	s := r.saved()
	if len(s.OTLP) == 0 {
		return s.MarshalJSON()
	}
	return s.encode(nil)
}

func (r *Record) saved() savedRecord {
	sr := savedRecord{Record: r, OTLP: r.otlpJSON()}
	if m, err := r.OTLP(); err == nil {
		if b, err := otlpjson.Marshal(m); err == nil {
			sr.OTLP = b
		}
	}
	return sr
}

// UnmarshalJSON reads a record saved to disk. It does not decode the maps of
// the item: they need many times the memory of the OTLP data, and most
// loaded items are never read.
func (r *Record) UnmarshalJSON(b []byte) error {
	type alias Record
	aux := struct {
		*alias
		Request json.RawMessage `json:"request"`
		OTLP    json.RawMessage `json:"otlp"`
	}{alias: (*alias)(r)}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	r.maps = nil
	if len(aux.OTLP) == 0 {
		var m struct {
			Resource map[string]any `json:"resource"`
			Scope    map[string]any `json:"scope"`
			Item     map[string]any `json:"item"`
		}
		if err := json.Unmarshal(b, &m); err != nil {
			return err
		}
		r.maps = readyMaps(m.Resource, m.Scope, m.Item)
	}
	if len(aux.Request) > 0 || len(aux.OTLP) > 0 {
		r.loaded = &loadedData{request: aux.Request, otlp: aux.OTLP}
	}
	return nil
}

// Status is the overall destination state of the record's request.
func (r *Record) Status() string {
	if r.Request != nil {
		return r.Request.Overall()
	}
	if r.loaded != nil {
		if d := r.loaded.delivery.Load(); d == unknown {
			return flow.StateUnknown
		} else if d != nil {
			return d.Overall()
		}
	}
	var s struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal(r.requestJSON(), &s)
	return s.Status
}

// RequestKey identifies the export request the item came in ("" when not
// known). The ids start again at 1 when a proxy restarts, and each ingestor
// has its own: the key also has the receive time.
func (r *Record) RequestKey() string {
	var s struct {
		ID       uint64    `json:"id"`
		Received time.Time `json:"received"`
	}
	if r.Request != nil {
		s.ID, s.Received = r.Request.ID, r.Request.Received
	} else {
		_ = json.Unmarshal(r.requestJSON(), &s)
	}
	if s.ID == 0 {
		return ""
	}
	return requestKey(s.ID, s.Received)
}

func requestKey(id uint64, received time.Time) string {
	return fmt.Sprintf("%d/%d", id, received.UnixNano())
}

func newRecord(seq uint64, v *model.View, req *flow.Request) *Record {
	vc := *v
	r := &Record{
		view:     &vc,
		Seq:      seq,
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
	if req != nil && req.Source != nil {
		r.EventID = req.Source.EventID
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

// Session runs one definition on this instance. It holds the runtime
// state only: the ring buffer of records, the counters, the sampler state
// and the times. Two sessions of the same definition share nothing.
type Session struct {
	// cur is the definition the session runs, with its filter and sampler.
	// apply swaps it; the hot path reads it without a lock.
	cur  atomic.Pointer[compiled]
	tail bool

	mu      sync.Mutex
	created time.Time
	ring    []*Record
	next    int
	size    int
	matched uint64
	stored  uint64
	skipped uint64 // matched but not kept (sampling, paused or full)
	// imported is set for a capture made from a bundle.
	imported *Imported
	// bundle is set when an imported capture was resumed, and then also
	// gets new items: the counters that came with the bundle.
	bundle *Counts
	// viewSeq is the last seq that Refresh gave.
	viewSeq uint64
	// updates are the deliveries of saved items, the oldest first. The
	// saves write them.
	updates []*update
	// unanswered are the requests, received by this process, that had no
	// final answer at the last save.
	unanswered []*flow.Request
	// storedUpdates are the updates that the last Refresh found.
	storedUpdates map[storedKey]*update
}

func newSession(d Definition) (*Session, error) {
	c, err := compile(d)
	if err != nil {
		return nil, err
	}
	s := &Session{created: time.Now(), ring: make([]*Record, c.def.Limits.MaxItems)}
	s.cur.Store(c)
	return s, nil
}

// def is the definition the session runs. Do not change it.
func (s *Session) def() *Definition { return &s.cur.Load().def }

// Definition returns a copy of the definition the session runs.
func (s *Session) Definition() Definition { return s.def().Clone() }

// apply runs a new version of the definition, of the same signal. The
// items and counters stay; a new size keeps the newest items.
func (s *Session) apply(d Definition) error {
	c, err := compile(d)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.def.Signal != s.def().Signal {
		return fmt.Errorf("capture %s is %s, not %s", c.def.ID, s.def().Signal, c.def.Signal)
	}
	if n := c.def.Limits.MaxItems; n != len(s.ring) {
		recs := s.recordsLocked()
		s.ring, s.next, s.size = make([]*Record, n), 0, 0
		for i := len(recs) - 1; i >= 0; i-- {
			s.put(recs[i])
		}
	}
	if c.def.Cleared.After(s.def().Cleared) {
		s.keepLocked(func(r *Record) bool { return !r.Captured.Before(c.def.Cleared) })
	}
	if s.imported != nil && s.bundle == nil && !c.def.Paused {
		s.bundle = &Counts{Created: s.created, Matched: s.matched, Stored: s.stored, Skipped: s.skipped}
	}
	s.cur.Store(c)
	return nil
}

// keepLocked drops the records that keep refuses. Call with s.mu held.
func (s *Session) keepLocked(keep func(*Record) bool) {
	recs := s.recordsLocked()
	s.clearLocked()
	for i := len(recs) - 1; i >= 0; i-- {
		if keep(recs[i]) {
			s.put(recs[i])
		}
	}
}

// wants reports whether the session keeps this item. It counts matches.
func (s *Session) wants(c *compiled, v *model.View, reqID uint64) bool {
	if !c.filter.Match(v) {
		return false
	}
	s.mu.Lock()
	s.matched++
	full := s.size == len(s.ring)
	paused := c.def.Paused || (full && c.def.Limits.StopWhenFull)
	s.mu.Unlock()
	if paused || !c.sampler.keep(v, reqID) {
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
	s.put(r)
	s.stored++
}

// put adds r to the ring. Call with s.mu held.
func (s *Session) put(r *Record) {
	s.ring[s.next] = r
	// Items of parallel requests can come a little out of seq order. Move
	// the new one back to its place, so the ring stays in seq order and a
	// seq is found with a binary search.
	for i, n := s.next, min(s.size, len(s.ring)-1); n > 0; n-- {
		prev := (i - 1 + len(s.ring)) % len(s.ring)
		if s.ring[prev].Seq < s.ring[i].Seq {
			break
		}
		s.ring[prev], s.ring[i] = s.ring[i], s.ring[prev]
		i = prev
	}
	s.next = (s.next + 1) % len(s.ring)
	if s.size < len(s.ring) {
		s.size++
	}
}

// Info is the JSON view of a session: its definition and counters.
type Info struct {
	Definition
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
	// Newest is the capture time of the newest item in the buffer.
	Newest time.Time `json:"newest,omitzero"`
}

// Info returns the session's definition and counters.
func (s *Session) Info() Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	info := Info{
		Definition: s.Definition(), Tail: s.tail, Created: s.created, Buffered: s.size, Capacity: len(s.ring),
		Matched: s.matched, Stored: s.stored, Skipped: s.skipped, KeptRatio: 1, Imported: s.imported,
	}
	if s.size > 0 {
		info.Newest = s.at(0).Captured
	}
	if s.matched > 0 {
		info.KeptRatio = float64(s.stored) / float64(s.matched)
	}
	return info
}

// Counts returns the counters, as a bundle or the store keeps them.
func (s *Session) Counts() Counts {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Counts{Created: s.created, Matched: s.matched, Stored: s.stored, Skipped: s.skipped}
}

// restore puts back the records (newest first), the counters and the
// import source of a saved or imported capture.
func (s *Session) restore(recs []*Record, c Counts, imported *Imported) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.restoreLocked(recs, c, imported)
}

func (s *Session) restoreLocked(recs []*Record, c Counts, imported *Imported) {
	for i := len(recs) - 1; i >= 0; i-- {
		s.put(recs[i])
	}
	s.matched, s.stored, s.skipped = c.Matched, c.Stored, c.Skipped
	if !c.Created.IsZero() {
		s.created = c.Created
	}
	s.imported = imported
}

func (s *Session) clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clearLocked()
}

func (s *Session) clearLocked() {
	s.ring = make([]*Record, len(s.ring))
	s.next, s.size = 0, 0
}

// expire drops the records captured before t, the oldest first, and
// returns how many. An imported capture keeps its records: they come from
// a bundle with their old capture times.
func (s *Session) expire(t time.Time) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.imported != nil {
		return 0
	}
	n := 0
	for s.size > 0 {
		i := (s.next - s.size + len(s.ring)) % len(s.ring)
		if !s.ring[i].Captured.Before(t) {
			break
		}
		s.ring[i] = nil
		s.size--
		n++
	}
	return n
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

// MarshalJSON adds the OTLP data to the record's JSON (the embedded
// Record's MarshalJSON would otherwise hide it).
func (s savedRecord) MarshalJSON() ([]byte, error) { return s.encode(s.content()) }

func (s savedRecord) encode(c *content) ([]byte, error) {
	b, err := s.marshal(nil, c)
	if err != nil || len(s.OTLP) == 0 {
		return b, err
	}
	out := make([]byte, 0, len(b)+len(s.OTLP)+9)
	out = append(out, b[:len(b)-1]...)
	out = append(out, `,"otlp":`...)
	out = append(out, s.OTLP...)
	return append(out, '}'), nil
}
