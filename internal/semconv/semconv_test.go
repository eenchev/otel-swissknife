package semconv

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"

	"github.com/eenchev/otel-swissknife/internal/model"
	tu "github.com/eenchev/otel-swissknife/internal/testutil"
)

const testdata = "testdata/registry"

func load(t *testing.T) *Registry {
	t.Helper()
	r, err := Load(testdata)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestLoad(t *testing.T) {
	r := load(t)
	if s := r.Summary(); s != (Summary{Files: 2, Attributes: 7, Templates: 1, Metrics: 2, Events: 2}) {
		t.Fatalf("summary %+v", s)
	}
	if a := r.Lookup("shop.payment.method"); a.Type != "enum" || !slices.Equal(a.Members, []string{"card", "cash"}) {
		t.Errorf("enum %+v", a)
	}
	if a := r.Lookup("shop.header.x-id"); a == nil || !a.Template || a.Type != "string[]" {
		t.Errorf("template %+v", a)
	}
	if a := r.Lookup("shop.old_items"); a.Deprecated != "use shop.cart.items" {
		t.Errorf("renamed %+v", a)
	}
	if a := r.Lookup("shop.legacy"); a.Deprecated != "Removed, no replacement." {
		t.Errorf("deprecated %+v", a)
	}
	m := r.Metrics["shop.checkout.duration"]
	want := []Ref{{"shop.payment.method", LevelRequired}, {"shop.cart.items", LevelConditional}}
	if m.Instrument != "histogram" || m.Unit != "s" || !slices.Equal(m.Attrs, want) {
		t.Errorf("v1 metric %+v", m)
	}
	m = r.Metrics["shop.orders"]
	want = []Ref{{"shop.region", LevelRequired}, {"shop.express", LevelRecommended}}
	if m.Instrument != "counter" || !slices.Equal(m.Attrs, want) {
		t.Errorf("v2 metric %+v", m)
	}
	if e := r.Events["shop.refund"]; len(e.Attrs) != 1 || r.Events["shop.order"] == nil {
		t.Errorf("events %+v", r.Events)
	}
	if a := r.Lookup("shop.priority"); a.valueKind() != "int" {
		t.Errorf("int enum %+v", a)
	}
	if r.Lookup("nope") != nil {
		t.Error("unknown key found")
	}
}

func TestLoadErrors(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, p := range []string{
		write("bad.yaml", "groups: [unclosed"),
		write("v3.yaml", "file_format: definition/3\n"),
		write("empty.yaml", "groups: []\n"),
		filepath.Join(dir, "missing"),
	} {
		if _, err := Load(p); err == nil {
			t.Errorf("%s: no error", p)
		}
	}
	if _, err := Load(); err == nil {
		t.Error("no paths: no error")
	}
	// Other files are skipped.
	write("notes.txt", "x")
	if _, err := Load(write("ok.yml", "groups: [{id: a, type: attribute_group, attributes: [{id: a.b, type: string}]}]")); err != nil {
		t.Error(err)
	}
}

func issues(r *Registry, v *model.View, strict bool) []string {
	var out []string
	r.Check(v, Options{Strict: strict}, func(check, field, detail string) { out = append(out, check+" "+field+": "+detail) })
	return out
}

func view(t *testing.T, fn func(func(*model.View))) *model.View {
	t.Helper()
	var out *model.View
	fn(func(v *model.View) {
		if out == nil {
			out = v
		}
	})
	return out
}

func TestCheckAttributes(t *testing.T) {
	r := load(t)
	sp := tu.Span(1, 2, 0, "op", tracepb.Span_SPAN_KIND_SERVER, 1, false,
		tu.Str("shop.cart.items", "3"), tu.Str("shop.payment.method", "bitcoin"), tu.Int("shop.old_items", 3),
		tu.Str("shop.legacy", "x"), tu.Str("custom.key", "y"),
		&commonpb.KeyValue{Key: "shop.header.x-id", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "a"}}},
		&commonpb.KeyValue{Key: "shop.express", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: true}}},
	)
	sp.Events = []*tracepb.Span_Event{{Name: "shop.order"}, {Name: "other"}}
	v := view(t, func(fn func(*model.View)) { model.WalkTraces(tu.Traces("s", sp), fn) })
	got := issues(r, v, false)
	want := []string{
		"type attributes.shop.cart.items: has type string, want int",
		"deprecated attributes.shop.old_items: is deprecated: use shop.cart.items",
		"deprecated attributes.shop.legacy: is deprecated: Removed, no replacement.",
		"type attributes.shop.header.x-id: has type string, want array",
		"require attributes.shop.cart.items: is required by event shop.order",
	}
	if !slices.Equal(got, want) {
		t.Errorf("not strict:\n%s", strings.Join(got, "\n"))
	}
	strict := issues(r, v, true)
	for _, w := range []string{
		`enum attributes.shop.payment.method: "bitcoin" is not one of card, cash`,
		"unknown attributes.custom.key: is not in the registry",
		"unknown resource.service.name: is not in the registry",
	} {
		if !slices.Contains(strict, w) {
			t.Errorf("strict: no %q in\n%s", w, strings.Join(strict, "\n"))
		}
	}
}

