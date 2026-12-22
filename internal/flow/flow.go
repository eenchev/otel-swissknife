// Package flow tracks each received export request through the
// troubleshooter: when it arrived, from whom, how big it was, and what each
// destination answered. Captured items keep a pointer to their request, so
// one bulk export with thousands of items is updated once when a backend
// responds and every captured item sees the new state.
package flow

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// Destination states.
const (
	StatePending = "pending"
	StateOK      = "ok"
	StatePartial = "partial" // backend accepted the request but rejected some items
	StateError   = "error"
	StateDropped = "dropped" // queue full, never sent
	// StateNone and StateUnknown are states of a whole request: it had no
	// destination, or the ingestor that forwarded it did not tell its
	// results.
	StateNone    = "none"
	StateUnknown = "unknown"
)

// Result is what one destination did with a request.
type Result struct {
	State     string    `json:"state"`
	Error     string    `json:"error,omitempty"`
	Code      string    `json:"code,omitempty"` // gRPC code or HTTP status
	Rejected  int64     `json:"rejected,omitempty"`
	Attempts  int       `json:"attempts,omitempty"`
	LatencyMs float64   `json:"latency_ms,omitempty"`
	At        time.Time `json:"at,omitempty"`
	// Batch is the batch this request went in, when the destination
	// batches. The other fields are then the backend's answer to the
	// whole batch.
	Batch *Batch `json:"batch,omitempty"`
}

// Batch describes one batch: several requests sent to a destination as
// one request.
type Batch struct {
	ID       uint64 `json:"id"`
	Requests int    `json:"requests"`
	Items    int    `json:"items"`
	Bytes    int    `json:"bytes"`
}

// Request describes one export request.
type Request struct {
	ID        uint64       `json:"id"`
	Signal    model.Signal `json:"signal"`
	Received  time.Time    `json:"received"`
	Transport string       `json:"transport"` // grpc, http/protobuf, http/json
	Peer      string       `json:"peer,omitempty"`
	UserAgent string       `json:"user_agent,omitempty"`
	Bytes     int          `json:"bytes"`
	Items     int          `json:"items"`
	// Forwarded is how many items the transform and filter chain left
	// to forward; nil when no chain step ran.
	Forwarded *int `json:"forwarded_items,omitempty"`
	// Headers are the inbound HTTP headers or gRPC metadata, with secret
	// values redacted.
	Headers map[string]string `json:"headers,omitempty"`
	// Source is the provenance of a request that came through the
	// distributed ingestion boundary (docs/ingest.md): the ingestor that
	// received it, which can be another process than this one. nil in the
	// standalone role.
	Source *Source `json:"source,omitempty"`

	mu      sync.Mutex
	results map[string]*Result
	order   []string
	// settled runs once, when no destination is pending (see OnSettled).
	settled func()
	// awaiting is set for a request that another process forwards, until
	// its Delivery arrives (see Await).
	awaiting bool
}

// Source is where an ingestion event came from. It stays with the event
// and with each item captured from it, also when another process (a
// worker) stores the item.
type Source struct {
	EventID   string `json:"event_id"`
	Tenant    string `json:"tenant_id"`
	Ingestor  string `json:"ingestor_id"`
	Boot      string `json:"boot_id"`
	RequestID string `json:"request_id,omitempty"`
	Protocol  string `json:"protocol"`
	Transport string `json:"transport"`
	Encoding  string `json:"encoding"`
	// Partition is the archive partition of the event. Only the ingestor
	// that wrote the event knows it.
	Partition int `json:"-"`
	// Requests is how many requests share the event (one Arrow batch); 0
	// means one. Only the ingestor sets it.
	Requests int `json:"-"`

	// sum is the delivery of the requests of the event that ended, and
	// items their items (Request.Delivery).
	mu           sync.Mutex
	sum          *Delivery
	items, ended int
}

var nextID atomic.Uint64

// NewRequest creates a request record with a unique id.
func NewRequest(sig model.Signal, transport, peer, ua string, size, items int) *Request {
	return &Request{
		ID:        nextID.Add(1),
		Signal:    sig,
		Received:  time.Now(),
		Transport: transport,
		Peer:      peer,
		UserAgent: ua,
		Bytes:     size,
		Items:     items,
		results:   map[string]*Result{},
	}
}

// Set records the result of one destination.
func (r *Request) Set(dest string, res Result) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.setLocked(dest, res)
	fn := r.takeSettledLocked()
	r.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (r *Request) setLocked(dest string, res Result) {
	if _, ok := r.results[dest]; !ok {
		r.order = append(r.order, dest)
	}
	r.results[dest] = &res
}

// OnSettled calls fn once, when every destination has its final result: at
// once when that is so now. Call it after the request went to all its
// destinations. fn must not block: the destinations call it.
func (r *Request) OnSettled(fn func()) {
	r.mu.Lock()
	r.settled = fn
	fn = r.takeSettledLocked()
	r.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// takeSettledLocked returns the function of OnSettled when it is time to
// call it, else nil.
func (r *Request) takeSettledLocked() func() {
	if r.settled == nil {
		return nil
	}
	for _, res := range r.results {
		if res.State == StatePending {
			return nil
		}
	}
	fn := r.settled
	r.settled = nil
	return fn
}

// DestResult is a Result with the destination name, for JSON.
type DestResult struct {
	Destination string `json:"destination"`
	Result
}

// Pending reports whether a destination did not give its final answer yet.
func (r *Request) Pending() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, res := range r.results {
		if res.State == StatePending {
			return true
		}
	}
	return false
}

