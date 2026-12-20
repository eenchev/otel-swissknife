// Command schema makes the Collector field schemas (internal/lint/catalog/
// schema.json) from the config.schema.yaml files that mdatagen writes in
// the Collector sources. It reads two source trees (git clones of
// opentelemetry-collector and opentelemetry-collector-contrib at one
// release tag). It does not build or import the Collector. See
// docs/collector-lint.md.
//
//	go run ./tools/schema -core DIR -contrib DIR -version 0.167.0 -out internal/lint/catalog/schema.json
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// schema is the JSON form of lint.Schema: the lint tests load the file.
type schema struct {
	Version    string           `json:"version"`
	Components map[string]*node `json:"components"`
	// Aliases maps a deprecated component type to its new type.
	Aliases map[string]string `json:"aliases"`
	Defs    map[string]*node  `json:"defs"`
}

// node is one value of a config. Only the parts that the lint uses stay.
type node struct {
	Type       string           `json:"type,omitempty"`
	Format     string           `json:"format,omitempty"`
	Properties map[string]*node `json:"properties,omitempty"`
	// Values is the schema of each value of a map (additionalProperties).
	Values *node   `json:"values,omitempty"`
	Items  *node   `json:"items,omitempty"`
	Enum   []any   `json:"enum,omitempty"`
	Ref    string  `json:"ref,omitempty"`
	AllOf  []*node `json:"all_of,omitempty"`
	// Open is set when the Go code of the package reads the config itself
	// (an Unmarshal method): then other keys and other shapes can be
	// correct.
	Open bool `json:"open,omitempty"`
	// Any is set when the schema does not tell the type.
	Any bool `json:"any,omitempty"`
}

// raw is a config.schema.yaml node.
type raw struct {
	Type       any             `yaml:"type"`
	Format     string          `yaml:"format"`
	Properties map[string]*raw `yaml:"properties"`
	Additional *raw            `yaml:"additionalProperties"`
	Items      *raw            `yaml:"items"`
	Enum       []any           `yaml:"enum"`
	Ref        string          `yaml:"$ref"`
	AllOf      []*raw          `yaml:"allOf"`
	CustomType string          `yaml:"x-customType"`
	Defs       map[string]*raw `yaml:"$defs"`
}

const (
	coreMod    = "go.opentelemetry.io/collector"
	contribMod = "github.com/open-telemetry/opentelemetry-collector-contrib"
	schemaFile = "config.schema.yaml"
)

var classes = map[string]string{
	"receiver": "receivers", "processor": "processors", "exporter": "exporters",
	"extension": "extensions", "connector": "connectors",
}

// gen loads schema files and their references.
type gen struct {
	roots map[string]string // repo name -> directory
	files map[string]*raw   // "repo/dir" -> file; nil when missing
	open  map[string]bool   // "repo/dir" -> the Go code has an Unmarshal method
	out   schema
}

func main() {
	core := flag.String("core", "", "opentelemetry-collector source directory")
	contrib := flag.String("contrib", "", "opentelemetry-collector-contrib source directory")
	version := flag.String("version", "", "the release of the sources, such as 0.167.0")
	out := flag.String("out", "internal/lint/catalog/schema.json", "output file")
	flag.Parse()
	if *core == "" || *contrib == "" || *version == "" {
		log.Fatal("give -core, -contrib and -version")
	}
	g := &gen{
		roots: map[string]string{"core": *core, "contrib": *contrib},
		files: map[string]*raw{}, open: map[string]bool{},
		out: schema{
			Version: *version, Components: map[string]*node{}, Aliases: map[string]string{},
			Defs: map[string]*node{},
		},
	}
	for _, repo := range []string{"core", "contrib"} {
		if err := g.components(repo); err != nil {
			log.Fatal(err)
		}
	}
	b, err := json.Marshal(g.out)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*out, append(b, '\n'), 0o600); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%d components, %d aliases, %d shared definitions\n",
		len(g.out.Components), len(g.out.Aliases), len(g.out.Defs))
}

// meta is the part of metadata.yaml that names a component.
type meta struct {
	Type       string `yaml:"type"`
	Deprecated string `yaml:"deprecated_type"`
	Status     struct {
		Class string `yaml:"class"`
	} `yaml:"status"`
}

// components adds each component of the repo that has a schema file.
func (g *gen) components(repo string) error {
	root := g.roots[repo]
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() && skipDir(rel) {
			return filepath.SkipDir
		}
		if d.Name() != "metadata.yaml" {
			return nil
		}
		b, err := os.ReadFile(p) //nolint:gosec // a file of the source tree
		if err != nil {
			return err
		}
		var m meta
		if yaml.Unmarshal(b, &m) != nil || m.Type == "" || classes[m.Status.Class] == "" {
			return nil //nolint:nilerr // not a component metadata file
		}
		dir := filepath.ToSlash(filepath.Dir(rel))
		n, err := g.file(repo, dir, "")
		if errors.Is(err, errNoSchema) {
			return nil
		}
		if err != nil {
			return err
		}
		key := classes[m.Status.Class] + "/" + m.Type
		if _, dup := g.out.Components[key]; dup {
			return fmt.Errorf("%s: two components %s", p, key)
		}
		g.out.Components[key] = n
		if m.Deprecated != "" {
			g.out.Aliases[classes[m.Status.Class]+"/"+m.Deprecated] = key
		}
		return nil
	})
}

// skipDir leaves out test, tool and vendored trees.
func skipDir(rel string) bool {
	base := filepath.Base(rel)
	return base == "testdata" || base == "internal" || base == "vendor" || rel == "cmd" ||
		strings.HasPrefix(base, ".") && rel != "."
}

