package compose

import (
	"testing"
	"time"

	colprofilespb "go.opentelemetry.io/proto/otlp/collector/profiles/v1development"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
)

func TestProfilesTemplate(t *testing.T) {
	if _, err := Template(model.Profiles, "heap"); err == nil {
		t.Error("an unknown template is accepted")
	}
	tmpl, err := Template(model.Profiles, "")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	text, err := Resolve(tmpl, 2, now)
	if err != nil {
		t.Fatal(err)
	}
	req := &colprofilespb.ExportProfilesServiceRequest{}
	if err := otlpjson.Unmarshal([]byte(text), req); err != nil {
		t.Fatal(err)
	}
	p := req.ResourceProfiles[0].ScopeProfiles[0].Profiles[0]
	p.Samples[0].TimestampsUnixNano = []uint64{p.TimeUnixNano}
	if len(p.ProfileId) != 16 || len(p.Samples) != 2 || model.CountItems(req) != 1 {
		t.Fatalf("profile %v", p)
	}
	Apply(req, Edits{ShiftToNow: true, SetResource: map[string]string{"service.name": "x"}})
	if p.Samples[0].TimestampsUnixNano[0] != p.TimeUnixNano || p.TimeUnixNano > uint64(time.Now().UnixNano()) {
		t.Errorf("times %d %d", p.TimeUnixNano, p.Samples[0].TimestampsUnixNano[0])
	}
	if got := req.ResourceProfiles[0].Resource.Attributes; len(got) != 2 {
		t.Errorf("resource %v", got)
	}
}
