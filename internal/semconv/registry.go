// Package semconv loads OpenTelemetry Weaver semantic-convention
// registries and checks telemetry against them. It reads the definition
// files of a registry: the "groups:" format (the classic format of the
// semantic-conventions repository) and "file_format: definition/2". It
// does not follow imports or dependencies: give every registry directory.
package semconv

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"
)

// Requirement levels.
const (
	LevelRequired    = "required"
	LevelConditional = "conditionally_required"
	LevelRecommended = "recommended"
	LevelOptIn       = "opt_in"
)

// maxFiles caps the files read from the registry directories.
const maxFiles = 5000

// Attribute is one attribute definition.
type Attribute struct {
	Key string `json:"key"`
	// Type is string, int, double, boolean, string[], int[], double[],
	// boolean[], any or enum.
	Type string `json:"type"`
	// Members are the values of an enum.
	Members []string `json:"members,omitempty"`
	// Template is true for a template attribute: Key is a prefix, such as
	// http.request.header, and Type the type of key.<name>.
	Template  bool   `json:"template,omitempty"`
	Stability string `json:"stability,omitempty"`
	// Deprecated is the deprecation note: "use <new key>" for a rename.
	Deprecated string `json:"deprecated,omitempty"`
}

// Ref is an attribute of a signal, with its requirement level.
type Ref struct {
	Key   string `json:"key"`
	Level string `json:"level"`
}

// Metric is one metric definition.
type Metric struct {
	Name       string `json:"name"`
	Instrument string `json:"instrument"` // counter, updowncounter, gauge, histogram
	Unit       string `json:"unit"`
	Attrs      []Ref  `json:"attributes"`
}

// Event is one event definition.
type Event struct {
	Name  string `json:"name"`
	Attrs []Ref  `json:"attributes"`
}

// Span is one span definition: a span group of the groups: format (id
// such as span.http.client.request) or a span type of definition/2 (type
// such as http.client).
type Span struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"` // client, server, producer, consumer, internal
	Attrs []Ref  `json:"attributes"`

	base string // the span type that a refinement refines
}

// Registry is the merged definitions of one or more registries.
type Registry struct {
	Attrs     map[string]*Attribute
	Templates []*Attribute
	Metrics   map[string]*Metric
	Events    map[string]*Event
	Spans     map[string]*Span
	// Files is the number of definition files read.
	Files int
}

// Summary counts the definitions of a registry.
type Summary struct {
	Files      int `json:"files"`
	Attributes int `json:"attributes"`
	Templates  int `json:"templates"`
	Metrics    int `json:"metrics"`
	Events     int `json:"events"`
	Spans      int `json:"spans"`
}

// Summary counts the definitions.
func (r *Registry) Summary() Summary {
	return Summary{
		Files: r.Files, Attributes: len(r.Attrs), Templates: len(r.Templates),
		Metrics: len(r.Metrics), Events: len(r.Events), Spans: len(r.Spans),
	}
}

// Span returns a span definition by its id or type. The "span." prefix
// of the groups: format is optional.
func (r *Registry) Span(id string) *Span {
	if s := r.Spans[id]; s != nil {
		return s
	}
	return r.Spans["span."+id]
}

// SpanIDs lists the span definitions, sorted.
func (r *Registry) SpanIDs() []string {
	return slices.Sorted(maps.Keys(r.Spans))
}

// Lookup returns the definition of an attribute key: the exact key, or
// the template whose prefix the key has.
func (r *Registry) Lookup(key string) *Attribute {
	if a, ok := r.Attrs[key]; ok {
		return a
	}
	for _, t := range r.Templates {
		if strings.HasPrefix(key, t.Key+".") {
			return t
		}
	}
	return nil
}

// Load reads the definition files (*.yaml, *.yml) in the paths: files or
// directories, read recursively. A later definition of the same key
// replaces an earlier one.
func Load(paths ...string) (*Registry, error) { return LoadWith(LoadOptions{}, paths...) }

// LoadOptions tell how Load reads registries.
type LoadOptions struct {
	// Download allows remote registries: Weaver references to a .zip or
	// .tar.gz archive or to a GitHub repository, such as
	// https://github.com/open-telemetry/semantic-conventions@v1.40.0[model].
	Download bool
}

// LoadWith is Load with options.
func LoadWith(o LoadOptions, paths ...string) (*Registry, error) {
	if len(paths) == 0 {
		return nil, errors.New("semconv: no registry path")
	}
	b := newBuilder()
	b.download = o.Download
	defer b.cleanup()
	for _, p := range paths {
		if err := b.registry(p, 0); err != nil {
			return nil, err
		}
	}
	return b.build()
}

