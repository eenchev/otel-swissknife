package parity

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"go.yaml.in/yaml/v3"
)

// difference is an accepted difference between the two deployments.
type difference struct {
	Scenario string `yaml:"scenario"`
	// Field is the path of the values that differ; * matches one part.
	Field string `yaml:"field"`
	// Gap is the number in the parity report, or by-design.
	Gap    string `yaml:"gap"`
	Reason string `yaml:"reason"`
}

func allowed(t *testing.T) []difference {
	t.Helper()
	b, err := os.ReadFile("testdata/parity-allowed.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var out []difference
	if err := yaml.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	for _, d := range out {
		if d.Scenario == "" || d.Field == "" || d.Gap == "" || d.Reason == "" {
			t.Fatalf("parity-allowed.yaml: %+v needs scenario, field, gap and reason", d)
		}
	}
	return out
}

// TestParity runs each scenario on a standalone process and on a cluster,
// and compares the results. A difference must be in
// testdata/parity-allowed.yaml; an entry with no difference left fails too.
func TestParity(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("runs the real binary: not with -short, and the race detector does not see it")
	}
	known := allowed(t)
	for _, d := range known {
		if !slices.ContainsFunc(scenarios, func(s scenario) bool { return s.name == d.Scenario }) {
			t.Errorf("parity-allowed.yaml names the unknown scenario %q", d.Scenario)
		}
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			t.Parallel()
			var alone, cluster map[string]any
			t.Run("run", func(t *testing.T) {
				t.Run("standalone", func(t *testing.T) { t.Parallel(); alone = flat(t, sc.run(newStandalone(t))) })
				t.Run("cluster", func(t *testing.T) { t.Parallel(); cluster = flat(t, sc.run(newClusterOf(t, max(sc.analyzers, 1)))) })
			})
			if !t.Failed() {
				for _, p := range judge(sc.name, alone, cluster, known) {
					t.Error(p)
				}
			}
		})
	}
}

// judge lists the problems of a scenario: the differences that are not
// allowed, and the allowed ones that are gone.
func judge(name string, alone, cluster map[string]any, known []difference) []string {
	used := make([]bool, len(known))
	var out []string
	for _, f := range diffFields(alone, cluster) {
		ok := false
		for i, d := range known {
			if m, _ := path.Match(d.Field, f); m && d.Scenario == name {
				ok, used[i] = true, true
			}
		}
		if !ok {
			out = append(out, fmt.Sprintf("%s differs: standalone %v, cluster %v", f, show(alone, f), show(cluster, f)))
		}
	}
	for i, d := range known {
		if d.Scenario == name && !used[i] {
			out = append(out, fmt.Sprintf("%s (%s) has no difference any more: remove it from parity-allowed.yaml", d.Field, d.Gap))
		}
	}
	return out
}

func show(m map[string]any, f string) any {
	if v, ok := m[f]; ok {
		return v
	}
	return "nothing"
}

func diffFields(a, b map[string]any) []string {
	var out []string
	for k, v := range a {
		if w, ok := b[k]; !ok || !reflect.DeepEqual(v, w) {
			out = append(out, k)
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// flat makes a result a map from the path of each value to the value.
func flat(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var tree any
	if err := json.Unmarshal(b, &tree); err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	var walk func(at string, v any)
	walk = func(at string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, e := range x {
				walk(path.Join(at, k), e)
			}
		case []any:
			for i, e := range x {
				walk(path.Join(at, strconv.Itoa(i)), e)
			}
		default:
			out[at] = v
		}
	}
	walk("", tree)
	return out
}

func TestJudge(t *testing.T) {
	a := flat(t, map[string]any{"code": 200, "items": []int{1, 2}, "same": "x"})
	b := flat(t, map[string]any{"code": 400, "items": []int{1}, "same": "x"})
	known := []difference{
		{Scenario: "s", Field: "code", Gap: "G1"}, {Scenario: "s", Field: "same", Gap: "G2"}, {Scenario: "other", Field: "x"},
	}
	got := judge("s", a, b, known)
	want := []string{
		"items/1 differs: standalone 2, cluster nothing",
		"same (G2) has no difference any more: remove it from parity-allowed.yaml",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	known[1].Field = "items/*"
	if got := judge("s", a, b, known); len(got) != 0 {
		t.Errorf("all allowed: %q", got)
	}
}
