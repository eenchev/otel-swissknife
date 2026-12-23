// Package pii finds personal data and secrets in the data that passes:
// e-mail addresses, card numbers, tokens, keys such as password with a
// value. It keeps one row per signal, place, key and kind, and makes the
// OTTL step that redacts a row's values (redact.go).
package pii

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"

	"github.com/eenchev/otel-swissknife/internal/findings"
	"github.com/eenchev/otel-swissknife/internal/model"
)

const (
	maxFindings = 500  // rows kept for each signal
	maxScanLen  = 4096 // longer values are scanned in their first bytes only
)

// Places of a value.
const (
	WhereResource  = "resource"
	WhereSpan      = "span"
	WhereDataPoint = "data point"
	WhereLog       = "log"
	WhereLogBody   = "log body"
	WhereProfile   = "profile"
)

// Finding is one row: a kind of data found in one key.
type Finding struct {
	Signal model.Signal `json:"signal"`
	Kind   string       `json:"kind"`
	Level  string       `json:"level"`
	Where  string       `json:"where"`
	Key    string       `json:"key"` // empty for the log body
	// Example is the last value found, masked.
	Example   string    `json:"example"`
	Services  []string  `json:"services"`
	Count     uint64    `json:"count"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
}

// Report lists the findings of one signal or of all, most frequent first.
type Report struct {
	Findings []Finding `json:"findings"`
	Scanned  uint64    `json:"scanned"` // items
	Overflow uint64    `json:"overflow"`
	// ResetAt is the logical reset of Main: it hides the rows last seen
	// before it. The counts of a row seen again stay whole.
	ResetAt *time.Time `json:"reset_at,omitempty"`
}

// Scanner keeps the findings of one signal.
type Scanner struct {
	mu      sync.Mutex
	rows    findings.Table[string, Finding]
	scanned map[model.Signal]uint64
	totals  map[model.Signal]map[string]uint64 // per signal and kind; Reset keeps them
}

// New returns an empty scanner.
func New() *Scanner {
	return &Scanner{
		rows: findings.New[string, Finding](maxFindings), scanned: map[model.Signal]uint64{},
		totals: map[model.Signal]map[string]uint64{},
	}
}

// Session scans the items of one request. Not safe for concurrent use.
type Session struct {
	s       *Scanner
	sig     model.Signal
	lastRes *resourcepb.Resource
	items   uint64
	// secret has the result of secretKey: the items of a request have the
	// same few keys.
	secret map[string]bool
}

// Begin starts one request.
func (s *Scanner) Begin() *Session { return &Session{s: s, secret: map[string]bool{}} }

// Done adds the item count.
func (ss *Session) Done() {
	ss.s.mu.Lock()
	ss.s.scanned[ss.sig] += ss.items
	ss.s.mu.Unlock()
}

// Item scans one item; each resource once per request.
func (ss *Session) Item(v *model.View) {
	ss.items++
	ss.sig = v.Signal
	if v.Resource != ss.lastRes || ss.items == 1 {
		ss.lastRes = v.Resource
		ss.attrs(v, WhereResource, v.Resource.GetAttributes())
	}
	switch v.Signal {
	case model.Traces:
		ss.attrs(v, WhereSpan, v.Attrs)
	case model.Metrics:
		ss.attrs(v, WhereDataPoint, v.Attrs)
	case model.Logs:
		ss.attrs(v, WhereLog, v.Attrs)
		if b, ok := v.Log().GetBody().GetValue().(*commonpb.AnyValue_StringValue); ok {
			ss.value(v, WhereLogBody, "", b.StringValue)
		}
	case model.Profiles:
		ss.attrs(v, WhereProfile, v.Attrs)
	}
}

func (ss *Session) attrs(v *model.View, where string, kvs []*commonpb.KeyValue) {
	for _, kv := range kvs {
		s, ok := kv.GetValue().GetValue().(*commonpb.AnyValue_StringValue)
		if !ok {
			continue
		}
		if ss.secretKey(kv.GetKey()) && !redacted(s.StringValue) {
			ss.add(v, SecretKey, High, where, kv.GetKey(), mask(s.StringValue))
			continue
		}
		ss.value(v, where, kv.GetKey(), s.StringValue)
	}
}

func (ss *Session) secretKey(k string) bool {
	is, ok := ss.secret[k]
	if !ok {
		is = secretKey(k)
		ss.secret[k] = is
	}
	return is
}

// value runs the detectors on one string; each kind is added once.
func (ss *Session) value(v *model.View, where, key, s string) {
	if len(s) < 6 {
		return
	}
	if len(s) > maxScanLen {
		s = s[:maxScanLen]
	}
	has := classesOf(s)
	for _, d := range detectors {
		if has&d.need != d.need || !d.pre(s) {
			continue
		}
		for _, m := range d.re.FindAllString(s, 4) {
			if d.valid == nil || d.valid(m) {
				ss.add(v, d.kind, d.level, where, key, mask(m))
				break
			}
		}
	}
}

func (ss *Session) add(v *model.View, kind, level, where, key, example string) {
	s := ss.s
	id := string(v.Signal) + "\x00" + kind + "\x00" + where + "\x00" + key
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.totals[v.Signal] == nil {
		s.totals[v.Signal] = map[string]uint64{}
	}
	s.totals[v.Signal][kind]++
	f := s.rows.Row(id, 1, func() *Finding {
		return &Finding{Signal: v.Signal, Kind: kind, Level: level, Where: where, Key: strings.Clone(key), FirstSeen: now}
	})
	if f == nil {
		return
	}
	f.Count++
	f.LastSeen = now
	f.Example = example
	f.Services = findings.AddService(f.Services, v.Service())
}

// Report returns the findings of sig, or of all signals when sig is "".
func (s *Scanner) Report(sig model.Signal) Report {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := s.rows.Rows(func(f *Finding) bool { return sig == "" || f.Signal == sig },
		func(f Finding) Finding { f.Services = slices.Clone(f.Services); return f },
		func(a, b Finding) int {
			return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Key, b.Key), cmp.Compare(a.Kind, b.Kind))
		})
	var n uint64
	for k, v := range s.scanned {
		if sig == "" || k == sig {
			n += v
		}
	}
	return Report{Findings: rows, Scanned: n, Overflow: s.rows.Overflow()}
}

// Totals returns the findings of sig per kind since the start.
func (s *Scanner) Totals(sig model.Signal) map[string]uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]uint64, len(Kinds))
	for _, k := range Kinds {
		out[k] = s.totals[sig][k]
	}
	return out
}

// Kinds lists the kinds in a fixed order.
var Kinds = []string{Email, CreditCard, SSN, IBAN, JWT, Bearer, APIKey, IPAddress, SecretKey}

// Reset forgets the findings of sig, or all findings when sig is "". The
// totals stay, as they are counters.
func (s *Scanner) Reset(sig model.Signal) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sig == "" {
		s.rows.Reset()
		s.scanned = map[model.Signal]uint64{}
		return
	}
	s.rows.Remove(func(f *Finding) bool { return f.Signal == sig })
	delete(s.scanned, sig)
}
