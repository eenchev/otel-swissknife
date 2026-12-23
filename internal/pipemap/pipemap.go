// Package pipemap keeps a live map of the data flows through the proxy:
// which service sends which signal, through which sender (the peer and its
// user agent, for example a Collector), to which receiver. It keeps one
// flow per signal, service, sender and receiver.
package pipemap

import (
	"cmp"
	"net"
	"strings"
	"sync"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"

	"github.com/eenchev/otel-swissknife/internal/findings"
	"github.com/eenchev/otel-swissknife/internal/model"
)

const maxFlows = 1000 // flows kept

// Active is how long a flow stays active after its last item.
const Active = time.Minute

// Flow is one path of data into the proxy.
type Flow struct {
	Signal    model.Signal `json:"signal"`
	Service   string       `json:"service"`
	Namespace string       `json:"namespace,omitempty"` // service.namespace
	SDK       string       `json:"sdk,omitempty"`       // telemetry.sdk.language
	// Agent is the first token of the user agent, such as
	// OTel-OTLP-Exporter-Go/1.28.0 or OpenTelemetry Collector Contrib/0.110.0.
	Agent     string    `json:"agent,omitempty"`
	Peer      string    `json:"peer,omitempty"` // the host of the sender
	Transport string    `json:"transport"`      // the receiver
	Items     uint64    `json:"items"`
	Requests  uint64    `json:"requests"`
	Rate      float64   `json:"rate"` // items per second, over the last 30 to 60 s
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	Active    bool      `json:"active"`
	// NotForwarded marks a flow that the proxy counts, but does not send
	// to the destinations: the own telemetry of an otel-swissknife.
	NotForwarded bool `json:"not_forwarded,omitempty"`

	bucket    int64  // the 30 s bucket of cur
	cur, prev uint64 // items in the bucket and in the bucket before
}

const bucketSec = 30

// add counts n items at t.
func (f *Flow) add(n uint64, t time.Time) {
	b := t.Unix() / bucketSec
	if b < f.bucket { // the requests can come out of order
		if b == f.bucket-1 {
			f.prev += n
		}
		return
	}
	if b != f.bucket {
		f.prev = 0
		if b == f.bucket+1 {
			f.prev = f.cur
		}
		f.cur, f.bucket = 0, b
	}
	f.cur += n
}

// rate is items per second over the current and the last bucket.
func (f *Flow) rate(now time.Time) float64 {
	secs := float64(bucketSec + now.Unix()%bucketSec)
	switch now.Unix()/bucketSec - f.bucket {
	case 0:
		return float64(f.prev+f.cur) / secs
	case 1:
		return float64(f.cur) / secs
	}
	return 0
}

// Report lists the flows, the most items first.
type Report struct {
	Flows    []Flow `json:"flows"`
	Overflow uint64 `json:"overflow"` // items of flows not listed
	// ResetAt is set on Main after a reset: the flows last seen before it
	// are hidden.
	ResetAt *time.Time `json:"reset_at,omitempty"`
}

// Map keeps the flows.
type Map struct {
	mu    sync.Mutex
	flows findings.Table[key, Flow]
	steps steps
}

type key struct {
	signal                                          model.Signal
	service, namespace, sdk, agent, peer, transport string
	notForwarded                                    bool
}

// New returns an empty map.
func New() *Map {
	return &Map{flows: findings.New[key, Flow](maxFlows), steps: steps{rows: map[stepKey]Step{}}}
}

// Request is the receive data of one request.
type Request struct {
	Signal    model.Signal
	Transport string
	Peer      string // host:port
	UserAgent string
	Received  time.Time
	// NotForwarded: the request does not go to the destinations.
	NotForwarded bool
}

// Session collects the items of one request. It is not safe for
// concurrent use; Done records them under one lock.
type Session struct {
	m     *Map
	req   Request
	base  key
	res   *resourcepb.Resource
	rSet  bool
	rKey  key
	count map[key]uint64
}

