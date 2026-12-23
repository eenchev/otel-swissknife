// Package duplicates finds items that the proxy receives more than one
// time: spans with the same trace and span ID, and log records and data
// points with the same content and resource. Double exporters, retries and
// fan-out loops cause them. It keeps one row per signal and service.
package duplicates

import (
	"cmp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/findings"
	"github.com/eenchev/otel-swissknife/internal/model"
)

const maxSources = 500 // rows kept

// Source is the duplicates of one service for one signal.
type Source struct {
	Signal     model.Signal `json:"signal"`
	Service    string       `json:"service"`
	Items      uint64       `json:"items"`
	Duplicates uint64       `json:"duplicates"`
	// SameRequest counts the duplicates that were in the same request as
	// the first item. The others came in a later request.
	SameRequest uint64    `json:"same_request"`
	Example     string    `json:"example"` // the name of the last duplicate
	LastSeen    time.Time `json:"last_seen"`
}

// Report lists the sources, the most duplicates first.
type Report struct {
	Settings config.Duplicates `json:"settings"`
	Sources  []Source          `json:"sources"`
	// Remembered is the number of items in memory now. Forgotten counts the
	// items forgotten before the window ended because MaxItems was full.
	Remembered int    `json:"remembered"`
	Forgotten  uint64 `json:"forgotten"`
	Overflow   uint64 `json:"overflow"` // items of sources not listed
	// ResetAt is the logical reset of Main: it hides the rows last seen
	// before it. The counts of a row seen again stay whole.
	ResetAt *time.Time `json:"reset_at,omitempty"`
}

// Detector remembers the recent items.
type Detector struct {
	settings atomic.Pointer[config.Duplicates]

	mu        sync.Mutex
	win       *window
	partition int // of its items, for the exchange
	sources   findings.Table[string, Source]
	forgotten uint64
	totals    map[model.Signal]uint64 // Reset keeps them
	rows      int                     // the most sources kept
}

// New returns a detector with the default settings.
func New() *Detector {
	d := &Detector{win: newWindow(), totals: map[model.Signal]uint64{}, rows: maxSources}
	d.clear()
	def := config.DefaultDuplicates()
	d.settings.Store(&def)
	return d
}

func (d *Detector) clear() {
	d.win.forget(d)
	d.sources, d.forgotten = findings.New[string, Source](d.rows), 0
}

// SetSettings sets the window; zero values get the defaults.
func (d *Detector) SetSettings(c config.Duplicates) error {
	if err := c.Validate(); err != nil {
		return err
	}
	d.settings.Store(&c)
	return nil
}

// Settings returns the settings.
func (d *Detector) Settings() config.Duplicates { return *d.settings.Load() }

// Total returns the duplicates of a signal since the start.
func (d *Detector) Total(s model.Signal) uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.totals[s]
}

// Session collects the keys of one request. It is not safe for
// concurrent use; Done records them under one lock.
type Session struct {
	d     *Detector
	recv  time.Time
	items []item
	res   *resourcepb.Resource // the resource of rHash
	rSet  bool
	rHash digest
}

type item struct {
	key     uint64
	signal  model.Signal
	service string
	name    string
}

// Begin starts a request that the proxy received at recv.
func (d *Detector) Begin(recv time.Time) *Session { return &Session{d: d, recv: recv} }

// Item adds one item of the request.
func (s *Session) Item(v *model.View) {
	var h digest
	switch {
	case v.Span() != nil:
		if len(v.Span().GetSpanId()) == 0 {
			return // the checks flag spans without an ID
		}
		h.bytes(v.Span().GetTraceId())
		h.bytes(v.Span().GetSpanId())
	case v.Log() != nil:
		h = s.resource(v)
		h.log(v.Log())
	case v.Point() != nil:
		h = s.resource(v)
		h.str(v.Name)
		h.point(v.Point())
	case len(v.Profile().GetProfileId()) > 0:
		h.bytes(v.Profile().GetProfileId())
	default:
		return
	}
	s.items = append(s.items, item{key: uint64(h), signal: v.Signal, service: v.Service(), name: v.Name})
}

// resource returns the hash of the resource. The items of one resource come
// one after another, so the session hashes it one time.
func (s *Session) resource(v *model.View) digest {
	if !s.rSet || s.res != v.Resource {
		s.res, s.rSet, s.rHash = v.Resource, true, 0
		s.rHash.resource(v.Resource)
	}
	return s.rHash
}

// Done records the items of the request.
func (s *Session) Done() {
	if len(s.items) == 0 {
		return
	}
	d := s.d
	set := d.settings.Load()
	now := s.recv.UnixNano()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.win.mu.Lock()
	defer d.win.mu.Unlock()
	window := int64(set.Window.D())
	before := now - window
	d.forgotten += d.win.expire(before, set.MaxItems)
	d.win.requests++
	in := d.win.requests
	var src *Source
	for _, it := range s.items {
		k := Key{Key: it.key, At: now, Partition: d.partition}
		if d.win.ex.copied(k, window) {
			src = d.count(it, src, true, false, s.recv)
			continue
		}
		old, dup := d.win.keys[it.key]
		src = d.count(it, src, dup, dup && old.in == in, s.recv)
		if !dup {
			if len(d.win.keys) >= set.MaxItems {
				d.forgotten += d.win.expire(before, set.MaxItems) // a large request stays in the cap
			}
			d.win.add(it.key, stamp{at: now, by: d, in: in})
			d.win.ex.add(k, d, src, it)
		}
	}
}

// source returns the row of an item; nil when the table is full.
func (d *Detector) source(it item) *Source {
	key := string(it.signal) + "\x00" + it.service
	return d.sources.Row(key, 1, func() *Source { return &Source{Signal: it.signal, Service: strings.Clone(it.service)} })
}

// count counts an item and returns its row. last is the row of the item
// before it in the request, or nil: most often the row is the same.
func (d *Detector) count(it item, last *Source, dup, same bool, recv time.Time) *Source {
	src := last
	if src == nil || src.Service != it.service {
		src = d.source(it)
	}
	if src == nil {
		if dup {
			d.totals[it.signal]++
		}
		return nil
	}
	src.Items++
	src.LastSeen = recv
	if !dup {
		return src
	}
	src.Duplicates++
	findings.Keep(&src.Example, it.name)
	d.totals[it.signal]++
	if same {
		src.SameRequest++
	}
	return src
}

// Report returns the sources of one signal, or of all when sig is "".
func (d *Detector) Report(sig model.Signal) Report {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := Report{
		Settings: d.Settings(), Remembered: d.win.remembered(d),
		Forgotten: d.forgotten, Overflow: d.sources.Overflow(),
	}
	out.Sources = d.sources.Rows(func(s *Source) bool { return sig == "" || s.Signal == sig }, nil,
		func(a, b Source) int {
			return cmp.Or(cmp.Compare(b.Duplicates, a.Duplicates), cmp.Compare(a.Service, b.Service),
				cmp.Compare(a.Signal, b.Signal))
		})
	return out
}

// Reset forgets the items and the sources, or only the sources of sig
// when sig is not "". The totals stay, as they are counters.
func (d *Detector) Reset(sig model.Signal) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if sig != "" {
		d.sources.Remove(func(s *Source) bool { return s.Signal == sig })
		return
	}
	d.clear()
	d.win.mu.Lock()
	defer d.win.mu.Unlock()
	if d.win.ex != nil {
		clear(d.win.ex.others)
	}
}
