package lint

import (
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Change is a version-specific change of a component or an option, from
// catalog/changes.yaml. Key is a dotted path in the component's config,
// empty for the component itself.
type Change struct {
	Kind       string `yaml:"kind"`
	Type       string `yaml:"type"`
	Key        string `yaml:"key,omitempty"`
	Deprecated string `yaml:"deprecated,omitempty"`
	Removed    string `yaml:"removed,omitempty"`
	Message    string `yaml:"message"`
}

func changes() []Change {
	b, err := catalogFS.ReadFile("catalog/changes.yaml")
	if err != nil {
		return nil
	}
	var out struct {
		Changes []Change `yaml:"changes"`
	}
	_ = yaml.Unmarshal(b, &out)
	return out.Changes
}

// LintFor checks a Collector config, and also checks each component and
// known option against the catalog of the target. An empty target is Lint.
func LintFor(src string, t Target) ([]Diagnostic, error) {
	if t == (Target{}) {
		return Lint(src), nil
	}
	if err := ValidTarget(t); err != nil {
		return nil, err
	}
	ds := Lint(src)
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil || len(doc.Content) == 0 {
		return ds, nil //nolint:nilerr // Lint already reports the YAML error.
	}
	cats, _ := Catalogs()
	tc := &targetCheck{linter: linter{lines: strings.Split(src, "\n")}, t: t, cat: cats[t.Distribution], all: cats}
	tc.run(expand(doc.Content[0]))
	ds = append(ds, tc.out...)
	sortDiags(ds)
	return slices.Compact(ds), nil
}

type targetCheck struct {
	linter
	t   Target
	cat *Catalog
	all map[string]*Catalog
}

func (c *targetCheck) run(root *yaml.Node) {
	signals := pipelineSignals(root)
	for _, kind := range []string{secReceivers, secProcessors, secExporters, secConnectors, secExtensions} {
		_, v := get(root, kind)
		for _, p := range pairs(v) {
			typ := componentType(p[0].Value)
			c.component(kind, typ, p[0], signals[kind+":"+p[0].Value])
			c.options(kind, typ, p[1])
		}
	}
}

// component checks that the target has the component and supports the
// signals of the pipelines that use it.
func (c *targetCheck) component(kind, typ string, k *yaml.Node, sigs []string) {
	if r, ok := c.cat.at(kind, typ, c.t.Version); ok {
		c.stability(kind, typ, k, r, sigs)
		return
	}
	if alias := c.aliasOf(kind, typ); alias != "" {
		c.diag(Warning, k, "%s: %q is an old name of the %s %q; use %q", c.t, typ, single(kind), alias, alias)
		return
	}
	c.missing(kind, typ, k)
}

func single(kind string) string { return strings.TrimSuffix(kind, "s") }

// aliasOf finds the new snake_case name of an old type name, for example
// filelog for file_log or otlphttp for otlp_http.
func (c *targetCheck) aliasOf(kind, typ string) string {
	if kind == secExporters && typ == "otlp" {
		if _, ok := c.cat.at(kind, "otlp_grpc", c.t.Version); ok {
			return "otlp_grpc"
		}
	}
	for name := range c.cat.Components[kind] {
		if name != typ && strings.ReplaceAll(name, "_", "") == typ {
			if _, ok := c.cat.at(kind, name, c.t.Version); ok {
				return name
			}
		}
	}
	return ""
}

func (c *targetCheck) missing(kind, typ string, k *yaml.Node) {
	rs := c.cat.Components[kind][typ]
	switch {
	case len(rs) > 0 && versionLess(c.t.Version, rs[0].From):
		c.diag(Error, k, "%s: the %s %q is not in this version; it was added in %s", c.t, single(kind), typ, rs[0].From)
		return
	case len(rs) > 0:
		c.diag(Error, k, "%s: the %s %q was removed; the last version with it is %s",
			c.t, single(kind), typ, rs[len(rs)-1].To)
		return
	}
	if other := c.otherDistributions(kind, typ); len(other) > 0 {
		c.diag(Error, k, "%s: the %s %q is not in %s; it is in %s", c.t, single(kind), typ, c.t.Distribution,
			strings.Join(other, ", "))
		return
	}
	c.diag(Warning, k, "%s: the %s %q is not in the catalog (a custom build?)", c.t, single(kind), typ)
}

func (c *targetCheck) otherDistributions(kind, typ string) []string {
	var out []string
	for name, cat := range c.all {
		if _, ok := cat.at(kind, typ, c.t.Version); ok && name != c.t.Distribution {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// stability flags a deprecated component, one in development, and a
// signal that it does not support.
func (c *targetCheck) stability(kind, typ string, k *yaml.Node, r Range, sigs []string) {
	levels := map[string]bool{}
	for _, s := range r.Stability {
		levels[s] = true
	}
	for _, sig := range sigs {
		if kind == secConnectors || sig == "profiles" {
			break // connectors have from-to pairs; components do not list profiles
		}
		if _, ok := r.Stability[sig]; !ok {
			c.diag(Error, k, "%s: the %s %q does not support %s", c.t, single(kind), typ, sig)
		}
	}
	switch {
	case levels["Deprecated"]:
		c.diag(Warning, k, "%s: the %s %q is deprecated", c.t, single(kind), typ)
	case levels["Unmaintained"]:
		c.diag(Warning, k, "%s: the %s %q is unmaintained", c.t, single(kind), typ)
	}
}

// options flags the known option changes of the target version.
func (c *targetCheck) options(kind, typ string, cfg *yaml.Node) {
	for _, ch := range changes() {
		if ch.Kind != kind || ch.Type != typ || ch.Key == "" {
			continue
		}
		k := lookupKey(cfg, ch.Key)
		if k == nil {
			continue
		}
		switch {
		case ch.Removed != "" && !versionLess(c.t.Version, ch.Removed):
			c.diag(Error, k, "%s does not accept %s.%s: %s", c.t, typ, ch.Key, ch.Message)
		case ch.Deprecated != "" && !versionLess(c.t.Version, ch.Deprecated):
			c.diag(Warning, k, "%s: %s.%s is deprecated: %s", c.t, typ, ch.Key, ch.Message)
		}
	}
}

// lookupKey finds the key node of a dotted path in a mapping.
func lookupKey(n *yaml.Node, dotted string) *yaml.Node {
	parts := strings.Split(dotted, ".")
	for i, p := range parts {
		k, v := get(n, p)
		if k == nil {
			return nil
		}
		if i == len(parts)-1 {
			return k
		}
		n = v
	}
	return nil
}

// pipelineSignals maps "kind:id" to the signals of the pipelines that use
// the component.
func pipelineSignals(root *yaml.Node) map[string][]string {
	out := map[string][]string{}
	_, sv := get(root, "service")
	_, pv := get(sv, "pipelines")
	for _, p := range pairs(pv) {
		sig, _, _ := strings.Cut(p[0].Value, "/")
		for _, role := range []string{secReceivers, secProcessors, secExporters} {
			_, list := get(p[1], role)
			if list == nil {
				continue
			}
			for _, n := range list.Content {
				key := role + ":" + n.Value
				if !slices.Contains(out[key], sig) {
					out[key] = append(out[key], sig)
				}
			}
		}
	}
	return out
}

func init() {
	// The changes file must parse: a broken file fails the tests at once.
	if b, err := catalogFS.ReadFile("catalog/changes.yaml"); err == nil {
		var v struct {
			Changes []Change `yaml:"changes"`
		}
		if err := yaml.Unmarshal(b, &v); err != nil {
			panic(fmt.Sprintf("lint: catalog/changes.yaml: %v", err))
		}
	}
}
