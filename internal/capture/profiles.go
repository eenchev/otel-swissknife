package capture

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// profileFields are the filter fields of the profiles signal.
func profileFields() map[string]accessor {
	return map[string]accessor{
		fieldName:     func(v *model.View) []any { return one(v.Name) },
		"sample_type": func(v *model.View) []any { return nonEmpty(v.Type) },
		"sample_unit": func(v *model.View) []any {
			_, unit, _ := strings.Cut(v.Name, "/")
			return nonEmpty(unit)
		},
		"profile_id": func(v *model.View) []any { return nonEmpty(v.ProfileID()) },
		"function": func(v *model.View) []any {
			fns := v.Functions()
			out := make([]any, 0, len(fns))
			for _, f := range fns {
				out = append(out, f)
			}
			return out
		},
		"samples":     func(v *model.View) []any { return one(float64(len(v.Profile().GetSamples()))) },
		fieldDuration: func(v *model.View) []any { return one(float64(v.Profile().GetDurationNano()) / 1e6) },
		"original_payload_format": func(v *model.View) []any {
			return nonEmpty(v.Profile().GetOriginalPayloadFormat())
		},
	}
}

// FunctionStat is the value of one function over the captured profiles:
// self is the value of samples where the function is the leaf, total the
// value of samples that have the function anywhere in the stack.
type FunctionStat struct {
	Function string `json:"function"`
	Self     int64  `json:"self"`
	Total    int64  `json:"total"`
}

// ProfileFunctions is the function table of the profiles of a capture.
type ProfileFunctions struct {
	Capture string `json:"capture"`
	// SampleType is the sample type of the table (type/unit, for example
	// cpu/nanoseconds); SampleTypes are all types in the capture.
	SampleType  string         `json:"sample_type"`
	SampleTypes []string       `json:"sample_types"`
	Profiles    int            `json:"profiles"`
	Functions   []FunctionStat `json:"functions"`
}

// ProfileFunctions adds up the functions of the captured profiles of one
// sample type (the most common one when sampleType is empty), highest
// self value first.
func (s *Session) ProfileFunctions(sampleType string, limit int) (ProfileFunctions, error) {
	out := ProfileFunctions{Capture: s.def().ID, SampleTypes: []string{}, Functions: []FunctionStat{}}
	if s.def().Signal != model.Profiles {
		return out, fmt.Errorf("capture %s is %s, not profiles", s.def().ID, s.def().Signal)
	}
	views, err := s.profileViews()
	if err != nil {
		return out, err
	}
	out.SampleTypes = sampleTypes(views)
	out.SampleType = sampleType
	if sampleType == "" && len(out.SampleTypes) > 0 {
		out.SampleType = out.SampleTypes[0]
	}
	self, total := map[string]int64{}, map[string]int64{}
	for _, v := range views {
		if v.Name == out.SampleType {
			out.Profiles++
			v.AddFunctionValues(self, total)
		}
	}
	for f, t := range total {
		out.Functions = append(out.Functions, FunctionStat{Function: f, Self: self[f], Total: t})
	}
	slices.SortFunc(out.Functions, func(a, b FunctionStat) int {
		return cmp.Or(cmp.Compare(b.Self, a.Self), cmp.Compare(b.Total, a.Total), cmp.Compare(a.Function, b.Function))
	})
	if limit > 0 && len(out.Functions) > limit {
		out.Functions = out.Functions[:limit]
	}
	return out, nil
}

// profileViews returns the captured profiles as views, also those loaded
// from disk.
func (s *Session) profileViews() ([]*model.View, error) {
	recs := s.records()
	views := make([]*model.View, 0, len(recs))
	for _, r := range recs {
		vs, err := r.views()
		if err != nil {
			return nil, err
		}
		views = append(views, vs...)
	}
	return views, nil
}

// views returns the item of a record as views: its own view, or the views
// of its OTLP/JSON when it is loaded from disk.
func (r *Record) views() ([]*model.View, error) {
	if r.view != nil {
		return []*model.View{r.view}, nil
	}
	m, err := r.OTLP()
	if err != nil {
		return nil, err
	}
	var out []*model.View
	model.Walk(m, func(v *model.View) { out = append(out, v) })
	return out, nil
}

// flameMinShare leaves out the frames under 1/flameMinShare of the total
// value, so a large profile stays small to send and draw.
const flameMinShare = 2000

// ProfileFlame is the flame graph of the profiles of a capture.
type ProfileFlame struct {
	Capture     string             `json:"capture"`
	SampleType  string             `json:"sample_type"`
	SampleTypes []string           `json:"sample_types"`
	Profiles    int                `json:"profiles"`
	Frames      []model.FlameFrame `json:"frames"`
}

// ProfileFlame merges the stacks of the captured profiles of one sample
// type (the most common one when sampleType is empty) into a flame graph.
// A seq other than 0 selects the profile of one item.
func (s *Session) ProfileFlame(sampleType string, seq uint64) (ProfileFlame, error) {
	out := ProfileFlame{Capture: s.def().ID, SampleTypes: []string{}, Frames: []model.FlameFrame{}}
	if s.def().Signal != model.Profiles {
		return out, fmt.Errorf("capture %s is %s, not profiles", s.def().ID, s.def().Signal)
	}
	views, err := s.flameViews(seq)
	if err != nil {
		return out, err
	}
	out.SampleTypes = sampleTypes(views)
	out.SampleType = sampleType
	if sampleType == "" && len(out.SampleTypes) > 0 {
		out.SampleType = out.SampleTypes[0]
	}
	root := &model.FlameNode{Name: "total"}
	for _, v := range views {
		if v.Name == out.SampleType {
			out.Profiles++
			v.AddStacks(root)
		}
	}
	root.Prune(root.Total / flameMinShare)
	out.Frames = root.Flatten()
	return out, nil
}

// flameViews are the views of one item (seq), or of all items (seq 0).
func (s *Session) flameViews(seq uint64) ([]*model.View, error) {
	if seq == 0 {
		return s.profileViews()
	}
	r := s.Get(seq)
	if r == nil {
		return nil, fmt.Errorf("%w: item %d in capture %s", ErrNotFound, seq, s.def().ID)
	}
	return r.views()
}

// sampleTypes are the distinct sample types of the views, the most
// common first.
func sampleTypes(views []*model.View) []string {
	out := []string{}
	counts := map[string]int{}
	for _, v := range views {
		if counts[v.Name] == 0 {
			out = append(out, v.Name)
		}
		counts[v.Name]++
	}
	slices.SortFunc(out, func(a, b string) int { return cmp.Or(counts[b]-counts[a], cmp.Compare(a, b)) })
	return out
}
