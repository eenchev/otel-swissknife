package config

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"

	"github.com/eenchev/otel-swissknife/internal/confval"
)

// ErrConflict means the file changed on disk since it was loaded or saved.
var ErrConflict = errors.New("the config file changed on disk since it was loaded")

// File is the config file the proxy started from. It renders the live
// receivers, response mode and destinations back into that file, keeping
// its comments, key order and ${env:VAR} references, and saves it.
type File struct {
	mu       sync.Mutex
	path     string
	sum      [sha256.Size]byte // of the file as last loaded or saved
	autosave bool
	autoErr  string // why the last autosave failed, "" when it worked
	// flags are the command-line flags: a reload applies them again.
	flags Flags
}

// SetFlags sets the flags that a reload applies to the file. Call it
// before the first use of f.
func (f *File) SetFlags(fl Flags) { f.flags = fl }

// FileStatus describes the file for the UI.
type FileStatus struct {
	Path          string `json:"path"`
	Writable      bool   `json:"writable"`
	Reason        string `json:"reason,omitempty"` // why it is not writable
	ChangedOnDisk bool   `json:"changed_on_disk"`
	Autosave      bool   `json:"autosave"`
	AutosaveError string `json:"autosave_error,omitempty"`
}

// NewFile remembers path (empty when started without --config) and the
// current content's checksum.
func NewFile(path string) *File {
	f := &File{path: path}
	if b, err := os.ReadFile(path); err == nil {
		f.sum = sha256.Sum256(b)
	}
	return f
}

// Status reports whether the file can be saved and whether it changed on
// disk since it was loaded.
func (f *File) Status() FileStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := FileStatus{Path: f.path, Autosave: f.autosave, AutosaveError: f.autoErr}
	if f.path == "" {
		st.Reason = "started without --config: give a path to save to"
		return st
	}
	if b, err := os.ReadFile(f.path); err == nil {
		st.ChangedOnDisk = sha256.Sum256(b) != f.sum
	}
	st.Writable, st.Reason = writable(f.path)
	return st
}

// writable checks that the file and its directory (for the temp file of an
// atomic save) can be written.
func writable(path string) (ok bool, reason string) {
	if w, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
		_ = w.Close()
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, "file is read-only: " + err.Error()
	}
	tmp, err := os.CreateTemp(filepath.Dir(realPath(path)), ".otel-swissknife-*")
	if err != nil {
		return false, "directory is read-only: " + err.Error()
	}
	_ = tmp.Close()
	_ = os.Remove(tmp.Name())
	return true, ""
}

// SetAutosave turns autosave on or off.
func (f *File) SetAutosave(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.autosave = on
	f.autoErr = ""
}

// Autosave reports whether autosave is on.
func (f *File) Autosave() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.autosave
}

// AutoSave saves live when autosave is on. It never overwrites a file
// changed on disk; a failure is kept for Status and returned.
func (f *File) AutoSave(live *Config) error {
	if !f.Autosave() {
		return nil
	}
	err := f.Save(live, "", false)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.autoErr = ""
	if err != nil {
		f.autoErr = err.Error()
	}
	return err
}

// Render returns the file as Save would write it for its own content
// (so formatting that Save normalizes does not show as a change) and as
// Save would write it for live.
func (f *File) Render(live *Config) (current, proposed []byte, err error) {
	f.mu.Lock()
	path := f.path
	f.mu.Unlock()
	if path != "" {
		current, err = os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, nil, err
		}
	}
	proposed, err = render(current, live)
	if err != nil {
		return nil, nil, err
	}
	// Without the other flags: the diff shows what a save writes of them.
	if cfg, perr := (Flags{Role: f.flags.Role}).parse(current); perr == nil && len(current) > 0 {
		if base, rerr := render(current, cfg); rerr == nil {
			current = base
		}
	}
	return current, proposed, nil
}