// errNoSchema is the error of a missing schema file or definition.
var errNoSchema = errors.New("no schema")

// file gives the node of a definition of the schema file in repo/dir: the
// root when def is "". The error is errNoSchema when the file or the
// definition is missing.
func (g *gen) file(repo, dir, def string) (*node, error) {
	key := repo + "/" + dir
	f, ok := g.files[key]
	if !ok {
		b, err := os.ReadFile(filepath.Join(g.roots[repo], dir, schemaFile))
		switch {
		case os.IsNotExist(err):
		case err != nil:
			return nil, err
		default:
			f = &raw{}
			if err := yaml.Unmarshal(b, f); err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
		}
		g.files[key] = f
		// The schemas of the generated metric and resource attribute
		// settings can miss entries that the Go code has.
		g.open[key] = unmarshals(filepath.Join(g.roots[repo], dir)) || strings.HasSuffix(dir, "internal/metadata")
	}
	if f == nil {
		return nil, errNoSchema
	}
	r := f
	if def != "" {
		if r = f.Defs[def]; r == nil {
			return nil, errNoSchema
		}
	}
	n, err := g.convert(repo, dir, r)
	if n != nil && g.open[key] && (n.Type == "object" || n.Type == "array") {
		n.Open = true
	}
	return n, err
}

// unmarshalFunc finds an Unmarshal(*confmap.Conf) method.
var unmarshalFunc = regexp.MustCompile(`func \([^)]*\) Unmarshal\(\w+ \*confmap\.Conf\)`)

// unmarshals tells if the hand-written Go code of the package decodes a
// config itself. The generated code (generated_*.go) decodes it strictly.
func unmarshals(dir string) bool {
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		n := e.Name()
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") || strings.HasPrefix(n, "generated_") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err == nil && unmarshalFunc.Match(b) && !bytes.Contains(b, []byte("Code generated")) {
			return true
		}
	}
	return false
}

// convert turns a raw node of the file repo/dir into a node.
func (g *gen) convert(repo, dir string, r *raw) (*node, error) {
	if r == nil {
		return &node{Any: true}, nil
	}
	if r.Ref != "" {
		return g.ref(repo, dir, r.Ref)
	}
	n := &node{Format: r.Format, Enum: r.Enum}
	if t, ok := r.Type.(string); ok {
		n.Type = t
	}
	// A custom Go type usually decodes text itself (UnmarshalText), so
	// only a duration keeps its check.
	if n.Type == "" || r.CustomType != "" && r.Format != "duration" && n.Type != "object" && n.Type != "array" {
		return &node{Any: true}, nil
	}
	if err := g.parts(repo, dir, r, n); err != nil {
		return nil, err
	}
	if n.Type == "object" && n.Properties == nil && n.Values == nil && n.AllOf == nil {
		return &node{Any: true}, nil // a struct the schema does not describe
	}
	return n, nil
}

// parts converts the items, map values, all_of parts and properties.
func (g *gen) parts(repo, dir string, r *raw, n *node) error {
	var err error
	if n.Type == "array" {
		if n.Items, err = g.convert(repo, dir, r.Items); err != nil {
			return err
		}
	}
	if r.Additional != nil {
		if n.Values, err = g.convert(repo, dir, r.Additional); err != nil {
			return err
		}
	}
	for _, a := range r.AllOf {
		c, err := g.convert(repo, dir, a)
		if err != nil {
			return err
		}
		n.AllOf = append(n.AllOf, c)
	}
	if len(r.Properties) > 0 {
		n.Properties = map[string]*node{}
	}
	for k, v := range r.Properties {
		if n.Properties[k], err = g.convert(repo, dir, v); err != nil {
			return err
		}
	}
	return nil
}

// ref resolves a $ref to a shared definition. The forms are "def",
// "./sub.def", "/dir.def" (from the repository root) and "module/dir.def".
func (g *gen) ref(repo, dir, ref string) (*node, error) {
	path, def := "", ref
	if i := strings.LastIndex(ref, "/"); i >= 0 {
		j := strings.Index(ref[i:], ".")
		if j < 0 {
			return &node{Any: true}, nil
		}
		path, def = ref[:i+j], ref[i+j+1:]
	}
	rrepo, rdir := repo, dir
	switch {
	case path == "":
	case strings.HasPrefix(path, "./"):
		rdir = filepath.ToSlash(filepath.Join(dir, path))
	case strings.HasPrefix(path, "/"):
		rdir = strings.TrimPrefix(path, "/")
	case strings.HasPrefix(path, contribMod+"/"):
		rrepo, rdir = "contrib", strings.TrimPrefix(path, contribMod+"/")
	case strings.HasPrefix(path, coreMod+"/"):
		rrepo, rdir = "core", strings.TrimPrefix(path, coreMod+"/")
	default:
		return &node{Any: true}, nil // a module outside the two trees
	}
	key := rrepo + "/" + rdir + "#" + def
	if _, ok := g.out.Defs[key]; !ok {
		g.out.Defs[key] = &node{Any: true} // a reference loop stays open
		n, err := g.file(rrepo, rdir, def)
		if errors.Is(err, errNoSchema) {
			n, err = &node{Any: true}, nil
		}
		if err != nil {
			return nil, err
		}
		g.out.Defs[key] = n
	}
	if g.out.Defs[key].Any {
		return &node{Any: true}, nil
	}
	return &node{Ref: key}, nil
}
