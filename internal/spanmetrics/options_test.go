package spanmetrics

import (
	"strings"
	"testing"
)

func traceSpans() []Span {
	res := map[string]any{"service.name": "shop", "k8s.pod.name": "p1", "host.name": "a"}
	ms := int64(1_000_000)
	return []Span{
		{
			Name: "root", Kind: "server", Status: "ERROR", DurationMs: 100, Resource: res,
			Attrs:   map[string]any{"http.route": "/a", "k8s.pod.name": "span"},
			TraceID: "01", SpanID: "01", Start: 0, End: 100 * ms,
			Events: []Event{{Name: "exception", Attrs: map[string]any{"exception.type": "IO", "host.name": "ev"}}, {Name: "log"}},
		},
		{Name: "a", Kind: "client", DurationMs: 50, Resource: res, TraceID: "01", SpanID: "02", ParentID: "01", Start: 10 * ms, End: 60 * ms},
		{Name: "b", Kind: "client", DurationMs: 50, Resource: res, TraceID: "01", SpanID: "03", ParentID: "01", Start: 40 * ms, End: 90 * ms},
		{Name: "odd", Resource: res, TraceID: "02", SpanID: "01", Start: 9, End: 4},
	}
}

func TestOptions(t *testing.T) {
	two := 1
	st := Settings{
		Dimensions:        []Dimension{{Glob: "k8s.*.name"}},
		CallsDimensions:   []Dimension{{Name: "http.route"}},
		ExcludeDimensions: []string{DimInstance},
		Histogram:         Histogram{SelfTime: true, Dimensions: []Dimension{{Name: "host.name"}}},
		Events:            Events{Enabled: true, Dimensions: []Dimension{{Name: "exception.type"}, {Glob: "host.*"}}},
		Exemplars:         Exemplars{Enabled: true, MaxPerDataPoint: &two},
	}
	res, err := Compute(traceSpans(), st, 0)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Dimensions, ",") != "service.name,span.name,span.kind,status.code,http.route,k8s.pod.name" {
		t.Errorf("calls dimensions %v", res.Dimensions)
	}
	if res.Duration == nil || res.SelfTime == nil || res.Events == nil || res.Series[0].BucketCounts != nil {
		t.Fatalf("tables %+v", res)
	}
	for _, s := range res.Series {
		if *s.Values[1] == "root" && (*s.Values[5] != "span" || len(s.Exemplars) != 1) {
			t.Errorf("root %v %+v", s.Values, s.Exemplars)
		}
	}
	self := map[string]float64{}
	for _, s := range res.SelfTime.Series {
		self[*s.Values[1]] = s.Sum
	}
	if self["root"] != 20 || self["a"] != 50 || len(self) != 3 {
		t.Errorf("self time %v", self)
	}
	if res.Events.SeriesCount != 2 || res.Events.Series[0].Calls != 1 {
		t.Errorf("events %+v", res.Events)
	}
	for _, want := range []string{"calls_dimensions", "self_time: true", "glob: k8s.*.name", "events:", "max_per_data_point: 1"} {
		if !strings.Contains(res.YAML, want) {
			t.Errorf("yaml has no %q:\n%s", want, res.YAML)
		}
	}
	off, err := Compute(traceSpans(), Settings{Histogram: Histogram{Disable: true}}, 0)
	if err != nil || off.DurationMetric != "" || off.Duration != nil || !strings.Contains(off.YAML, "disable: true") {
		t.Errorf("disabled: %+v %v", off, err)
	}
}

func TestSelfTimeIncomplete(t *testing.T) {
	sp := traceSpans()[:2]
	sp[1].ParentID = "09" // a root and a missing parent: not complete
	res, err := Compute(sp, Settings{Histogram: Histogram{SelfTime: true}}, 0)
	if err != nil || res.SelfTime.SeriesCount != 0 {
		t.Errorf("self time %+v %v", res.SelfTime, err)
	}
	dup := traceSpans()[:2]
	dup[1].SpanID = "01"
	if res, _ := Compute(dup, Settings{Histogram: Histogram{SelfTime: true}}, 0); res.SelfTime.SeriesCount != 0 {
		t.Errorf("duplicate span ids: %+v", res.SelfTime)
	}
}

func TestOptionErrors(t *testing.T) {
	neg, def := -1, "x"
	for want, st := range map[string]Settings{
		"both name":             {Dimensions: []Dimension{{Name: "a", Glob: "b"}}},
		"no name or glob":       {CallsDimensions: []Dimension{{}}},
		"two times":             {Dimensions: []Dimension{{Name: "a"}, {Name: "a"}}},
		"default dimension":     {Dimensions: []Dimension{{Name: DimInstance}}},
		"cannot have a default": {Dimensions: []Dimension{{Glob: "a.*", Default: &def}}},
		"bad glob":              {Dimensions: []Dimension{{Glob: "a.["}}},
		"a glob matches":        {Histogram: Histogram{Dimensions: []Dimension{{Glob: "span.*"}}}},
		"events":                {Events: Events{Enabled: true}},
		"max_per_data_point":    {Exemplars: Exemplars{MaxPerDataPoint: &neg}},
	} {
		if _, err := Compute(nil, st, 0); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}
