package lint

import (
	"embed"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
)

// Catalog is the component metadata of one Collector distribution over a
// window of releases (docs/collector-compatibility.md). tools/catalog
// makes it from `otelcol components`.
type Catalog struct {
	Distribution string   `json:"distribution"`
	Versions     []string `json:"versions"` // oldest first
	// Components maps a kind (receivers, processors, exporters,
	// connectors, extensions) and a type to the version ranges that have
	// it, oldest first.
	Components map[string]map[string][]Range `json:"components"`
}

// Range is a run of releases with the same stability of a component.
type Range struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Stability maps a signal (or a connector's from-to pair, or
	// "extension") to its level: Development, Alpha, Beta, Stable,
	// Deprecated or Unmaintained.
	Stability map[string]string `json:"stability"`
}

// Sort orders the versions.
func (c *Catalog) Sort() {
	sort.Slice(c.Versions, func(i, j int) bool { return versionLess(c.Versions[i], c.Versions[j]) })
}

// Target is the Collector that a config is checked for.
type Target struct {
	Distribution string `json:"distribution"`
	Version      string `json:"version"`
}

func (t Target) String() string { return t.Distribution + " " + t.Version }

//go:embed catalog/*.json catalog/changes.yaml
var catalogFS embed.FS

var (
	catalogOnce sync.Once
	catalogs    map[string]*Catalog
	errCatalog  error
)

// Catalogs returns the embedded catalogs by distribution.
func Catalogs() (map[string]*Catalog, error) {
	catalogOnce.Do(func() {
		catalogs = map[string]*Catalog{}
		files, err := catalogFS.ReadDir("catalog")
		if err != nil {
			errCatalog = err
			return
		}
		for _, f := range files {
			if path.Ext(f.Name()) != ".json" {
				continue
			}
			b, err := catalogFS.ReadFile("catalog/" + f.Name())
			if err != nil {
				errCatalog = err
				return
			}
			var c Catalog
			if err := json.Unmarshal(b, &c); err != nil {
				errCatalog = fmt.Errorf("catalog %s: %w", f.Name(), err)
				return
			}
			catalogs[c.Distribution] = &c
		}
	})
	return catalogs, errCatalog
}

// Distributions lists the distributions and their versions, newest first.
func Distributions() []Target {
	cats, _ := Catalogs()
	names := make([]string, 0, len(cats))
	for n := range cats {
		names = append(names, n)
	}
	slices.Sort(names)
	var out []Target
	for _, n := range names {
		vs := cats[n].Versions
		for i := len(vs) - 1; i >= 0; i-- {
			out = append(out, Target{Distribution: n, Version: vs[i]})
		}
	}
	return out
}

// ValidTarget reports whether the catalog has the target.
func ValidTarget(t Target) error {
	cats, err := Catalogs()
	if err != nil {
		return err
	}
	c, ok := cats[t.Distribution]
	if !ok {
		return fmt.Errorf("unknown distribution %q", t.Distribution)
	}
	if !slices.Contains(c.Versions, t.Version) {
		return fmt.Errorf("%s has no version %q in the catalog (it has %s to %s)",
			t.Distribution, t.Version, c.Versions[0], c.Versions[len(c.Versions)-1])
	}
	return nil
}

// at returns the range of a component that holds version v.
func (c *Catalog) at(kind, typ, v string) (Range, bool) {
	for _, r := range c.Components[kind][typ] {
		if !versionLess(v, r.From) && !versionLess(r.To, v) {
			return r, true
		}
	}
	return Range{}, false
}

// versionLess compares x.y.z versions.
func versionLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := range min(len(pa), len(pb)) {
		var x, y int
		_, _ = fmt.Sscan(pa[i], &x)
		_, _ = fmt.Sscan(pb[i], &y)
		if x != y {
			return x < y
		}
	}
	return len(pa) < len(pb)
}
