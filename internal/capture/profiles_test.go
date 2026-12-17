package capture

import (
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
	s, err := newSession(Spec{ID: "p", Signal: model.Profiles})
	if err != nil {
		t.Fatal(err)
	}
	r := newRecord(profileView(t), nil)
	m, err := r.OTLP()
	if err != nil {
		t.Fatal(err)
	}
	if r.otlp, err = otlpjson.Marshal(m); err != nil {
		t.Fatal(err)
	}
	r.view = nil
	s.load([]*Record{r})
	out, err := s.ProfileFunctions("", 1)
	if err != nil || out.Profiles != 1 || len(out.Functions) != 1 || out.Functions[0].Function != "parse" {
		t.Fatalf("functions %+v, %v", out, err)
	}
	r.otlp = nil
	if _, err := s.ProfileFunctions("", 0); err == nil {
		t.Error("a record with no data gives no error")
	}
}
