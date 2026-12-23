// Package clockskew finds services whose clocks do not agree with the
// proxy: items with a time in the future, or much earlier than the time
// when the proxy received them. It keeps one row per signal and service.
package clockskew

import (
	"cmp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/findings"
	"github.com/eenchev/otel-swissknife/internal/model"
)

const maxSources = 500 // rows kept

// Status of a source.
const (
	StatusOK    = "ok"
	StatusAhead = "ahead" // items from the future: the clock is ahead
	StatusLate  = "late"  // items much older than their arrival
)

// Source is the clock of one service for one signal.
type Source struct {
	Signal  model.Signal `json:"signal"`
	Service string       `json:"service"`
	Status  string       `json:"status"`
	Items   uint64       `json:"items"`
	Ahead   uint64       `json:"ahead"` // items over the future tolerance
	Late    uint64       `json:"late"`  // items over the max delay
	// The offsets are receive time minus item time, in milliseconds: a
	// negative value is an item from the future.
	MinOffsetMs int64     `json:"min_offset_ms"`
	MaxOffsetMs int64     `json:"max_offset_ms"`
	AvgOffsetMs int64     `json:"avg_offset_ms"`
	Example     string    `json:"example"` // the last item over a threshold
	LastSeen    time.Time `json:"last_seen"`
	sumMs       float64
}

// Report lists the sources, the most suspect first.
type Report struct {
	Settings config.ClockSkew `json:"settings"`
	Sources  []Source         `json:"sources"`
	// NoTime counts items without a timestamp; Overflow counts items of
	// sources not listed because maxSources rows were kept.
	NoTime   uint64 `json:"no_time"`
	Overflow uint64 `json:"overflow"`
	// ResetAt is the logical reset of Main: it hides the rows last seen
	// before it. The counts of a row seen again stay whole.
	ResetAt *time.Time `json:"reset_at,omitempty"`
}

// Tracker keeps the sources.
type Tracker struct {
	settings atomic.Pointer[config.ClockSkew]

	mu      sync.Mutex
	sources findings.Table[string, Source]
	noTime  uint64
	totals  map[model.Signal]*[2]uint64 // ahead, late; Reset keeps them
	rows    int                         // the most sources kept
}

// New returns a tracker with the default thresholds.
func New() *Tracker {
	t := &Tracker{
		sources: findings.New[string, Source](maxSources), totals: map[model.Signal]*[2]uint64{}, rows: maxSources,
	}
	for _, s := range model.AllSignals {
		t.totals[s] = &[2]uint64{}
	}
	def := config.DefaultClockSkew()
	t.settings.Store(&def)
	return t
}

// SetSettings sets the thresholds; zero values get the defaults.
func (t *Tracker) SetSettings(c config.ClockSkew) error {
	if err := c.Validate(); err != nil {
		return err
	}
	t.settings.Store(&c)
	return nil
}

// Settings returns the thresholds.
func (t *Tracker) Settings() config.ClockSkew { return *t.settings.Load() }

// Totals returns the items over the thresholds of a signal since the
// start: ahead and late.
func (t *Tracker) Totals(s model.Signal) (ahead, late uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	v := t.totals[s]
	return v[0], v[1]
}

// Observe records one item that the proxy received at recv.
func (t *Tracker) Observe(v *model.View, recv time.Time) {
	ts := v.Timestamp()
	t.mu.Lock()
	defer t.mu.Unlock()
	if ts == 0 {
		t.noTime++
		return
	}
	set := t.settings.Load()
	offMs := (recv.UnixNano() - int64(ts)) / 1e6 //nolint:gosec // nanoseconds fit until 2262
	svc := v.Service()
	key := string(v.Signal) + "\x00" + svc
	src := t.sources.Row(key, 1, func() *Source {
		return &Source{Signal: v.Signal, Service: strings.Clone(svc), MinOffsetMs: offMs, MaxOffsetMs: offMs}
	})
	if src == nil {
		return
	}
	src.Items++
	src.sumMs += float64(offMs)
	src.MinOffsetMs = min(src.MinOffsetMs, offMs)
	src.MaxOffsetMs = max(src.MaxOffsetMs, offMs)
	src.LastSeen = recv
	switch {
	case -offMs > set.FutureTolerance.D().Milliseconds():
		src.Ahead++
		findings.Keep(&src.Example, v.Name)
		t.totals[v.Signal][0]++
	case offMs > set.MaxDelay.D().Milliseconds():
		src.Late++
		findings.Keep(&src.Example, v.Name)
		t.totals[v.Signal][1]++
	}
}

func status(s *Source) string {
	switch {
	case s.Ahead > 0:
		return StatusAhead
	case s.Late > 0:
		return StatusLate
	}
	return StatusOK
}

// Report returns the sources of one signal, or of all when sig is "".
func (t *Tracker) Report(sig model.Signal) Report {
	t.mu.Lock()
	defer t.mu.Unlock()
	sources := t.sources.Rows(func(s *Source) bool { return sig == "" || s.Signal == sig },
		func(s Source) Source {
			s.Status = status(&s)
			s.AvgOffsetMs = int64(s.sumMs / float64(s.Items))
			return s
		},
		func(a, b Source) int {
			return cmp.Or(cmp.Compare(b.Ahead+b.Late, a.Ahead+a.Late), cmp.Compare(a.Service, b.Service),
				cmp.Compare(a.Signal, b.Signal))
		})
	return Report{Settings: t.Settings(), Sources: sources, NoTime: t.noTime, Overflow: t.sources.Overflow()}
}

// Reset forgets the sources of sig, or all sources when sig is "". The
// totals stay, as they are counters.
func (t *Tracker) Reset(sig model.Signal) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if sig != "" {
		t.sources.Remove(func(s *Source) bool { return s.Signal == sig })
		return
	}
	t.sources.Reset()
	t.noTime = 0
}
