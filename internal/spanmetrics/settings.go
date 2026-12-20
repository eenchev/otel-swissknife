package spanmetrics

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/gobwas/glob"
)

// dimList is a compiled list of dimensions.
type dimList struct {
	named []Dimension
	globs []*glob.Pattern
}

func (d dimList) empty() bool { return len(d.named) == 0 && len(d.globs) == 0 }

// matcher has the compiled dimensions of the settings.
type matcher struct {
	st                            *Settings
	defaults                      []string
	base, calls, duration, events dimList
}

// compile fills the defaults, checks the settings and compiles the
// dimensions.
func (s *Settings) compile() (*matcher, error) {
	if err := s.normalize(); err != nil {
		return nil, err
	}
	m := &matcher{st: s}
	for _, d := range DefaultDimensions {
		if !slices.Contains(s.ExcludeDimensions, d) {
			m.defaults = append(m.defaults, d)
		}
	}
	lists := []struct {
		what string
		in   []Dimension
		out  *dimList
	}{
		{"dimensions", s.Dimensions, &m.base},
		{"calls_dimensions", s.CallsDimensions, &m.calls},
		{"histogram.dimensions", s.Histogram.Dimensions, &m.duration},
		{"events.dimensions", s.Events.Dimensions, &m.events},
	}
	for _, l := range lists {
		var err error
		if *l.out, err = compileDims(l.in); err != nil {
			return nil, fmt.Errorf("%s: %w", l.what, err)
		}
	}
	if s.AggregationCardinalityLimit < 0 {
		return nil, errors.New("aggregation_cardinality_limit must not be negative")
	}
	if s.Events.Enabled && len(s.Events.Dimensions) == 0 {
		return nil, errors.New("events: give one or more dimensions, for example exception.type")
	}
	return m, nil
}

// compileDims checks a list as the connector does: each entry has a name
// or a glob, a name is not two times in the list or a default dimension,
// and no glob matches a name.
func compileDims(dims []Dimension) (dimList, error) {
	var out dimList
	names := map[string]bool{DimService: true, DimName: true, DimKind: true, DimStatus: true, DimInstance: true}
	for _, d := range dims {
		switch {
		case d.Name != "" && d.Glob != "":
			return out, fmt.Errorf("an entry has both name %q and glob %q", d.Name, d.Glob)
		case d.Name == "" && d.Glob == "":
			return out, errors.New("an entry has no name or glob")
		case d.Name != "":
			if names[d.Name] {
				return out, fmt.Errorf("dimension %q is two times in the list, or is a default dimension", d.Name)
			}
			names[d.Name] = true
			out.named = append(out.named, d)
		default:
			if d.Default != nil {
				return out, fmt.Errorf("glob %q cannot have a default", d.Glob)
			}
			g, err := glob.Compile(d.Glob, '.')
			if err != nil {
				return out, fmt.Errorf("bad glob %q: %w", d.Glob, err)
			}
			out.globs = append(out.globs, g)
		}
	}
	for _, n := range slices.Sorted(maps.Keys(names)) {
		for _, g := range out.globs {
			if g.Match(n) {
				return out, fmt.Errorf("a glob matches the dimension %q", n)
			}
		}
	}
	return out, nil
}

// normalize fills the defaults and checks the histogram.
func (s *Settings) normalize() error {
	if s.Namespace == "" {
		s.Namespace = DefaultNamespace
	}
	for _, d := range s.ExcludeDimensions {
		if !slices.Contains(DefaultDimensions, d) {
			return fmt.Errorf("exclude_dimensions: %q is not a default dimension", d)
		}
	}
	if s.Exemplars.MaxPerDataPoint == nil {
		n := DefaultExemplars
		s.Exemplars.MaxPerDataPoint = &n
	}
	if *s.Exemplars.MaxPerDataPoint < 0 {
		return errors.New("exemplars max_per_data_point must not be negative")
	}
	h := &s.Histogram
	h.Type = cmp.Or(h.Type, Explicit)
	h.Unit = cmp.Or(h.Unit, UnitMs)
	if h.Type != Explicit && h.Type != Exponential {
		return fmt.Errorf("histogram type must be %s or %s", Explicit, Exponential)
	}
	if h.Unit != UnitMs && h.Unit != UnitS {
		return fmt.Errorf("histogram unit must be %s or %s", UnitMs, UnitS)
	}
	if h.MaxSize < 0 {
		return errors.New("histogram max_size must be positive")
	}
	for i, b := range h.Buckets {
		if b <= 0 || (i > 0 && b <= h.Buckets[i-1]) {
			return errors.New("histogram buckets must be positive and increasing")
		}
	}
	return nil
}

// bounds are the explicit bucket bounds in the unit.
func (s *Settings) bounds() []float64 {
	if len(s.Histogram.Buckets) > 0 {
		return s.Histogram.Buckets
	}
	out := make([]float64, len(DefaultBucketsMs))
	for i, b := range DefaultBucketsMs {
		out[i] = b / s.unitMs()
	}
	return out
}

// unitMs is the length of one unit in milliseconds.
func (s *Settings) unitMs() float64 {
	if s.Histogram.Unit == UnitS {
		return 1000
	}
	return 1
}