// Download returns the file as Save would write it for live, with the
// secrets redacted (see RedactYAML), and a file name for it.
func (f *File) Download(live *Config) (name string, data []byte, err error) {
	_, proposed, err := f.Render(live)
	if err != nil {
		return "", nil, err
	}
	if data, err = RedactYAML(proposed); err != nil {
		return "", nil, err
	}
	f.mu.Lock()
	path := f.path
	f.mu.Unlock()
	if path == "" {
		return "otel-swissknife.yaml", data, nil
	}
	return filepath.Base(path), data, nil
}

// Save writes live into the file atomically, keeping the previous
// version as <path>.bak. path is used when the proxy started without
// --config. Unless force is set, a file changed on disk is ErrConflict.
func (f *File) Save(live *Config, path string, force bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	target := f.path
	if target == "" {
		if err := newConfigPath(path); err != nil {
			return err
		}
		target = path
	}
	current, err := os.ReadFile(target)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if exists && sha256.Sum256(current) != f.sum && !force {
		return ErrConflict
	}
	out, err := render(current, live)
	if err != nil {
		return err
	}
	if _, err := f.flags.parse(out); err != nil {
		return fmt.Errorf("refusing to save a config that does not load: %w", err)
	}
	if exists {
		// The path is the --config file or one the UI user chose to save to.
		if err := os.WriteFile(target+".bak", current, 0o600); err != nil { //nolint:gosec // G703: operator-chosen path
			return fmt.Errorf("backup: %w", err)
		}
	}
	if err := writeAtomic(target, out); err != nil {
		return err
	}
	f.path, f.sum = target, sha256.Sum256(out)
	return nil
}

// newConfigPath checks the path that a UI user gives when the proxy
// started without --config: it must be a new .yaml or .yml file in the
// working directory (or below it). Thus the API cannot write over other
// files, or put files in other directories.
func newConfigPath(path string) error {
	if path == "" {
		return errors.New("no config file: give a path")
	}
	if !filepath.IsLocal(path) {
		return errors.New("give a path relative to the working directory, without \"..\"; " +
			"to save elsewhere, start the proxy with --config")
	}
	if ext := strings.ToLower(filepath.Ext(path)); ext != ".yaml" && ext != ".yml" {
		return errors.New("the config file name must end with .yaml or .yml")
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s already exists: start the proxy with --config %s to edit it", path, path)
	}
	return nil
}

// Reload reads the file again (for "discard UI changes") and gives it to
// apply. When apply fails, the running config is not the one of the file:
// the file then counts as changed on disk, and a save does not write over
// it.
func (f *File) Reload(apply func(*Config) error) error {
	f.mu.Lock()
	path := f.path
	f.mu.Unlock()
	if path == "" {
		return errors.New("no config file to reload")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	cfg, err := f.flags.parse(b)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := apply(cfg); err != nil { // without the lock: apply reads the file status
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sum = sha256.Sum256(b)
	f.autosave, f.autoErr = cfg.File.Autosave, ""
	return nil
}

// realPath is the file that a symbolic link points to, or path itself.
func realPath(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	return path
}

func writeAtomic(path string, data []byte) error {
	path = realPath(path) // else the rename replaces the link, and its file keeps the old text
	tmp, err := os.CreateTemp(filepath.Dir(path), ".otel-swissknife-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// render merges the live receivers, response mode and destinations into
// the YAML document src (which may be empty).
func render(src []byte, live *Config) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, err
	}
	if err := resolveAliases(&doc); err != nil {
		return nil, err
	}
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("config file is not a YAML mapping")
	}
	def := Default()
	def.Receivers = DefaultFor(live.Runtime.Role).Receivers // Main has none
	if err := def.Validate(); err != nil {
		return nil, err
	}
	for _, s := range savedSections(live, def) {
		if err := setSection(root, s.key, s.live, s.def); err != nil {
			return nil, err
		}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	return buf.Bytes(), enc.Close()
}

// section is one section of the file that a save writes: its live value
// and its default.
type section struct {
	key       string
	live, def any
}

// savedSections are the sections that the UI and API can change.
func savedSections(live, def *Config) []section {
	return []section{
		{"receivers", live.Receivers, def.Receivers},
		{"response_mode", live.ResponseMode, ModePrimary},
		{"service_attributes", live.ServiceAttributes, nil},
		{"config", live.File, def.File},
		{"destinations", live.Destinations, destinationDefaults(live.Destinations)},
		{"processors", live.Processors, nil},
		{"limits", live.Limits, Limits{}},
		{"sampling", live.Sampling, Sampling{}},
		{"clock_skew", live.ClockSkew, DefaultClockSkew()},
		{"duplicates", live.Duplicates, DefaultDuplicates()},
		{"self_metrics", live.SelfMetrics, SelfMetrics{}},
		{"telemetry", live.Telemetry, telemetryDefaults(live.Telemetry, def.Telemetry)},
	}
}

// setSection merges value into root[key]. A section missing from the file
// is only added when it differs from def.
func setSection(root *yaml.Node, key string, value, def any) error {
	nv, err := toNode(value)
	if err != nil {
		return err
	}
	var dv *yaml.Node
	if def != nil {
		if dv, err = toNode(def); err != nil {
			return err
		}
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == key {
			root.Content[i+1] = merge(root.Content[i+1], nv, dv)
			return nil
		}
	}
	pruned := merge(nil, nv, dv)
	if pruned == nil || (dv != nil && sameNode(pruned, dv)) || isEmpty(pruned) {
		return nil
	}
	root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: strTag, Value: key}, pruned)
	return nil
}

