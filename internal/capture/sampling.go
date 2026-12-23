package capture

import (
	"errors"
	"fmt"
	"hash/fnv"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/findings"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/numutil"
)

// Sampling limits how much of what a filter matches is kept. It only
// affects the capture: forwarding and stats always see everything.
// Steps run in this order: per-request cap, percent/trace, per-key, rate.
type Sampling struct {
	// Mode of the probabilistic step: "percent" keeps each item with
	// Percent% probability; "trace" keeps Percent% of traces, decided by a
	// hash of the trace id, so a kept trace keeps all its matching spans
	// (and logs with that trace id). Empty means no probabilistic step.
	Mode    string  `json:"mode,omitempty" yaml:"mode,omitempty"`
	Percent float64 `json:"percent,omitempty" yaml:"percent,omitempty"`
	// Rate: at most PerSecond items per second (token bucket of Burst).
	PerSecond float64 `json:"per_second,omitempty" yaml:"per_second,omitempty"`
	Burst     int     `json:"burst,omitempty" yaml:"burst,omitempty"`
	// Per key: at most MaxPerKey items per distinct value of Key (a filter
	// field such as metric.name or resource.service.name) per Window.
	Key       string `json:"key,omitempty" yaml:"key,omitempty"`
	MaxPerKey int    `json:"max_per_key,omitempty" yaml:"max_per_key,omitempty"`
	Window    string `json:"window,omitempty" yaml:"window,omitempty"`
	// MaxItemsPerRequest caps how many items one (bulk) request may add.
	MaxItemsPerRequest int `json:"max_items_per_request,omitempty" yaml:"max_items_per_request,omitempty"`
}

type sampler struct {
	cfg    Sampling
	keyGet accessor
	window time.Duration

	mu        sync.Mutex
	tokens    float64
	last      time.Time
	keyCounts findings.Counts
	keyStart  time.Time
	reqCounts map[uint64]int
}

const maxSampleKeys = 10000

func newSampler(sig model.Signal, s *Sampling) (*sampler, error) {
	if s == nil {
		return nil, errNoSampling
	}
	if err := s.validate(sig); err != nil {
		return nil, err
	}
	sm := &sampler{cfg: *s, reqCounts: map[uint64]int{}}
	if s.PerSecond > 0 && s.Burst == 0 {
		sm.cfg.Burst = int(s.PerSecond) + 1
	}
	sm.tokens = float64(sm.cfg.Burst)
	if s.MaxPerKey > 0 {
		if err := sm.setupKey(sig); err != nil {
			return nil, err
		}
	}
	return sm, nil
}

func (s *Sampling) validate(sig model.Signal) error {
	switch s.Mode {
	case "":
	case "percent", "trace":
		if s.Percent < 0 || s.Percent > 100 {
			return errors.New("sampling.percent must be between 0 and 100")
		}
		if s.Mode == "trace" && (sig == model.Metrics || sig == model.Profiles) {
			return fmt.Errorf("sampling mode trace is not available for %s; use percent", sig)
		}
	default:
		return errors.New("sampling.mode must be percent or trace")
	}
	if s.PerSecond < 0 || s.Burst < 0 || s.MaxPerKey < 0 || s.MaxItemsPerRequest < 0 {
		return errors.New("sampling limits must not be negative")
	}
	return nil
}

func (s *sampler) setupKey(sig model.Signal) error {
	if s.cfg.Key == "" {
		return errors.New("sampling.key is required with max_per_key")
	}
	get, err := fieldAccessor(sig, s.cfg.Key)
	if err != nil {
		return fmt.Errorf("sampling.key: %w", err)
	}
	s.keyGet = get
	s.window = time.Minute
	if s.cfg.Window == "" {
		return nil
	}
	d, err := time.ParseDuration(s.cfg.Window)
	if err != nil || d <= 0 {
		return errors.New("sampling.window: want a duration like 1m")
	}
	s.window = d
	return nil
}

// ratio is the probability a matching item passes the probabilistic step.
func (s *sampler) ratio() float64 {
	if s == nil || s.cfg.Mode == "" {
		return 1
	}
	return s.cfg.Percent / 100
}

// keep runs the sampling steps in order: per-request cap, probabilistic,
// per key, rate. The caller holds no lock.
func (s *sampler) keep(v *model.View, reqID uint64) bool {
	if s == nil {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	return s.keepRequest(reqID) && s.keepChance(v) && s.keepKey(v, now) && s.keepRate(now)
}

func (s *sampler) keepRequest(reqID uint64) bool {
	n := s.cfg.MaxItemsPerRequest
	if n <= 0 {
		return true
	}
	if len(s.reqCounts) > 1000 {
		s.reqCounts = map[uint64]int{}
	}
	if s.reqCounts[reqID] >= n {
		return false
	}
	s.reqCounts[reqID]++
	return true
}

func (s *sampler) keepChance(v *model.View) bool {
	switch s.cfg.Mode {
	case "percent":
		return numutil.Float64()*100 < s.cfg.Percent
	case "trace":
		id := v.TraceID()
		if id == "" {
			return numutil.Float64()*100 < s.cfg.Percent
		}
		h := fnv.New64a()
		_, _ = h.Write([]byte(id))
		return float64(h.Sum64()%10000) < s.cfg.Percent*100
	}
	return true
}

func (s *sampler) keepKey(v *model.View, now time.Time) bool {
	if s.keyGet == nil {
		return true
	}
	if now.Sub(s.keyStart) >= s.window {
		s.keyCounts = findings.Counts{}
		s.keyStart = now
	}
	k := ""
	if vals := s.keyGet(v); len(vals) > 0 {
		k = str(vals[0])
	}
	if s.keyCounts.Get(k) >= numutil.U64(int64(s.cfg.MaxPerKey)) {
		return false
	}
	s.keyCounts.Add(k, 1, maxSampleKeys)
	return true
}

func (s *sampler) keepRate(now time.Time) bool {
	if s.cfg.PerSecond <= 0 {
		return true
	}
	if !s.last.IsZero() {
		s.tokens = min(s.tokens+now.Sub(s.last).Seconds()*s.cfg.PerSecond, float64(s.cfg.Burst))
	}
	s.last = now
	if s.tokens < 1 {
		return false
	}
	s.tokens--
	return true
}

// errNoSampling tells the caller that no sampling is configured.
var errNoSampling = errors.New("no sampling configured")
