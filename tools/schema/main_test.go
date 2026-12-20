package main

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, root, name, text string) {
	t.Helper()
	p := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestGenerate(t *testing.T) {
	core, contrib := t.TempDir(), t.TempDir()
	write(t, core, "config/confignet/config.schema.yaml", `$defs:
  addr_config:
    type: object
    properties:
      endpoint: {type: string}
`)
	write(t, core, "receiver/foo/metadata.yaml", "type: foo\ndeprecated_type: oldfoo\nstatus:\n  class: receiver\n")
	write(t, core, "receiver/foo/config.schema.yaml", `type: object
properties:
  timeout: {type: string, format: duration}
  level: {type: string, x-customType: zapcore.Level}
  local: {$ref: local_def}
  sub: {$ref: ./internal/metadata.metrics_config}
  ext: {$ref: github.com/elsewhere/mod.config}
  labels: {type: object, additionalProperties: {type: string}}
  list: {type: array, items: {type: integer}}
allOf:
  - $ref: go.opentelemetry.io/collector/config/confignet.addr_config
$defs:
  local_def:
    type: object
    properties:
      a: {type: boolean}
`)
	write(t, core, "receiver/foo/internal/metadata/config.schema.yaml", `$defs:
  metrics_config:
    type: object
    properties:
      m: {type: object, properties: {enabled: {type: boolean}}}
`)
	write(t, contrib, "processor/bar/metadata.yaml", "type: bar\nstatus:\n  class: processor\n")
	write(t, contrib, "processor/bar/config.schema.yaml", "type: object\nallOf:\n  - $ref: /pkg/x.config\n")
	write(t, contrib, "processor/bar/config.go",
		"package bar\nfunc (c *Config) Unmarshal(conf *confmap.Conf) error { return nil }\n")
	write(t, contrib, "pkg/x/config.schema.yaml", "$defs:\n  config:\n    type: object\n    properties:\n      y: {type: integer}\n")
	write(t, contrib, "exporter/nosch/metadata.yaml", "type: nosch\nstatus:\n  class: exporter\n")
	write(t, contrib, "receiver/baz/testdata/metadata.yaml", "type: baz\nstatus:\n  class: receiver\n")

	g := &gen{
		roots: map[string]string{"core": core, "contrib": contrib},
		files: map[string]*raw{}, open: map[string]bool{},
		out: schema{Components: map[string]*node{}, Aliases: map[string]string{}, Defs: map[string]*node{}},
	}
	for _, repo := range []string{"core", "contrib"} {
		if err := g.components(repo); err != nil {
			t.Fatal(err)
		}
	}
	if len(g.out.Components) != 2 || g.out.Aliases["receivers/oldfoo"] != "receivers/foo" {
		t.Fatalf("components %v aliases %v", g.out.Components, g.out.Aliases)
	}
	foo := g.out.Components["receivers/foo"]
	p := foo.Properties
	switch {
	case p["timeout"].Format != "duration", !p["level"].Any, p["local"].Ref != "core/receiver/foo#local_def",
		!p["ext"].Any, p["labels"].Values == nil, p["list"].Items.Type != "integer",
		len(foo.AllOf) != 1 || foo.AllOf[0].Ref != "core/config/confignet#addr_config":
		t.Errorf("foo: %+v", p)
	}
	if d := g.out.Defs["core/receiver/foo/internal/metadata#metrics_config"]; d == nil || !d.Open {
		t.Errorf("metadata def: %+v", d)
	}
	bar := g.out.Components["processors/bar"]
	if !bar.Open || g.out.Defs["contrib/pkg/x#config"] == nil {
		t.Errorf("bar: %+v defs %v", bar, g.out.Defs)
	}
}

func TestDuplicateComponent(t *testing.T) {
	core := t.TempDir()
	for _, d := range []string{"a", "b"} {
		write(t, core, "receiver/"+d+"/metadata.yaml", "type: same\nstatus:\n  class: receiver\n")
		write(t, core, "receiver/"+d+"/config.schema.yaml", "type: object\nproperties:\n  x: {type: string}\n")
	}
	g := &gen{
		roots: map[string]string{"core": core}, files: map[string]*raw{}, open: map[string]bool{},
		out: schema{Components: map[string]*node{}, Aliases: map[string]string{}, Defs: map[string]*node{}},
	}
	if err := g.components("core"); err == nil {
		t.Error("no error for two components of one type")
	}
}