// Results returns the destination results in the order they were added.
func (r *Request) Results() []DestResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.resultsLocked()
}

func (r *Request) resultsLocked() []DestResult {
	out := make([]DestResult, 0, len(r.order))
	for _, d := range r.order {
		out = append(out, DestResult{Destination: d, Result: *r.results[d]})
	}
	return out
}

// Overall summarises the destination states: pending while any is pending,
// error if any failed, otherwise ok. "none" when there are no destinations.
func (r *Request) Overall() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.awaiting {
		return StatePending
	}
	return overall(r.resultsLocked())
}

// RequestView is a request record as the API shows it.
type RequestView struct {
	ID        uint64            `json:"id"`
	Signal    model.Signal      `json:"signal"`
	Received  time.Time         `json:"received"`
	Transport string            `json:"transport"`
	Peer      string            `json:"peer,omitempty"`
	UserAgent string            `json:"user_agent,omitempty"`
	Bytes     int               `json:"bytes"`
	Items     int               `json:"items"`
	Forwarded *int              `json:"forwarded_items,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	Status    string            `json:"status"`
	Results   []DestResult      `json:"destinations"`
	// Source is the provenance of a request of the distributed ingestion.
	Source *Source `json:"source,omitempty"`
}

// View is the record as the API shows it, with its destination results.
func (r *Request) View() RequestView {
	r.mu.Lock()
	fwd := r.Forwarded // Deliver changes it
	r.mu.Unlock()
	return RequestView{
		r.ID, r.Signal, r.Received, r.Transport, r.Peer, r.UserAgent,
		r.Bytes, r.Items, fwd, r.Headers, r.Overall(), r.Results(), r.Source,
	}
}

// MarshalJSON includes the destination results.
func (r *Request) MarshalJSON() ([]byte, error) {
	return json.Marshal(r.View())
}

// secretHeaders are shown as "<redacted>" in the UI, with each header
// whose name has one of secretParts, and each value that looks like a
// credential (secretValue).
var secretHeaders = map[string]bool{
	"authorization": true, "proxy-authorization": true, "cookie": true, "set-cookie": true,
	"x-honeycomb-team": true, "x-sf-token": true,
}

var secretParts = []string{
	"token", "secret", "key", "auth", "pass", "session", "credential", "signature", "dsn", "api",
	"bearer", "jwt", "license", "private",
}

// plainHeaders are never secret: their values stay, even when they look
// like a credential (a trace id is long and random).
var plainHeaders = map[string]bool{
	":authority": true, "host": true, "user-agent": true, "content-type": true, "content-encoding": true,
	"content-length": true, "accept": true, "accept-encoding": true, "grpc-accept-encoding": true,
	"grpc-encoding": true, "grpc-timeout": true, "te": true, "traceparent": true, "tracestate": true,
}

func secretHeader(lk string) bool {
	if secretHeaders[lk] {
		return true
	}
	for _, p := range secretParts {
		if strings.Contains(lk, p) {
			return true
		}
	}
	return false
}

// credentialValue matches a scheme with a token (Bearer abc) or a URL with
// a user name (https://key@host); randomToken matches a long word that can
// be a key.
var (
	credentialValue = regexp.MustCompile(`(?i)^(bearer|basic|token|apikey|api-key)\s+\S|://[^/@\s]+@`)
	randomToken     = regexp.MustCompile(`^[A-Za-z0-9+/=_.~-]{20,}$`)
)

// secretValue tells that v looks like a credential. A long token is one
// only when it has both letters and digits: a long word is not random.
func secretValue(v string) bool {
	if credentialValue.MatchString(v) {
		return true
	}
	return randomToken.MatchString(v) && strings.ContainsAny(v, "0123456789") &&
		strings.ContainsFunc(v, unicode.IsLetter)
}

// RedactedValue stands for the value of a secret header.
const RedactedValue = "<redacted>"

// Redact returns a copy of headers with secret values hidden. Keys are
// lower-cased; multiple values are joined with ", ".
func Redact(h map[string][]string) map[string]string {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]string, len(h))
	for k, vs := range h {
		lk := strings.ToLower(k)
		v := strings.Join(vs, ", ")
		if !plainHeaders[lk] && (secretHeader(lk) || slices.ContainsFunc(vs, secretValue)) {
			out[lk] = RedactedValue
			continue
		}
		out[lk] = v
	}
	return out
}

// Log keeps the most recent requests of one signal.
type Log struct {
	mu   sync.Mutex
	ring []*Request
	next int
	full bool
}

// NewLog creates a log holding up to size requests.
func NewLog(size int) *Log {
	if size <= 0 {
		size = 500
	}
	return &Log{ring: make([]*Request, size)}
}

// Add appends a request.
func (l *Log) Add(r *Request) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ring[l.next] = r
	l.next = (l.next + 1) % len(l.ring)
	if l.next == 0 {
		l.full = true
	}
}

// Recent returns up to limit requests, newest first.
func (l *Log) Recent(limit int) []*Request {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := l.next
	if l.full {
		n = len(l.ring)
	}
	if limit <= 0 || limit > n {
		limit = n
	}
	out := make([]*Request, 0, limit)
	for i := range limit {
		idx := (l.next - 1 - i + len(l.ring)) % len(l.ring)
		out = append(out, l.ring[idx])
	}
	return out
}

// Clear empties the log.
func (l *Log) Clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ring = make([]*Request, len(l.ring))
	l.next, l.full = 0, false
}