// dropKeys removes keys from mapping m.
func dropKeys(m *yaml.Node, keys ...string) {
	out := m.Content[:0]
	for i := 0; i+1 < len(m.Content); i += 2 {
		if !slices.Contains(keys, m.Content[i].Value) {
			out = append(out, m.Content[i], m.Content[i+1])
		}
	}
	m.Content = out
}

// destinationDefaults is, per destination, what it would be with only its
// identity set, so saved entries leave out fields that repeat defaults.
func destinationDefaults(ds []Destination) *yaml.Node {
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, d := range ds {
		def := Destination{Name: d.Name, Type: d.Type, Endpoint: d.Endpoint, LoadBalance: d.LoadBalance, Kafka: d.Kafka}
		_ = def.Normalize()
		n, err := toNode(def)
		if err != nil {
			n = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}
		// Identity is always written; a load-balanced or Kafka endpoint is
		// derived.
		keep := []string{"name", "type", "loadbalance", "kafka"}
		if d.LoadBalance == nil && (d.Type == "" || d.Type == TypeArrow) && d.Endpoint != "" {
			keep = append(keep, "endpoint")
		}
		dropKeys(n, keep...)
		seq.Content = append(seq.Content, n)
	}
	return seq
}

func toNode(v any) (*yaml.Node, error) {
	if n, ok := v.(*yaml.Node); ok {
		return n, nil
	}
	var n yaml.Node
	if err := n.Encode(v); err != nil {
		return nil, err
	}
	return &n, nil
}

// merge returns the node to write for new, given the old node from the
// file (or nil) and the defaults (or nil). Mappings merge key by key,
// keeping the file's order and comments and dropping keys that are new and
// only repeat a default. Sequences of mappings match items by "name".
// Scalars keep the file's text, such as ${env:VAR}, while its expansion
// still equals the live value.
func merge(old, nv, def *yaml.Node) *yaml.Node {
	switch {
	case nv.Kind == yaml.MappingNode:
		return mergeMapping(old, nv, def)
	case nv.Kind == yaml.SequenceNode:
		return mergeSequence(old, nv, def)
	case old != nil && old.Kind == yaml.ScalarNode && nv.Kind == yaml.ScalarNode &&
		confval.ExpandEnv(old.Value) == nv.Value:
		return old
	}
	if old != nil {
		nv.HeadComment, nv.LineComment, nv.FootComment = old.HeadComment, old.LineComment, old.FootComment
	}
	escapeRefs(nv)
	return nv
}