type item struct {
	key, group, level string
}

type builder struct {
	files   int
	attrs   map[string]*Attribute
	groups  map[string]*set
	metrics map[string]*Metric
	events  map[string]*Event
	spans   map[string]*Span
	sets    map[any]*set // the set of each metric, event and span

	depth   int          // 0 for a path of Load, more for a dependency
	fromDep map[any]bool // the metrics, events and spans of dependencies
	imports imports      // of the files of the paths of Load
	loading map[string]bool

	download bool     // remote registries are allowed
	temp     []string // directories of downloads
}

func (b *builder) walk(root string) error {
	// A root that is a symbolic link, such as a mounted folder, is
	// followed: WalkDir does not follow it.
	if target, err := filepath.EvalSymlinks(root); err == nil {
		root = target
	}
	// The paths come from the config or the CLI user.
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error { //nolint:gosec // see above
		if err != nil {
			return fmt.Errorf("semconv: %w", err)
		}
		ext := strings.ToLower(filepath.Ext(p))
		if d.IsDir() || (ext != ".yaml" && ext != ".yml") {
			return nil
		}
		b.files++
		if b.files > maxFiles {
			return fmt.Errorf("semconv: more than %d files in %s", maxFiles, root)
		}
		data, err := os.ReadFile(p) //nolint:gosec // paths come from the config or the CLI user, never from a request
		if err != nil {
			return fmt.Errorf("semconv: %w", err)
		}
		if err := b.add(data); err != nil {
			return fmt.Errorf("semconv: %s: %w", p, err)
		}
		return nil
	})
}

// file is one definition file, of either format.
type file struct {
	FileFormat string `yaml:"file_format"`
	// The groups: format.
	Groups []group `yaml:"groups"`
	// The definition/2 format.
	Attributes      []attrDef `yaml:"attributes"`
	AttributeGroups []group   `yaml:"attribute_groups"`
	Metrics         []group   `yaml:"metrics"`
	Events          []group   `yaml:"events"`
	Spans           []spanDef `yaml:"spans"`
	SpanRefinements []spanDef `yaml:"span_refinements"`
	Imports         imports   `yaml:"imports"`
}

type group struct {
	ID         string    `yaml:"id"`
	Type       string    `yaml:"type"`
	Prefix     string    `yaml:"prefix"`
	Extends    string    `yaml:"extends"`
	Name       string    `yaml:"name"`
	MetricName string    `yaml:"metric_name"`
	Instrument string    `yaml:"instrument"`
	Unit       string    `yaml:"unit"`
	SpanKind   string    `yaml:"span_kind"`
	Attributes []attrDef `yaml:"attributes"`
}

// spanDef is a span or a span refinement of definition/2. Its name is a
// structure (templates), not a string.
type spanDef struct {
	Type       string    `yaml:"type"`
	ID         string    `yaml:"id"`
	Ref        string    `yaml:"ref"`
	Kind       string    `yaml:"kind"`
	Attributes []attrDef `yaml:"attributes"`
}

// attrDef is an attribute definition (id or key) or a reference (ref or
// ref_group) in a group.
type attrDef struct {
	ID               string `yaml:"id"`
	Key              string `yaml:"key"`
	Ref              string `yaml:"ref"`
	RefGroup         string `yaml:"ref_group"`
	Type             any    `yaml:"type"`
	Stability        string `yaml:"stability"`
	Deprecated       any    `yaml:"deprecated"`
	RequirementLevel any    `yaml:"requirement_level"`
}

// set is the attributes of a group before references are resolved.
type set struct {
	extends string
	items   []item
}

func newBuilder() *builder {
	return &builder{
		attrs: map[string]*Attribute{}, groups: map[string]*set{}, metrics: map[string]*Metric{},
		events: map[string]*Event{}, spans: map[string]*Span{}, sets: map[any]*set{},
		fromDep: map[any]bool{}, loading: map[string]bool{},
	}
}

func (b *builder) add(data []byte) error {
	var f file
	if err := yaml.Unmarshal(data, &f); err != nil {
		return err
	}
	if b.depth == 0 {
		b.imports.add(f.Imports)
	}
	switch f.FileFormat {
	case "", "definition/1":
		for _, g := range f.Groups {
			b.addGroup(g)
		}
	case "definition/2":
		b.addV2(f)
	default:
		return fmt.Errorf("file_format %q is not supported", f.FileFormat)
	}
	return nil
}

