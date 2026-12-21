package capture

import (
	"errors"
	"slices"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func profileView(t *testing.T) *model.View {
	t.Helper()
	req := testutil.Profiles("api", "cpu/nanoseconds", 7,
		testutil.Stack{Frames: []string{"parse", "main"}, Value: 3})
	req.ResourceProfiles[0].ScopeProfiles[0].Profiles[0].OriginalPayloadFormat = "pprof"
	var v *model.View
	model.Walk(req, func(x *model.View) { v = x })
	return v
}

func TestProfileFields(t *testing.T) {
	v := profileView(t)
	for _, r := range []Rule{
		{Field: "name", Value: "cpu/nanoseconds"},
		{Field: "type", Value: "cpu"},
		{Field: "sample_type", Value: "cpu"},
		{Field: "sample_unit", Value: "nanoseconds"},
		{Field: "profile_id", Value: "07070707070707070707070707070707"},
		{Field: "function", Value: "main"},
		{Field: "samples", Op: "eq", Value: "1"},
		{Field: "duration", Op: "gte", Value: "10s"},
		{Field: "original_payload_format", Value: "pprof"},
		{Field: "attributes.thread.name", Value: "main"},
	} {
		f, err := Compile(model.Profiles, []Rule{r}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !f.Match(v) {
			t.Errorf("%+v does not match", r)
		}
	}
	if _, err := Compile(model.Profiles, []Rule{{Field: "severity", Value: "x"}}, nil); err == nil {
		t.Error("a log field is accepted for profiles")
	}
	if len(Fields(model.Profiles)) < 10 {
		t.Errorf("fields %v", Fields(model.Profiles))
	}
}

// Records loaded from disk have no view: the function table reads their
// OTLP/JSON.
func TestProfileFunctionsOfLoadedRecords(t *testing.T) {
	s, err := newSession(Definition{ID: "p", Signal: model.Profiles})
	if err != nil {
		t.Fatal(err)
	}
	r := newRecord(1, profileView(t), nil)
	m, err := r.OTLP()
	if err != nil {
		t.Fatal(err)
	}
	r.loaded = &loadedData{}
	if r.loaded.otlp, err = otlpjson.Marshal(m); err != nil {
		t.Fatal(err)
	}
	r.view = nil
	s.add(r)
	out, err := s.ProfileFunctions("", 1)
	if err != nil || out.Profiles != 1 || len(out.Functions) != 1 || out.Functions[0].Function != "parse" {
		t.Fatalf("functions %+v, %v", out, err)
	}
	r.loaded = nil
	if _, err := s.ProfileFunctions("", 0); err == nil {
		t.Error("a record with no data gives no error")
	}
}

// The flame graph merges the stacks from root to leaf, of one sample
// type, of all items or of one item.
func TestProfileFlame(t *testing.T) {
	s, err := newSession(Definition{ID: "p", Signal: model.Profiles})
	if err != nil {
		t.Fatal(err)
	}
	var n uint64
	add := func(sampleType string, stacks ...testutil.Stack) *Record {
		var r *Record
		model.Walk(testutil.Profiles("api", sampleType, 1, stacks...), func(v *model.View) { n++; r = newRecord(n, v, nil) })
		s.add(r)
		return r
	}
	first := add("cpu/nanoseconds",
		testutil.Stack{Frames: []string{"parse", "handle", "main"}, Value: 3},
		testutil.Stack{Frames: []string{"handle", "main"}, Value: 1})
	add("cpu/nanoseconds", testutil.Stack{Frames: []string{"write", "main"}, Value: 6})
	add("alloc/bytes", testutil.Stack{Frames: []string{"malloc"}, Value: 9})

	out, err := s.ProfileFlame("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if out.SampleType != "cpu/nanoseconds" || out.Profiles != 2 || len(out.SampleTypes) != 2 {
		t.Fatalf("flame %+v", out)
	}
	want := []model.FlameFrame{
		{Name: "total", Depth: 0, Total: 10},
		{Name: "main", Depth: 1, Total: 10},
		{Name: "handle", Depth: 2, Self: 1, Total: 4},
		{Name: "parse", Depth: 3, Self: 3, Total: 3},
		{Name: "write", Depth: 2, Self: 6, Total: 6},
	}
	if !slices.Equal(out.Frames, want) {
		t.Errorf("frames %+v", out.Frames)
	}

	one, err := s.ProfileFlame("", first.Seq)
	if err != nil || one.Profiles != 1 || one.Frames[0].Total != 4 {
		t.Errorf("one item %+v, %v", one, err)
	}
	if _, err := s.ProfileFlame("", 999999); !errors.Is(err, ErrNotFound) {
		t.Errorf("a missing item: %v", err)
	}
	if out, _ := s.ProfileFlame("alloc/bytes", 0); out.Frames[1].Name != "malloc" {
		t.Errorf("alloc %+v", out.Frames)
	}
	tr, _ := newSession(Definition{ID: "t", Signal: model.Traces})
	if _, err := tr.ProfileFlame("", 0); err == nil {
		t.Error("a traces capture gives no error")
	}
}

// Prune leaves out the small frames.
func TestFlamePrune(t *testing.T) {
	root := &model.FlameNode{Total: 100, Children: []*model.FlameNode{
		{Name: "b", Total: 99}, {Name: "a", Total: 1, Children: []*model.FlameNode{{Name: "x", Total: 1}}},
	}}
	root.Prune(2)
	if len(root.Children) != 1 || root.Children[0].Name != "b" {
		t.Errorf("pruned %+v", root.Children)
	}
}