// escapeRefs writes a new value from the UI or the API as text: "${" is
// saved as "$${", so a reload does not read a variable or a file that the
// value names (for example a black hole named ${file:/etc/passwd}, or an
// OTTL statement with ${env:TOKEN}). Only the file's own text can have
// references.
func escapeRefs(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode && strings.Contains(n.Value, "${") {
		n.Value = strings.ReplaceAll(n.Value, "${", "$${")
	}
}

func mergeMapping(old, nv, def *yaml.Node) *yaml.Node {
	out := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	if old != nil && old.Kind == yaml.MappingNode {
		keepLook(out, old)
		// Keys the file has, in its order.
		for i := 0; i+1 < len(old.Content); i += 2 {
			if v := lookup(nv, old.Content[i].Value); v != nil {
				out.Content = append(out.Content, old.Content[i], merge(old.Content[i+1], v, lookup(def, old.Content[i].Value)))
			}
		}
	}
	for i := 0; i+1 < len(nv.Content); i += 2 {
		k, v := nv.Content[i], nv.Content[i+1]
		if lookup(out, k.Value) != nil {
			continue
		}
		d := lookup(def, k.Value)
		m := merge(nil, v, d)
		escapeRefs(k)
		if (d != nil && sameNode(m, d)) || isEmpty(m) {
			continue
		}
		out.Content = append(out.Content, k, m)
	}
	return out
}

// mergeSequence merges item by item; def, when a sequence, holds each
// item's defaults at the same index.
func mergeSequence(old, nv, def *yaml.Node) *yaml.Node {
	out := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: nv.Style}
	if old != nil && old.Kind == yaml.SequenceNode {
		keepLook(out, old)
	}
	for i, item := range nv.Content {
		var d *yaml.Node
		if def != nil && def.Kind == yaml.SequenceNode && i < len(def.Content) {
			d = def.Content[i]
		}
		out.Content = append(out.Content, merge(matchItem(old, item, i), item, d))
	}
	return out
}

// matchItem finds the old item with the same name, or at the same index
// for items without one.
func matchItem(old, item *yaml.Node, i int) *yaml.Node {
	if old == nil || old.Kind != yaml.SequenceNode {
		return nil
	}
	if name := lookup(item, "name"); name != nil {
		for _, o := range old.Content {
			if n := lookup(o, "name"); n != nil && confval.ExpandEnv(n.Value) == name.Value {
				return o
			}
		}
		return nil
	}
	if i < len(old.Content) {
		return old.Content[i]
	}
	return nil
}

// keepLook copies old's comments and flow/block style to n.
func keepLook(n, old *yaml.Node) {
	n.HeadComment, n.LineComment, n.FootComment, n.Style = old.HeadComment, old.LineComment, old.FootComment, old.Style
}

func lookup(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func sameNode(a, b *yaml.Node) bool {
	x, errA := yaml.Marshal(a)
	y, errB := yaml.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(x, y)
}

// isEmpty is true for empty mappings and sequences and null scalars.
func isEmpty(n *yaml.Node) bool {
	switch n.Kind {
	case yaml.MappingNode, yaml.SequenceNode:
		return len(n.Content) == 0
	case yaml.ScalarNode:
		return n.Tag == "!!null"
	default:
		return false
	}
}

// telemetryDefaults is live with the default log level, OTLP switches and
// interval. Thus a save adds only the settings that the UI changed, and
// keeps the rest of the section as the file has it.
func telemetryDefaults(live, def Telemetry) Telemetry {
	out := live
	out.Logs.Level, out.Logs.Format, out.Logs.OTLPDisabled = def.Logs.Level, def.Logs.Format, false
	out.Metrics.Interval, out.Metrics.OTLPDisabled = def.Metrics.Interval, false
	return out
}
