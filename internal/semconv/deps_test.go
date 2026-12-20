package semconv

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDependencies(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"otel/manifest.yaml": "schema_url: https://opentelemetry.io/schemas/1.40.0\n",
		"otel/registry.yaml": `file_format: definition/2
attributes:
  - {key: http.route, type: string}
  - {key: http.request.method, type: string}
metrics:
  - {name: http.server.request.duration, instrument: histogram, unit: s,
     attributes: [{ref: http.request.method, requirement_level: required}]}
  - {name: http.client.request.duration, instrument: histogram, unit: s}
events:
  - {name: exception}
spans:
  - {type: http.server, kind: server, attributes: [{ref: http.route, requirement_level: required}]}
  - {type: http.client, kind: client}
`,
		"acme/registry_manifest.yaml": `name: acme
dependencies:
  - name: otel
    schema_url: https://opentelemetry.io/schemas/1.40.0
    registry_path: ../otel
`,
		"acme/acme.yaml": `file_format: definition/2
attributes:
  - {key: acme.tenant, type: string}
metrics:
  - {name: acme.orders, instrument: counter, unit: "{order}",
     attributes: [{ref: http.route, requirement_level: required}, {ref: acme.tenant}]}
imports:
  metrics: [http.server.*]
  spans: [http.server]
`,
	})
	r, err := Load(filepath.Join(dir, "acme"))
	if err != nil {
		t.Fatal(err)
	}
	if r.Lookup("http.route") == nil || r.Lookup("acme.tenant") == nil {
		t.Error("attributes of the dependency are missing")
	}
	names := slices.Sorted(func(yield func(string) bool) {
		for n := range r.Metrics {
			if !yield(n) {
				return
			}
		}
	})
	if !slices.Equal(names, []string{"acme.orders", "http.server.request.duration"}) {
		t.Errorf("metrics %v", names)
	}
	if !slices.Equal(r.SpanIDs(), []string{"http.server"}) || len(r.Events) != 0 {
		t.Errorf("spans %v events %v", r.SpanIDs(), r.Events)
	}
	if m := r.Metrics["acme.orders"]; m.Attrs[0] != (Ref{"http.route", LevelRequired}) {
		t.Errorf("acme.orders %+v", m)
	}
}

func TestDependencyErrors(t *testing.T) {
	dir := t.TempDir()
	dep := func(p string) string {
		return "dependencies: [{schema_url: https://x.example/schemas/1.0.0" + p + "}]\n"
	}
	def := "file_format: definition/2\nattributes: [{key: a.b, type: string}]\n"
	writeFiles(t, dir, map[string]string{
		"loop/manifest.yaml": dep(", registry_path: ."),
		"loop/a.yaml":        def,
		"remote/manifest.yaml": dep(`, registry_path: "` +
			`https://github.com/open-telemetry/semantic-conventions@v1.40.0[model]"`),
		"nopath/manifest.yaml":  dep(""),
		"bad/manifest.yaml":     "dependencies: [unclosed",
		"missing/manifest.yaml": dep(", registry_path: ./nope"),
	})
	for name, want := range map[string]string{
		"loop": "depends on itself", "remote": "is remote", "nopath": "no registry_path",
		"bad": "manifest.yaml", "missing": "nope",
	} {
		_, err := Load(filepath.Join(dir, name))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A chain longer than the limit.
	for i := range maxDepth + 2 {
		writeFiles(t, dir, map[string]string{
			filepath.Join("chain", string(rune('a'+i)), "manifest.yaml"): dep(", registry_path: ../" + string(rune('a'+i+1))),
			filepath.Join("chain", string(rune('a'+i)), "a.yaml"):        def,
		})
	}
	if _, err := Load(filepath.Join(dir, "chain", "a")); err == nil || !strings.Contains(err.Error(), "levels") {
		t.Errorf("chain: %v", err)
	}
}