// addGroup adds a group of the groups: format.
func (b *builder) addGroup(g group) {
	s := &set{extends: g.Extends}
	for _, a := range g.Attributes {
		key := a.Ref
		if a.ID != "" {
			key = a.ID
			if g.Prefix != "" {
				key = g.Prefix + "." + a.ID
			}
			b.define(key, a)
		}
		s.items = append(s.items, item{key: key, group: a.RefGroup, level: level(a.RequirementLevel)})
	}
	if g.ID != "" {
		b.groups[g.ID] = s
	}
	switch g.Type {
	case "metric":
		m := &Metric{Name: g.MetricName, Instrument: g.Instrument, Unit: g.Unit}
		b.metrics[m.Name], b.sets[m] = m, s
		b.mark(m)
	case "event":
		e := &Event{Name: cmpOr(g.Name, strings.TrimPrefix(g.ID, "event."))}
		b.events[e.Name], b.sets[e] = e, s
		b.mark(e)
	case "span":
		sp := &Span{ID: g.ID, Kind: g.SpanKind}
		b.spans[sp.ID], b.sets[sp] = sp, s
		b.mark(sp)
	}
}

// addV2 adds a definition/2 file.
func (b *builder) addV2(f file) {
	for _, a := range f.Attributes {
		b.define(a.Key, a)
	}
	for _, g := range f.AttributeGroups {
		b.groups[g.ID] = refs(g)
	}
	for _, g := range f.Metrics {
		m := &Metric{Name: g.Name, Instrument: g.Instrument, Unit: g.Unit}
		b.metrics[m.Name], b.sets[m] = m, refs(g)
		b.mark(m)
	}
	for _, g := range f.Events {
		e := &Event{Name: g.Name}
		b.events[e.Name], b.sets[e] = e, refs(g)
		b.mark(e)
	}
	// A span type is also a group, so that a refinement can extend it.
	for _, g := range f.Spans {
		sp, s := &Span{ID: g.Type, Kind: g.Kind}, refs(group{Attributes: g.Attributes})
		b.spans[sp.ID], b.sets[sp], b.groups[spanGroup+sp.ID] = sp, s, s
		b.mark(sp)
	}
	for _, g := range f.SpanRefinements {
		s := refs(group{Attributes: g.Attributes})
		sp := &Span{ID: g.ID, base: g.Ref}
		b.spans[sp.ID], b.sets[sp], b.groups[spanGroup+sp.ID] = sp, s, s
		b.mark(sp)
	}
}

// linkRefinements makes each span refinement extend its base span: a
// definition/2 span type, or a span group, whose "span." prefix the
// reference can leave out. The refinement also gets the kind of its base.
func (b *builder) linkRefinements() {
	for _, sp := range b.spans {
		if sp.base == "" {
			continue
		}
		for _, key := range []string{spanGroup + sp.base, sp.base, "span." + sp.base} {
			if b.groups[key] != nil {
				b.sets[sp].extends = key
				break
			}
		}
	}
	// A refinement of a refinement gets its kind in a later pass.
	for range maxDepth {
		for _, sp := range b.spans {
			if sp.Kind != "" || sp.base == "" {
				continue
			}
			if base := b.spans[sp.base]; base != nil {
				sp.Kind = base.Kind
			} else if base := b.spans["span."+sp.base]; base != nil {
				sp.Kind = base.Kind
			}
		}
	}
}

// spanGroup prefixes the group of a definition/2 span type.
const spanGroup = "\x00span:"

