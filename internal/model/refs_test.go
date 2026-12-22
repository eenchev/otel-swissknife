package model_test

import (
	"testing"

	colprofilespb "go.opentelemetry.io/proto/otlp/collector/profiles/v1development"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func ref(i int32) *commonpb.AnyValue {
	return &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValueStrindex{StringValueStrindex: i}}
}

// refProfiles is a request as the Collector writes it: the resource
// attributes point to the string table.
func refProfiles(t *testing.T, service string) *colprofilespb.ExportProfilesServiceRequest {
	t.Helper()
	req := testutil.Profiles(service, "cpu", 1, testutil.Stack{Frames: []string{"main"}, Value: 1})
	n := int32(len(req.Dictionary.StringTable)) //nolint:gosec // a small table
	req.Dictionary.StringTable = append(req.Dictionary.StringTable, "service.name", service, "tags")
	req.ResourceProfiles[0].Resource.Attributes = []*commonpb.KeyValue{
		{KeyStrindex: n, Value: ref(n + 1)},
		{KeyStrindex: n + 2, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_ArrayValue{
			ArrayValue: &commonpb.ArrayValue{Values: []*commonpb.AnyValue{ref(n), ref(9999)}},
		}}},
	}
	raw, err := proto.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	out := &colprofilespb.ExportProfilesServiceRequest{}
	if err := model.Unmarshal(raw, out); err != nil {
		t.Fatal(err)
	}
	return out
}

// The references to the string table become strings, thus the service has
// its name, also after requests with other tables are joined.
func TestResolveRefs(t *testing.T) {
	req := refProfiles(t, "shop")
	model.Merge(req, refProfiles(t, "cart"))
	var got []string
	model.Walk(req, func(v *model.View) { got = append(got, v.Service()) })
	if len(got) != 2 || got[0] != "shop" || got[1] != "cart" {
		t.Errorf("services %q", got)
	}
	tags := req.ResourceProfiles[1].Resource.Attributes[1]
	if s := model.AnyToString(tags.Value); tags.Key != "tags" || s != `["service.name",""]` {
		t.Errorf("tags %q %s", tags.Key, s)
	}
	if err := model.Unmarshal([]byte{0xff}, req); err == nil {
		t.Error("bad data is accepted")
	}
}
