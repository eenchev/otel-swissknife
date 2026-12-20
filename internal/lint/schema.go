package lint

import (
	_ "embed" // the field schemas
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"
)

// Schema is the config schema of the Collector components of one release.
// tools/schema makes it from the config.schema.yaml files of the
// Collector sources (docs/collector-lint.md).
type Schema struct {
	Version    string                 `json:"version"`
	Components map[string]*SchemaNode `json:"components"` // "receivers/otlp"
	// Aliases maps a deprecated component type to its new type.
	Aliases map[string]string      `json:"aliases"`
	Defs    map[string]*SchemaNode `json:"defs"`
}

// SchemaNode is the schema of one config value.
type SchemaNode struct {
	Type       string                 `json:"type,omitempty"`
	Format     string                 `json:"format,omitempty"`
	Properties map[string]*SchemaNode `json:"properties,omitempty"`
	Values     *SchemaNode            `json:"values,omitempty"` // of each value of a map
	Items      *SchemaNode            `json:"items,omitempty"`
	Enum       []any                  `json:"enum,omitempty"`
	Ref        string                 `json:"ref,omitempty"`
	AllOf      []*SchemaNode          `json:"all_of,omitempty"`
	// Open is set when the Go code decodes the value itself: other keys
	// and other shapes can be correct.
	Open bool `json:"open,omitempty"`
	Any  bool `json:"any,omitempty"`
}

//go:embed catalog/schema/schema.json
var schemaJSON []byte

var (
	schemaOnce sync.Once
	schema     *Schema
	errSchema  error
)

// FieldSchema gives the embedded field schema.
func FieldSchema() (*Schema, error) {
	schemaOnce.Do(func() {
		s := &Schema{}
		if err := json.Unmarshal(schemaJSON, s); err != nil {
			errSchema = fmt.Errorf("field schema: %w", err)
			return
		}
		schema = s
	})
	return schema, errSchema
}

// fields has the keys of an object: its own and those of its all_of
// parts, with refs resolved.
type fields struct {
	props  map[string]*SchemaNode
	values *SchemaNode
	open   bool
}

// YAML tags of scalars.
const (
	tagStr = "!!str"
	tagInt = "!!int"
)

// maxRefDepth stops a reference loop.
const maxRefDepth = 32

func (s *Schema) resolve(n *SchemaNode) *SchemaNode {
	for i := 0; n != nil && n.Ref != "" && i < maxRefDepth; i++ {
		n = s.Defs[n.Ref]
	}
	if n == nil || n.Ref != "" {
		return &SchemaNode{Any: true}
	}
	return n
}

func (s *Schema) fields(n *SchemaNode, f *fields, depth int) {
	n = s.resolve(n)
	if depth > maxRefDepth || n.Any {
		f.open = true
		return
	}
	f.open = f.open || n.Open
	for k, v := range n.Properties {
		f.props[k] = v
	}
	if n.Values != nil {
		f.values = n.Values
	}
	for _, a := range n.AllOf {
		s.fields(a, f, depth+1)
	}
}

// schemaCheck checks the component configs against the field schema.
type schemaCheck struct {
	*linter
	s *Schema
}

// fieldSchema adds the warnings of the field schema. A finding on a line
// that has a finding already is left out.
func (l *linter) fieldSchema(root *yaml.Node) {
	s, err := FieldSchema()
	if err != nil || s == nil {
		return
	}
	lines := map[int]bool{}
	for _, d := range l.out {
		lines[d.Line] = true
	}
	c := &schemaCheck{linter: &linter{lines: l.lines}, s: s}
	for _, kind := range []string{secReceivers, secProcessors, secExporters, secConnectors, secExtensions} {
		_, comps := get(root, kind)
		for _, p := range pairs(comps) {
			typ, _, _ := strings.Cut(p[0].Value, "/")
			key := kind + "/" + typ
			if a, ok := s.Aliases[key]; ok {
				key = a
			}
			if n := s.Components[key]; n != nil {
				c.value(p[0].Value, n, p[1])
			}
		}
	}
	for _, d := range c.out {
		if !lines[d.Line] {
			l.out = append(l.out, d)
		}
	}
}

// value checks the YAML node v against the schema node n. at names the
// place, such as "otlp: protocols.grpc".
func (c *schemaCheck) value(at string, n *SchemaNode, v *yaml.Node) {
	n = c.s.resolve(n)
	if n.Any || v == nil || v.Tag == "!!null" || hasRef(v) {
		return
	}
	switch n.Type {
	case "object":
		c.object(at, n, v)
	case "array":
		// The Collector splits a string at commas into a list.
		if v.Kind == yaml.ScalarNode && v.Tag == tagStr {
			return
		}
		if v.Kind != yaml.SequenceNode {
			if !n.Open {
				c.want(at, v, "a list")
			}
			return
		}
		for _, item := range v.Content {
			c.value(at+"[]", n.Items, item)
		}
	default:
		c.scalar(at, n, v)
	}
}