func refs(g group) *set {
	s := &set{}
	for _, a := range g.Attributes {
		s.items = append(s.items, item{key: a.Ref, group: a.RefGroup, level: level(a.RequirementLevel)})
	}
	return s
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (b *builder) define(key string, a attrDef) {
	if key == "" {
		return
	}
	def := &Attribute{Key: key, Stability: a.Stability, Deprecated: deprecation(a.Deprecated)}
	def.Type, def.Members, def.Template = typeOf(a.Type)
	b.attrs[key] = def
}

func (b *builder) build() (*Registry, error) {
	b.dropUnimported()
	r := &Registry{
		Attrs: map[string]*Attribute{}, Metrics: b.metrics, Events: b.events, Spans: b.spans, Files: b.files,
	}
	for k, a := range b.attrs {
		if a.Template {
			r.Templates = append(r.Templates, a)
		} else {
			r.Attrs[k] = a
		}
	}
	// The longest template prefix first, so Lookup finds the most exact one.
	slices.SortFunc(r.Templates, func(x, y *Attribute) int { return len(y.Key) - len(x.Key) })
	b.linkRefinements()
	for m, s := range b.sets {
		attrs := b.resolve(s, map[*set]bool{})
		switch v := m.(type) {
		case *Metric:
			v.Attrs = attrs
		case *Event:
			v.Attrs = attrs
		case *Span:
			v.Attrs = attrs
		}
	}
	if len(r.Attrs)+len(r.Templates)+len(r.Metrics)+len(r.Events)+len(r.Spans) == 0 {
		return nil, errors.New("semconv: no definitions found")
	}
	return r, nil
}

// resolve expands extends and ref_group. The group's own references win
// over the ones it gets from other groups.
func (b *builder) resolve(s *set, seen map[*set]bool) []Ref {
	if s == nil || seen[s] {
		return nil
	}
	seen[s] = true
	levels := map[string]string{}
	var order []string
	put := func(refs []Ref) {
		for _, r := range refs {
			if _, ok := levels[r.Key]; !ok {
				order = append(order, r.Key)
			} else if r.Level == "" {
				continue // a reference without a level keeps the inherited one
			}
			levels[r.Key] = r.Level
		}
	}
	if s.extends != "" {
		put(b.resolve(b.groups[s.extends], seen))
	}
	for _, it := range s.items {
		if it.group != "" {
			put(b.resolve(b.groups[it.group], seen))
			continue
		}
		if it.key != "" {
			put([]Ref{{Key: it.key, Level: it.level}})
		}
	}
	out := make([]Ref, 0, len(order))
	for _, k := range order {
		out = append(out, Ref{Key: k, Level: cmpOr(levels[k], LevelRecommended)})
	}
	return out
}

// level reads a requirement level: a string, or a map such as
// {conditionally_required: <condition>}.
func level(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case map[string]any:
		for k := range x {
			return k
		}
	}
	return ""
}

// typeOf reads an attribute type: a name, template[<name>], or a map
// with enum members.
func typeOf(v any) (typ string, members []string, template bool) {
	switch x := v.(type) {
	case string:
		if inner, ok := strings.CutPrefix(x, "template["); ok {
			return strings.TrimSuffix(inner, "]"), nil, true
		}
		return x, nil, false
	case map[string]any:
		list, _ := x["members"].([]any)
		for _, m := range list {
			if mm, ok := m.(map[string]any); ok {
				members = append(members, fmt.Sprint(mm["value"]))
			}
		}
		return "enum", members, false
	}
	return "any", nil, false
}

// deprecation reads a deprecation: a string, or a map with reason,
// renamed_to and note.
func deprecation(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case map[string]any:
		if to, ok := x["renamed_to"].(string); ok && to != "" {
			return "use " + to
		}
		if n, ok := x["note"].(string); ok && n != "" {
			return strings.TrimSpace(n)
		}
		if r, ok := x["reason"].(string); ok {
			return r
		}
		return "deprecated"
	}
	return ""
}

// Store keeps the registry of the proxy (contracts.registries). It is safe
// for concurrent use.
type Store struct {
	mu    sync.RWMutex
	paths []string
	reg   *Registry
}

// Set loads the registry of the paths. No paths remove it. Unchanged
// paths keep the loaded registry. On an error the old registry stays.
func (s *Store) Set(paths []string) error {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	same := slices.Equal(s.paths, paths) && (s.reg != nil || len(paths) == 0)
	s.mu.RUnlock()
	if same {
		return nil
	}
	var reg *Registry
	if len(paths) > 0 {
		var err error
		if reg, err = Load(paths...); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.paths, s.reg = slices.Clone(paths), reg
	s.mu.Unlock()
	return nil
}

// Get returns the registry, or nil.
func (s *Store) Get() *Registry {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.reg
}

// Info describes the loaded registry.
type Info struct {
	Paths   []string `json:"paths"`
	Loaded  bool     `json:"loaded"`
	Summary Summary  `json:"summary"`
}

// Paths returns the paths of the loaded registry (nil: none).
func (s *Store) Paths() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.paths)
}

// Info describes the loaded registry.
func (s *Store) Info() Info {
	if s == nil {
		return Info{Paths: []string{}}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := Info{Paths: slices.Clone(s.paths), Loaded: s.reg != nil}
	if out.Paths == nil {
		out.Paths = []string{}
	}
	if s.reg != nil {
		out.Summary = s.reg.Summary()
	}
	return out
}
