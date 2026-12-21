package capture

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// Limits bound a capture's buffer.
type Limits struct {
	MaxItems     int  `json:"max_items,omitempty" yaml:"max_items,omitempty"`
	StopWhenFull bool `json:"stop_when_full,omitempty" yaml:"stop_when_full,omitempty"`
}

// Definition is what a capture keeps: a filter, sampling, limits and the
// persistence policy. It holds no runtime state (no items, no counters),
// so it can be saved, sent to another instance and run there. Each
// instance runs a definition in its own Session.
type Definition struct {
	ID     string       `json:"id" yaml:"id,omitempty"`
	Name   string       `json:"name" yaml:"name"`
	Signal model.Signal `json:"signal" yaml:"signal"`
	Match  []Rule       `json:"match,omitempty" yaml:"match,omitempty"`
	Any    []Rule       `json:"any,omitempty" yaml:"any,omitempty"`
	Limits Limits       `json:"limits" yaml:"limits,omitempty"`
	// Sampling limits how many matching items are kept.
	Sampling *Sampling `json:"sampling,omitempty" yaml:"sampling,omitempty"`
	Paused   bool      `json:"paused,omitempty" yaml:"paused,omitempty"`
	// Persist keeps the capture (and its items) in the capture store
	// (file, SQLite or S3) across restarts, when a store is set.
	Persist bool `json:"persist,omitempty" yaml:"persist,omitempty"`
	// Version goes up by one at each change of the definition. Not in the
	// config file.
	Version uint64 `json:"version,omitempty" yaml:"-"`
	// Cleared is when the capture was cleared last: the items captured
	// before it are gone, also in the store and on the other instances.
	// Only Catalog.Clear sets it. Not in the config file.
	Cleared time.Time `json:"cleared,omitzero" yaml:"-"`
}

const (
	defaultMaxItems = 1000
	maxMaxItems     = 1_000_000
)

// idRe: an id is also a folder name of the capture store, so it cannot
// start with a dot ("." and ".." are not ids).
var idRe = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]{0,63}$`)

// Clone returns a deep copy: the copy shares no rules or sampling with d.
func (d Definition) Clone() Definition {
	d.Match = cloneRules(d.Match)
	d.Any = cloneRules(d.Any)
	if d.Sampling != nil {
		s := *d.Sampling
		d.Sampling = &s
	}
	return d
}

func cloneRules(rules []Rule) []Rule {
	if rules == nil {
		return nil
	}
	out := slices.Clone(rules)
	for i := range out {
		out[i].Values = slices.Clone(out[i].Values)
	}
	return out
}

// normalize checks the definition and fills in the defaults (the name and
// limits.max_items). The id must be set.
func (d Definition) normalize() (Definition, error) {
	if !idRe.MatchString(d.ID) {
		return d, fmt.Errorf("id must match %s", idRe)
	}
	if _, err := model.ParseSignal(string(d.Signal)); err != nil {
		return d, err
	}
	if d.Limits.MaxItems <= 0 {
		d.Limits.MaxItems = defaultMaxItems
	}
	if d.Limits.MaxItems > maxMaxItems {
		return d, errors.New("limits.max_items must be at most 1000000")
	}
	if strings.TrimSpace(d.Name) == "" {
		d.Name = d.ID
	}
	return d.Clone(), nil
}

// compiled is a definition made ready to run: its filter and its sampler.
// The sampler has state, so each session compiles its own.
type compiled struct {
	def     Definition
	filter  *Filter
	sampler *sampler
}

func compile(d Definition) (*compiled, error) {
	d, err := d.normalize()
	if err != nil {
		return nil, err
	}
	f, err := Compile(d.Signal, d.Match, d.Any)
	if err != nil {
		return nil, err
	}
	sm, err := newSampler(d.Signal, d.Sampling)
	if err != nil && !errors.Is(err, errNoSampling) {
		return nil, err
	}
	return &compiled{def: d, filter: f, sampler: sm}, nil
}