func TestCheckMetricsAndLogs(t *testing.T) {
	r := load(t)
	met := &colmetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{
		Resource: tu.Resource("s"),
		ScopeMetrics: []*metricspb.ScopeMetrics{{Metrics: []*metricspb.Metric{
			{Name: "shop.orders", Unit: "1", Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
				IsMonotonic: false, DataPoints: []*metricspb.NumberDataPoint{{}},
			}}},
			{Name: "shop.checkout.duration", Unit: "s", Data: &metricspb.Metric_ExponentialHistogram{
				ExponentialHistogram: &metricspb.ExponentialHistogram{DataPoints: []*metricspb.ExponentialHistogramDataPoint{{
					Attributes: []*commonpb.KeyValue{tu.Str("shop.payment.method", "card")},
				}}},
			}},
			{Name: "shop.gauge", Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{DataPoints: []*metricspb.NumberDataPoint{{}}}}},
		}}},
	}}}
	var got []string
	model.WalkMetrics(met, func(v *model.View) { got = append(got, issues(r, v, false)...) })
	want := []string{
		"instrument metric.type: is updowncounter, want counter",
		`unit metric.unit: is "1", want "{order}"`,
		"require attributes.shop.region: is required by metric shop.orders",
	}
	if !slices.Equal(got, want) {
		t.Errorf("metrics:\n%s", strings.Join(got, "\n"))
	}
	logs := &collogspb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{
		Resource:  tu.Resource("s"),
		ScopeLogs: []*logspb.ScopeLogs{{LogRecords: []*logspb.LogRecord{{EventName: "shop.refund"}, {EventName: "x"}}}},
	}}}
	got = nil
	model.WalkLogs(logs, func(v *model.View) { got = append(got, issues(r, v, false)...) })
	if !slices.Equal(got, []string{"require attributes.shop.region: is required by event shop.refund"}) {
		t.Errorf("logs: %v", got)
	}
}

func TestStore(t *testing.T) {
	var nilStore *Store
	if nilStore.Get() != nil || nilStore.Info().Loaded {
		t.Error("nil store")
	}
	s := &Store{}
	if err := s.Set(nil); err != nil || s.Get() != nil || len(s.Info().Paths) != 0 {
		t.Fatal("empty store")
	}
	if err := s.Set([]string{testdata}); err != nil || s.Get() == nil {
		t.Fatal(err)
	}
	reg := s.Get()
	if err := s.Set([]string{testdata}); err != nil || s.Get() != reg {
		t.Error("same paths reload the registry")
	}
	if err := s.Set([]string{"/nope"}); err == nil || s.Get() != reg {
		t.Error("a bad path replaced the registry")
	}
	if i := s.Info(); !i.Loaded || i.Summary.Metrics != 2 || i.Paths[0] != testdata {
		t.Errorf("info %+v", i)
	}
	if err := s.Set(nil); err != nil || s.Get() != nil {
		t.Error("not removed")
	}
}

// TestLoadSymlink loads a registry through a symbolic link to its folder,
// as a mounted volume can be.
func TestLoadSymlink(t *testing.T) {
	abs, err := filepath.Abs(testdata)
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "registry")
	if err := os.Symlink(abs, link); err != nil {
		t.Skip(err)
	}
	r, err := Load(link)
	if err != nil {
		t.Fatal(err)
	}
	if s := r.Summary(); s.Files != 2 || s.Attributes != 7 {
		t.Fatalf("summary %+v", s)
	}
}

// A reference without a requirement level keeps the level of the group
// that it extends.
func TestInheritedLevel(t *testing.T) {
	p := filepath.Join(t.TempDir(), "r.yaml")
	if err := os.WriteFile(p, []byte(`groups:
  - id: base
    type: attribute_group
    attributes:
      - {id: a.one, type: string, requirement_level: required}
      - {id: a.two, type: string, requirement_level: required}
  - id: metric.m
    type: metric
    metric_name: m
    extends: base
    attributes:
      - {ref: a.one, note: more text}
      - {ref: a.two, requirement_level: opt_in}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Metrics["m"].Attrs; len(got) != 2 || got[0].Level != LevelRequired || got[1].Level != LevelOptIn {
		t.Errorf("%+v", got)
	}
}
