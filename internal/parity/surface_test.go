package parity

import (
	"bufio"
	"encoding/json"
	"flag"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/config"
)

var update = flag.Bool("update", false, "write testdata/standalone-surface.txt")

const surfaceFile = "testdata/standalone-surface.txt"

// surface is the set of the things that a user can use in the standalone
// role, one line each: "api GET /captures", "config storage.type".
type surface map[string]bool

func (s surface) add(parts ...string) { s[strings.Join(parts, " ")] = true }

func (s surface) lines() []string {
	out := make([]string, 0, len(s))
	for l := range s {
		out = append(out, l)
	}
	slices.Sort(out)
	return out
}

// TestStandaloneSurface keeps testdata/standalone-surface.txt up to date.
// CI compares the file with the one of the main branch
// (tools/check-surface.sh): a line that goes away needs a reason.
func TestStandaloneSurface(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the real binary")
	}
	s := surface{}
	d := newStandalone(t)
	addAPI(t, s)
	addConfig(s, reflect.TypeFor[config.Config](), "", nil)
	addUI(t, s)
	addFlags(t, s)
	addMetrics(t, s, d)
	for _, name := range toolNames(t, mcpClient(t, d.api)) {
		s.add("mcp", name)
	}
	kinds := map[string]int{}
	for l := range s {
		k, _, _ := strings.Cut(l, " ")
		kinds[k]++
	}
	for _, k := range []string{"api", "param", "request", "response", "config", "ui", "flag", "metric", "metric-group", "mcp"} {
		if kinds[k] < 5 {
			t.Errorf("only %d %s lines: the test does not find them any more", kinds[k], k)
		}
	}
	got := strings.Join(s.lines(), "\n") + "\n"
	if *update {
		if err := os.WriteFile(surfaceFile, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(surfaceFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != got {
		old := surface{}
		for l := range strings.Lines(string(want)) {
			old.add(strings.TrimSpace(l))
		}
		for l := range old {
			if !s[l] {
				t.Errorf("gone: %s", l)
			}
		}
		for l := range s {
			if !old[l] {
				t.Errorf("new: %s", l)
			}
		}
		t.Error("run make surface and commit the file")
	}
}

type schemaNode struct {
	Ref        string                `json:"$ref"`
	Properties map[string]schemaNode `json:"properties"`
	Items      *schemaNode           `json:"items"`
}

// UnmarshalJSON also reads the schema true, which allows any value.
func (n *schemaNode) UnmarshalJSON(b []byte) error {
	if string(b) == "true" {
		return nil
	}
	type plain schemaNode
	return json.Unmarshal(b, (*plain)(n))
}

type content map[string]struct {
	Schema schemaNode `json:"schema"`
}

type apiDoc struct {
	Paths map[string]map[string]struct {
		Parameters []struct {
			Name string `json:"name"`
		} `json:"parameters"`
		RequestBody struct {
			Content content `json:"content"`
		} `json:"requestBody"`
		Responses map[string]struct {
			Content content `json:"content"`
		} `json:"responses"`
	} `json:"paths"`
	Components struct {
		Schemas map[string]schemaNode `json:"schemas"`
	} `json:"components"`
}

// addAPI adds the operations with their parameters and fields. The names
// of the schemas are not there: they are names of Go types.
func addAPI(t *testing.T, s surface) {
	t.Helper()
	b, err := os.ReadFile("../../api/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc apiDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	for path, ops := range doc.Paths {
		if strings.HasPrefix(path, "/api/v1/cluster") {
			continue // only Main
		}
		for method, op := range ops {
			at := strings.ToUpper(method) + " " + path
			s.add("api", at)
			for _, p := range op.Parameters {
				s.add("param", at, p.Name)
			}
			for _, c := range op.RequestBody.Content {
				doc.fields(c.Schema, "", nil, func(f string) { s.add("request", at, f) })
			}
			for _, c := range op.Responses["200"].Content {
				doc.fields(c.Schema, "", nil, func(f string) { s.add("response", at, f) })
			}
		}
	}
}

// fields calls add with the path of each field, at most three deep: deeper
// ones are mostly the config, which has its own lines.
func (d apiDoc) fields(n schemaNode, at string, refs []string, add func(string)) {
	if name, ok := strings.CutPrefix(n.Ref, "#/components/schemas/"); ok {
		if slices.Contains(refs, name) {
			return
		}
		d.fields(d.Components.Schemas[name], at, append(slices.Clone(refs), name), add)
	}
	if n.Items != nil {
		d.fields(*n.Items, at, refs, add)
	}
	for k, p := range n.Properties {
		f := strings.TrimPrefix(at+"."+k, ".")
		add(f)
		if strings.Count(f, ".") < 2 {
			d.fields(p, f, refs, add)
		}
	}
}

// addConfig adds the YAML keys of the config type.
func addConfig(s surface, t reflect.Type, at string, seen []reflect.Type) {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Map {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || slices.Contains(seen, t) {
		return
	}
	seen = append(slices.Clone(seen), t)
	for i := range t.NumField() {
		f := t.Field(i)
		name, opts, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		switch {
		case !f.IsExported() || name == "-":
		case at == "" && slices.Contains([]string{"shared_storage", "analyzer", "cluster"}, name): // not standalone
		case opts == "inline":
			addConfig(s, f.Type, at, seen)
		case name != "":
			key := strings.TrimPrefix(at+"."+name, ".")
			s.add("config", key)
			addConfig(s, f.Type, key, seen)
		}
	}
}

// uiParts say how the pages of the UI name their views in the source.
var uiParts = []struct {
	kind, file string
	re         *regexp.Regexp
}{
	{"page", "app.tsx", regexp.MustCompile(`case "([a-z-]+)":`)},
	{"view", "components/sidebar.tsx", regexp.MustCompile(`key: "([a-z-]+)"`)},
	{"insight", "pages/insights.tsx", regexp.MustCompile(`(?:key: |run\()"([a-z-]+)"`)},
	{"pipeline", "pages/pipelineStages.ts", regexp.MustCompile(`STAGES = \[(.*)\]`)},
}

func addUI(t *testing.T, s surface) {
	t.Helper()
	for _, p := range uiParts {
		b, err := os.ReadFile("../../web/src/" + p.file)
		if err != nil {
			t.Fatal(err)
		}
		found := p.re.FindAllStringSubmatch(string(b), -1)
		if len(found) == 0 {
			t.Errorf("no %s in %s: change uiParts", p.kind, p.file)
		}
		for _, f := range found {
			for v := range strings.SplitSeq(f[1], ", ") {
				if v = strings.Trim(v, `"`); v != "cluster" {
					s.add("ui", p.kind, v)
				}
			}
		}
	}
}

func addFlags(t *testing.T, s surface) {
	t.Helper()
	bin, err := binary()
	if err != nil {
		t.Fatal(err)
	}
	out, _ := exec.CommandContext(t.Context(), bin, "-h").CombinedOutput() // the exit code is not 0 with -h
	for _, f := range regexp.MustCompile(`(?m)^ {2}-([a-z-]+)`).FindAllStringSubmatch(string(out), -1) {
		s.add("flag", f[1])
	}
}

// addMetrics adds the metric groups, and the own metrics that a new process
// has before any traffic.
func addMetrics(t *testing.T, s surface, d *deployment) {
	t.Helper()
	for _, g := range config.MetricGroups {
		s.add("metric-group", g.Name)
	}
	code, body := request(t, http.MethodGet, d.api+"/metrics", nil)
	if code != http.StatusOK {
		t.Fatalf("/metrics: %d", code)
	}
	for sc := bufio.NewScanner(strings.NewReader(string(body))); sc.Scan(); {
		if name, ok := strings.CutPrefix(sc.Text(), "# TYPE "); ok && strings.HasPrefix(name, "otel_swissknife_") {
			s.add("metric", strings.Fields(name)[0])
		}
	}
}

func TestCheckSurface(t *testing.T) {
	dir := t.TempDir()
	check := func(before, now, removed string) string {
		t.Helper()
		args := append(make([]string, 0, 4), "../../tools/check-surface.sh")
		for i, text := range []string{before, now, removed} {
			f := filepath.Join(dir, strconv.Itoa(i))
			if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			args = append(args, f)
		}
		out, err := exec.CommandContext(t.Context(), "sh", args...).CombinedOutput()
		if ok := strings.Contains(string(out), "nothing was removed"); ok != (err == nil) {
			t.Errorf("%v: %s", err, out)
		}
		return string(out)
	}
	const before = "api GET /a\napi GET /b\nparam GET /b x\nparam GET /b y\n"
	for name, c := range map[string]struct{ now, removed, want string }{
		"the same":       {before, "", "nothing was removed"},
		"a new line":     {before + "api GET /c\n", "# text\n", "nothing was removed"},
		"a removed line": {"api GET /b\nparam GET /b x\nparam GET /b y\n", "", "removed from the standalone role: api GET /a\n"},
		"all removed":    {"", "", "removed from the standalone role: api GET /a\n"},
		"with a reason":  {"api GET /a\n", "api GET /b # moved\nparam GET /b * # moved\n", "nothing was removed"},
		"no reason":      {before, "api GET /b\n", "no reason: api GET /b"},
	} {
		if got := check(before, c.now, c.removed); !strings.Contains(got, c.want) {
			t.Errorf("%s: %s", name, got)
		}
	}
}
