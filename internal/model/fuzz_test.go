package model_test

import (
	"testing"

	colprofilespb "go.opentelemetry.io/proto/otlp/collector/profiles/v1development"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// FuzzProfiles reads changed profiles requests: an index out of the
// dictionary must not panic, also when two dictionaries are merged.
func FuzzProfiles(f *testing.F) {
	for _, r := range []*colprofilespb.ExportProfilesServiceRequest{cpu("a", 1), cpu("b", 2)} {
		b, err := proto.Marshal(r)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	other := cpu("c", 3)
	f.Fuzz(func(_ *testing.T, b []byte) {
		req := &colprofilespb.ExportProfilesServiceRequest{}
		if proto.Unmarshal(b, req) != nil {
			return
		}
		var views []*model.View
		model.WalkProfiles(other, func(v *model.View) { views = append(views, v) })
		model.WalkProfiles(req, func(v *model.View) {
			_ = v.Functions()
			_ = v.Item()
			views = append(views, v)
		})
		out, _ := model.BuildRequest(model.Profiles, views).(*colprofilespb.ExportProfilesServiceRequest)
		model.WalkProfiles(out, func(v *model.View) { _ = v.Item() })
	})
}
