package model_test

import (
	"reflect"
	"slices"
	"strconv"
	"testing"

	colprofilespb "go.opentelemetry.io/proto/otlp/collector/profiles/v1development"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func cpu(service string, id byte) *colprofilespb.ExportProfilesServiceRequest {
	return testutil.Profiles(service, "cpu/nanoseconds", id,
		testutil.Stack{Frames: []string{"parse", "handle", "main"}, Value: 30},
		testutil.Stack{Frames: []string{"handle", "main"}, Value: 10},
		testutil.Stack{Frames: []string{"parse", "main"}, Value: 5})
}

func views(msg proto.Message) []*model.View {
	var out []*model.View
	model.Walk(msg, func(v *model.View) { out = append(out, v) })
	return out
}

func TestWalkProfiles(t *testing.T) {
	req := cpu("api", 1)
	vs := views(req)
	if len(vs) != 1 || model.CountItems(req) != 1 {
		t.Fatalf("views %d", len(vs))
	}
	v := vs[0]
	if v.Signal != model.Profiles || v.Name != "cpu/nanoseconds" || v.Type != "cpu" || v.Service() != "api" {
		t.Errorf("view %+v", v)
	}
	if len(v.Attrs) != 1 || v.Attrs[0].GetKey() != "thread.name" || v.Timestamp() != 1_700_000_000_000_000_000 {
		t.Errorf("attrs %v, time %d", v.Attrs, v.Timestamp())
	}
	if got := v.Functions(); !reflect.DeepEqual(got, []string{"parse", "handle", "main"}) {
		t.Errorf("functions %v", got)
	}
	if v.ProfileID() != "01010101010101010101010101010101" || v.Profile() == nil {
		t.Errorf("id %s", v.ProfileID())
	}
	it := v.Item()
	top, _ := it["top_functions"].([]map[string]any)
	if it["samples"] != 3 || it["total"] != int64(45) || len(top) != 2 ||
		top[0]["function"] != "parse" || top[0]["self"] != int64(35) || top[1]["function"] != "handle" {
		t.Errorf("item %v", it)
	}
}

func TestAddFunctionValues(t *testing.T) {
	v := views(cpu("api", 1))[0]
	self, total := map[string]int64{}, map[string]int64{}
	v.AddFunctionValues(self, total)
	want := map[string]int64{"parse": 35, "handle": 10}
	if !reflect.DeepEqual(self, want) || total["main"] != 45 || total["handle"] != 40 || total["parse"] != 35 {
		t.Errorf("self %v total %v", self, total)
	}
}

// Profiles from two requests have two dictionaries. The rebuilt request
// has one dictionary, and each profile still points to its own frames.
func TestBuildProfilesMergesDictionaries(t *testing.T) {
	a := cpu("api", 1)
	b := testutil.Profiles("db", "alloc_space/bytes", 2, testutil.Stack{Frames: []string{"malloc", "query"}, Value: 7})
	before := proto.Clone(b)
	all := append(views(a), views(b)...)
	out := model.BuildRequest(model.Profiles, all).(*colprofilespb.ExportProfilesServiceRequest)
	if !proto.Equal(before, b) {
		t.Error("the source request changed")
	}
	got := views(out)
	if len(got) != 2 {
		t.Fatalf("profiles %d", len(got))
	}
	if got[0].Name != "cpu/nanoseconds" || got[1].Name != "alloc_space/bytes" || got[1].Service() != "db" {
		t.Errorf("names %s %s", got[0].Name, got[1].Name)
	}
	if fns := got[1].Functions(); !slices.Equal(fns, []string{"malloc", "query"}) {
		t.Errorf("functions of the second profile %v", fns)
	}
	if len(got[1].Attrs) != 1 || got[1].Attrs[0].GetKey() != "thread.name" {
		t.Errorf("attrs %v", got[1].Attrs)
	}
	if fns := got[0].Functions(); !slices.Equal(fns, []string{"parse", "handle", "main"}) {
		t.Errorf("functions of the first profile %v", fns)
	}
	// One request again: the dictionary is used as it is.
	one := model.BuildRequest(model.Profiles, views(a)).(*colprofilespb.ExportProfilesServiceRequest)
	if one.GetDictionary() != a.GetDictionary() {
		t.Error("one dictionary was copied")
	}
}

func TestMergeProfiles(t *testing.T) {
	dst := model.NewRequest(model.Profiles)
	model.Merge(dst, cpu("api", 1))
	model.Merge(dst, &colprofilespb.ExportProfilesServiceRequest{})
	model.Merge(dst, cpu("web", 2))
	vs := views(dst)
	if len(vs) != 2 || vs[1].Service() != "web" || len(vs[1].Functions()) != 3 {
		t.Fatalf("merged %d", len(vs))
	}
	raw, err := proto.Marshal(dst)
	if err != nil {
		t.Fatal(err)
	}
	back := &colprofilespb.ExportProfilesServiceRequest{}
	if err := proto.Unmarshal(raw, back); err != nil || model.CountItems(back) != 2 {
		t.Fatalf("round trip: %v", err)
	}
}

func TestProfilesSignal(t *testing.T) {
	if s, err := model.ParseSignal("profiles"); err != nil || s != model.Profiles {
		t.Fatal(err)
	}
	if model.Profiles.HTTPPath() != "/v1development/profiles" || model.Logs.HTTPPath() != "/v1/logs" {
		t.Error("paths")
	}
	if model.Profiles.ItemNoun() != "profiles" || model.Profiles.Types() != nil {
		t.Error("noun or types")
	}
}

// Broken indices do not panic: they read as empty.
func TestProfileBadIndices(t *testing.T) {
	req := cpu("api", 1)
	p := req.ResourceProfiles[0].ScopeProfiles[0].Profiles[0]
	p.Samples[0].StackIndex = 99
	p.AttributeIndices = []int32{-1}
	req.Dictionary.LocationTable[1].Lines = nil
	v := views(req)[0]
	if len(v.Attrs) != 0 {
		t.Errorf("attrs %v", v.Attrs)
	}
	self := map[string]int64{}
	v.AddFunctionValues(self, nil)
	if self[model.UnknownFunction] == 0 {
		t.Errorf("self %v", self)
	}
	_ = v.Item()
}

// A stack deeper than MaxFlameDepth ends in one truncated frame, so the
// walks of the tree stay shallow.
func TestFlameDepthLimit(t *testing.T) {
	frames := make([]string, 3*model.MaxFlameDepth)
	for i := range frames {
		frames[i] = "f" + strconv.Itoa(i)
	}
	req := testutil.Profiles("api", "cpu/nanoseconds", 1, testutil.Stack{Frames: frames, Value: 5})
	root := &model.FlameNode{Name: "total"}
	model.WalkProfiles(req, func(v *model.View) { v.AddStacks(root) })
	out := root.Flatten()
	if len(out) != model.MaxFlameDepth+1 {
		t.Fatalf("%d frames, want %d", len(out), model.MaxFlameDepth+1)
	}
	last := out[len(out)-1]
	if last.Name != model.TruncatedFrame || last.Self != 5 || last.Depth != model.MaxFlameDepth {
		t.Errorf("last frame %+v", last)
	}
	// The outermost frame is the last of the leaf-first list.
	if out[1].Name != frames[len(frames)-1] {
		t.Errorf("first frame %q", out[1].Name)
	}
}