// Begin starts a request.
func (m *Map) Begin(r Request) *Session {
	return &Session{m: m, req: r, base: key{
		signal: r.Signal, agent: agent(r.UserAgent), peer: host(r.Peer), transport: r.Transport,
		notForwarded: r.NotForwarded,
	}, count: map[key]uint64{}}
}

// agent is the first product of a user agent. A product name can have
// spaces ("OpenTelemetry Collector Contrib/0.110.0"), so it ends at the
// first space after a slash.
func agent(ua string) string {
	if i := strings.IndexByte(ua, '/'); i >= 0 {
		if j := strings.IndexAny(ua[i:], " ("); j >= 0 {
			return ua[:i+j]
		}
	}
	return ua
}

func host(peer string) string {
	if h, _, err := net.SplitHostPort(peer); err == nil {
		return h
	}
	return peer
}

// Item adds one item of the request.
func (s *Session) Item(v *model.View) {
	if !s.rSet || s.res != v.Resource {
		k := s.base
		attrs := v.Resource.GetAttributes()
		// Copies: the map keeps the key.
		k.service = strings.Clone(v.Service())
		k.namespace = strings.Clone(attr(attrs, "service.namespace"))
		k.sdk = strings.Clone(attr(attrs, "telemetry.sdk.language"))
		s.res, s.rSet, s.rKey = v.Resource, true, k
	}
	s.count[s.rKey]++
}

func attr(kvs []*commonpb.KeyValue, k string) string {
	if v, ok := model.LookupAttr(kvs, k); ok {
		return model.AnyToString(v)
	}
	return ""
}

// Done records the items of the request.
func (s *Session) Done() {
	if len(s.count) == 0 {
		return
	}
	m := s.m
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, n := range s.count {
		f := m.flows.Row(k, n, func() *Flow {
			return &Flow{
				Signal: k.signal, Service: k.service, Namespace: k.namespace, SDK: k.sdk,
				Agent: k.agent, Peer: k.peer, Transport: k.transport, FirstSeen: s.req.Received,
				NotForwarded: k.notForwarded,
			}
		})
		if f == nil {
			continue
		}
		f.Items += n
		f.add(n, s.req.Received)
		f.Requests++
		if s.req.Received.After(f.LastSeen) {
			f.LastSeen = s.req.Received
		}
	}
}

// Report returns the flows of one signal, or of all when sig is "".
func (m *Map) Report(sig model.Signal, now time.Time) Report {
	m.mu.Lock()
	defer m.mu.Unlock()
	flows := m.flows.Rows(func(f *Flow) bool { return sig == "" || f.Signal == sig },
		func(f Flow) Flow {
			f.Active = now.Sub(f.LastSeen) < Active
			f.Rate = f.rate(now)
			return f
		},
		func(a, b Flow) int {
			return cmp.Or(cmp.Compare(b.Items, a.Items), cmp.Compare(a.Service, b.Service),
				cmp.Compare(a.Signal, b.Signal), cmp.Compare(a.Transport, b.Transport))
		})
	return Report{Flows: flows, Overflow: m.flows.Overflow()}
}

// Services counts the services of the flows that sent items of sig in the
// last minute.
func Services(flows []Flow, sig model.Signal, now time.Time) int {
	seen := map[string]bool{}
	for i := range flows {
		if f := &flows[i]; f.Signal == sig && now.Sub(f.LastSeen) < Active {
			seen[f.Namespace+"/"+f.Service] = true
		}
	}
	return len(seen)
}

// Reset forgets the flows and the step counts of sig, or all of them when
// sig is "".
func (m *Map) Reset(sig model.Signal) {
	m.steps.reset(sig)
	m.mu.Lock()
	defer m.mu.Unlock()
	if sig != "" {
		m.flows.Remove(func(f *Flow) bool { return f.Signal == sig })
		return
	}
	m.flows.Reset()
}
