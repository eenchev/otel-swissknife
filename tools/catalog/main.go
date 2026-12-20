// Command catalog makes the Collector compatibility catalog
// (internal/lint/catalog) from the `otelcol components` output of each
// release. See docs/collector-compatibility.md.
//
//	go run ./tools/catalog -in DIR -out internal/lint/catalog [-versions "V1 V2 ..."]
//
// With -versions, the catalog has only these versions of DIR.
// DIR holds one file DISTRIBUTION-VERSION.yaml per release, for example
// otelcol-contrib-0.167.0.yaml.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// catalog and rng have the JSON form of catalog and rng. The
// lint tests load each catalog file, so the two stay the same.
type catalog struct {
	Distribution string                      `json:"distribution"`
	Versions     []string                    `json:"versions"`
	Components   map[string]map[string][]rng `json:"components"`
}

type rng struct {
	From      string            `json:"from"`
	To        string            `json:"to"`
	Stability map[string]string `json:"stability"`
}

var fileName = regexp.MustCompile(`^(.+)-(\d+\.\d+\.\d+)\.yaml$`)

type components struct {
	Receivers  []component `yaml:"receivers"`
	Processors []component `yaml:"processors"`
	Exporters  []component `yaml:"exporters"`
	Connectors []component `yaml:"connectors"`
	Extensions []component `yaml:"extensions"`
}

type component struct {
	Name      string            `yaml:"name"`
	Stability map[string]string `yaml:"stability"`
}

func (c components) kinds() map[string][]component {
	return map[string][]component{
		"receivers": c.Receivers, "processors": c.Processors, "exporters": c.Exporters,
		"connectors": c.Connectors, "extensions": c.Extensions,
	}
}

func main() {
	in := flag.String("in", "", "directory of DISTRIBUTION-VERSION.yaml files")
	out := flag.String("out", "internal/lint/catalog", "output directory")
	versions := flag.String("versions", "", "space-separated versions to take from DIR (default: all)")
	flag.Parse()
	cats, err := build(*in, strings.Fields(*versions))
	if err != nil {
		log.Fatal(err)
	}
	for name, c := range cats {
		b, err := json.MarshalIndent(c, "", " ")
		if err != nil {
			log.Fatal(err)
		}
		file := filepath.Join(*out, name+".json")
		//nolint:gosec // a tracked source file, readable by all
		if err := os.WriteFile(file, append(b, '\n'), 0o644); err != nil {
			log.Fatal(err)
		}
	}
}

// build reads the files of dir. A non-empty keep limits the versions.
func build(dir string, keep []string) (map[string]*catalog, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	cats := map[string]*catalog{}
	for _, f := range files {
		m := fileName.FindStringSubmatch(f.Name())
		if len(m) < 3 || (len(keep) > 0 && !slices.Contains(keep, m[2])) {
			continue
		}
		var c components
		b, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			return nil, err
		}
		if err := yaml.Unmarshal(b, &c); err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name(), err)
		}
		cat := cats[m[1]]
		if cat == nil {
			cat = &catalog{Distribution: m[1], Components: map[string]map[string][]rng{}}
			cats[m[1]] = cat
		}
		add(cat, m[2], c)
	}
	return cats, nil
}

// add puts one release in the catalog. The versions must come in order:
// os.ReadDir sorts the names, and all versions of the window have the
// same number of digits.
func add(cat *catalog, version string, c components) {
	cat.Versions = append(cat.Versions, version)
	for kind, list := range c.kinds() {
		if cat.Components[kind] == nil {
			cat.Components[kind] = map[string][]rng{}
		}
		for _, comp := range list {
			st := map[string]string{}
			for sig, s := range comp.Stability {
				if s != "" && !strings.EqualFold(s, "Undefined") {
					st[sig] = s
				}
			}
			rs := cat.Components[kind][comp.Name]
			prev := len(cat.Versions) - 2
			if n := len(rs); n > 0 && prev >= 0 && rs[n-1].To == cat.Versions[prev] && sameStability(rs[n-1].Stability, st) {
				rs[n-1].To = version
			} else {
				rs = append(rs, rng{From: version, To: version, Stability: st})
			}
			cat.Components[kind][comp.Name] = rs
		}
	}
}

func sameStability(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	keys := make([]string, 0, len(a))
	for k := range a {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if a[k] != b[k] {
			return false
		}
	}
	return true
}
