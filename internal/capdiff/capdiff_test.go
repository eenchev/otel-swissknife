package capdiff

import (
	"strconv"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/model"
)

func metric(name, pod string, extra map[string]any) Item {
	attrs := map[string]any{"pod": pod}
	for k, v := range extra {
		attrs[k] = v
	}
	return Item{
		Name: name, Type: "sum",
		Resource: map[string]any{"service.name": "api"},
		Scope:    map[string]any{"name": "lib", "version": "1.0", "attributes": map[string]any{"x": 1}},
		Attrs:    attrs,
	}
}

func TestCompareMetrics(t *testing.T) {
	a := []Item{
		metric("requests", "p1", map[string]any{"route": "/a"}),
		metric("requests", "p2", map[string]any{"route": "/b"}),
		metric("old", "p1", nil),
		metric("same", "p1", nil),
	}
	b := []Item{
		metric("requests", "p1", nil),
		metric("requests", "p2", nil),
		metric("requests", "p3", nil),
		metric("requests", "p4", map[string]any{"user": []any{"x"}}),
		metric("new", "p1", nil),
		metric("same", "p1", nil),
	}
	b[4].Scope = map[string]any{"name": "other"}
	res := Compare(model.Metrics, a, b)
	if res.NameKind != "metric" || res.A.Items != 4 || res.B.Items != 6 || res.B.Scopes != 2 {
		t.Fatalf("sides %+v %+v", res.A, res.B)
	}
	keys := map[string]Attribute{}
	for _, at := range res.Attributes {
		keys[at.Level+"/"+at.Key] = at
	}
	if r := keys["item/route"]; r.Change != Missing || r.DistinctA != 2 || r.ItemsB != 0 {
		t.Errorf("route %+v", r)
	}
	if r := keys["item/user"]; r.Change != New || r.DistinctB != 1 {
		t.Errorf("user %+v", r)
	}
	if r := keys["item/pod"]; r.Change != Changed || r.Delta != 2 {
		t.Errorf("pod %+v", r)
	}
	if _, ok := keys["resource/service.name"]; ok {
		t.Error("unchanged key listed")
	}
	names := map[string]Name{}
	for _, n := range res.Names {
		names[n.Name] = n
	}
	if n := names["requests"]; n.Change != Changed || n.SeriesA != 2 || n.SeriesB != 4 || n.Delta != 2 ||
		len(n.MissingKeys) != 1 || n.MissingKeys[0] != "route" || len(n.NewKeys) != 1 {
		t.Errorf("requests %+v", n)
	}
	if names["old"].Change != Missing || names["new"].Change != New {
		t.Errorf("names %+v", res.Names)
	}
	if _, ok := names["same"]; ok {
		t.Error("same listed")
	}
	if res.Names[0].Change != Missing {
		t.Errorf("order %+v", res.Names)
	}
	if len(res.Scopes) != 1 || res.Scopes[0].Name != "other" || res.Scopes[0].Change != New {
		t.Errorf("scopes %+v", res.Scopes)
	}
}

func TestCompareLogsUseSeverity(t *testing.T) {
	a := []Item{{Name: "body 1", Type: "INFO"}, {Name: "body 2", Type: "ERROR"}}
	b := []Item{{Name: "body 3", Type: "INFO"}}
	res := Compare(model.Logs, a, b)
	if len(res.Names) != 1 || res.Names[0].Name != "ERROR" || res.Names[0].Change != Missing {
		t.Errorf("names %+v", res.Names)
	}
	if res.Names[0].SeriesA != 0 {
		t.Error("series for logs")
	}
}

func TestNameKind(t *testing.T) {
	for sig, want := range map[model.Signal]string{
		model.Traces: "span name", model.Metrics: "metric", model.Logs: "severity", model.Profiles: "sample type",
	} {
		if got := NameKind(sig); got != want {
			t.Errorf("%s: %s", sig, got)
		}
	}
}

func TestCapsAndTruncate(t *testing.T) {
	a := make([]Item, 0, maxValues+5)
	for i := range maxValues + 5 {
		a = append(a, Item{Name: "span" + strconv.Itoa(i), Attrs: map[string]any{"id": i}})
	}
	res := Compare(model.Traces, a, nil)
	if !res.Truncated || len(res.Names) != MaxRows {
		t.Fatalf("truncated %v %d", res.Truncated, len(res.Names))
	}
	if res.Attributes[0].DistinctA != maxValues || !res.Attributes[0].Capped {
		t.Errorf("cap %+v", res.Attributes[0])
	}
	m := make([]Item, 0, maxSeries+1)
	for i := range maxSeries + 1 {
		m = append(m, metric("big", strconv.Itoa(i), nil))
	}
	res = Compare(model.Metrics, m, m[:1])
	if res.Names[0].SeriesA != maxSeries || !res.Names[0].Capped {
		t.Errorf("series cap %+v", res.Names[0])
	}
}

func TestValueString(t *testing.T) {
	if valueString(map[string]any{"a": 1}) != `{"a":1}` || valueString(2.5) != "2.5" || valueString("x") != "x" {
		t.Error("valueString")
	}
	if valueString([]any{func() {}}) == "" {
		t.Error("unmarshalable value")
	}
}