func (c *schemaCheck) object(at string, n *SchemaNode, v *yaml.Node) {
	if v.Kind != yaml.MappingNode {
		if !n.Open {
			c.want(at, v, "a mapping")
		}
		return
	}
	f := &fields{props: map[string]*SchemaNode{}}
	c.s.fields(n, f, 0)
	for _, p := range pairs(v) {
		c.key(at, f, p[0], p[0].Value, p[1])
	}
}

// key checks one key of a mapping. The key path a::b is the key a with
// the key b inside.
func (c *schemaCheck) key(at string, f *fields, k *yaml.Node, name string, sub *yaml.Node) {
	name, rest, nested := strings.Cut(name, "::")
	where := at + ": " + name
	if strings.Contains(at, ": ") {
		where = at + "." + name
	}
	prop, ok := f.props[name]
	switch {
	case ok && nested:
		n := c.s.resolve(prop)
		if n.Type == "object" && !n.Any {
			inner := &fields{props: map[string]*SchemaNode{}}
			c.s.fields(n, inner, 0)
			c.key(where, inner, k, rest, sub)
		}
	case ok:
		c.value(where, prop, sub)
	case f.values != nil:
		if !nested {
			c.value(where, f.values, sub)
		}
	case !f.open:
		c.diag(Warning, k, "%s: unknown key %q%s (Collector %s)", at, name, hint(name, f.props), c.s.Version)
	}
}

// scalar checks a value as the Collector decodes it: it does not convert
// between strings, numbers and booleans.
func (c *schemaCheck) scalar(at string, n *SchemaNode, v *yaml.Node) {
	if v.Kind != yaml.ScalarNode {
		c.want(at, v, article(n.Type)+" value")
		return
	}
	if n.Type == "string" && n.Format == "duration" && v.Tag == tagStr {
		if _, err := time.ParseDuration(v.Value); err != nil {
			c.diag(Warning, v, "%s: %q is not a duration, such as 5s or 1m30s (Collector %s)", at, v.Value, c.s.Version)
			return
		}
	}
	ok := scalarOK(n, v)
	if !ok {
		c.want(at, v, article(n.Type))
		return
	}
	if len(n.Enum) > 0 && !slices.ContainsFunc(n.Enum, func(e any) bool { return fmt.Sprint(e) == v.Value }) {
		c.diag(Warning, v, "%s: %q is not one of %s (Collector %s)", at, v.Value, enumText(n.Enum), c.s.Version)
	}
}

// scalarOK tells if the YAML type of v fits the type of n.
func scalarOK(n *SchemaNode, v *yaml.Node) bool {
	switch n.Type {
	case "boolean":
		return v.Tag == "!!bool"
	case "integer", "number":
		// A named type can decode a word, such as "auto", but not a
		// quoted number.
		return v.Tag == tagInt || v.Tag == "!!float" || v.Tag == tagStr && !numeric(v.Value)
	case "string":
		return v.Tag == tagStr || n.Format == "duration" && v.Tag == tagInt // nanoseconds
	}
	return true
}

func (c *schemaCheck) want(at string, v *yaml.Node, what string) {
	got := map[yaml.Kind]string{yaml.MappingNode: "a mapping", yaml.SequenceNode: "a list"}[v.Kind]
	if got == "" {
		got = strings.TrimPrefix(v.Tag, "!!")
		got = map[string]string{"str": "a string", "int": "an integer", "float": "a number", "bool": "a boolean"}[got]
	}
	if got == "" {
		got = "another type"
	}
	c.diag(Warning, v, "%s: the Collector wants %s here, not %s (Collector %s)", at, what, got, c.s.Version)
}

func article(typ string) string {
	if strings.ContainsRune("aeiou", rune(typ[0])) {
		return "an " + typ
	}
	return "a " + typ
}

func numeric(s string) bool {
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}

// hasRef tells if a value holds a ${...} reference: its type is known
// only after the Collector expands it.
func hasRef(v *yaml.Node) bool {
	return v.Kind == yaml.ScalarNode && strings.Contains(v.Value, "${")
}

func enumText(enum []any) string {
	parts := make([]string, 0, len(enum))
	for _, e := range enum {
		parts = append(parts, fmt.Sprintf("%q", fmt.Sprint(e)))
	}
	return strings.Join(parts, ", ")
}

// hint names a known key that is close to an unknown key.
func hint(key string, props map[string]*SchemaNode) string {
	best, bestD := "", 3
	for k := range props {
		if d := editDistance(key, k); d < bestD || d == bestD && best != "" && k < best {
			best, bestD = k, d
		}
	}
	if best == "" {
		return ""
	}
	return fmt.Sprintf(": did you mean %q?", best)
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}
