package semconv

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// maxDepth is the most levels of registry dependencies, as in Weaver.
const maxDepth = 10

// manifestNames are the names of the registry manifest: manifest.yaml
// (Weaver now) and registry_manifest.yaml (older Weaver).
var manifestNames = []string{"manifest.yaml", "registry_manifest.yaml"}

// manifest is the registry manifest: its dependencies.
type manifest struct {
	Dependencies []struct {
		Name         string `yaml:"name"`
		SchemaURL    string `yaml:"schema_url"`
		RegistryPath string `yaml:"registry_path"`
	} `yaml:"dependencies"`
}

// imports selects the metrics, events and spans of the dependencies that
// are part of the registry: lists of name wildcards, such as http.server.*.
type imports struct {
	Metrics []string `yaml:"metrics"`
	Events  []string `yaml:"events"`
	Spans   []string `yaml:"spans"`
}

func (i *imports) add(o imports) {
	i.Metrics = append(i.Metrics, o.Metrics...)
	i.Events = append(i.Events, o.Events...)
	i.Spans = append(i.Spans, o.Spans...)
}

// registry loads one registry path: first the dependencies of its
// manifest, then its own files. The own files win.
func (b *builder) registry(root string, depth int) error {
	abs, err := filepath.Abs(root)
	if isRemote(root) {
		abs, err = root, nil
	}
	if err != nil {
		return fmt.Errorf("semconv: %w", err)
	}
	if b.loading[abs] {
		return fmt.Errorf("semconv: %s depends on itself", root)
	}
	if depth > maxDepth {
		return fmt.Errorf("semconv: more than %d levels of dependencies", maxDepth)
	}
	b.loading[abs] = true
	defer delete(b.loading, abs)
	if isRemote(root) {
		if !b.download {
			return fmt.Errorf("semconv: %s is remote; download it and give its local directory, "+
				"or allow downloads (contract -registry-download)", root)
		}
		if root, err = b.fetch(root); err != nil {
			return err
		}
	}
	m, dir, err := readManifest(root)
	if err != nil {
		return err
	}
	for _, d := range m.Dependencies {
		p, err := depPath(dir, d.RegistryPath, d.SchemaURL)
		if err != nil {
			return err
		}
		if err := b.allowedDep(dir, p); err != nil {
			return err
		}
		if err := b.registry(p, depth+1); err != nil {
			return err
		}
	}
	b.depth = depth
	return b.walk(root)
}

// readManifest reads the manifest of a registry directory, if it has one.
func readManifest(root string) (m manifest, dir string, err error) {
	if !isDir(root) {
		return m, "", nil // a file has no manifest; walk reports a missing path
	}
	for _, name := range manifestNames {
		data, err := os.ReadFile(filepath.Join(root, name)) //nolint:gosec // paths of the config or the CLI user
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			err = yaml.Unmarshal(data, &m)
		}
		if err != nil {
			return m, "", fmt.Errorf("semconv: %s: %w", filepath.Join(root, name), err)
		}
		return m, root, nil
	}
	return m, root, nil
}

// depPath finds a local dependency: relative to the manifest, or, as
// Weaver reads it, relative to the working directory.
func depPath(dir, registryPath, schemaURL string) (string, error) {
	if registryPath == "" && isRemote(schemaURL) && isArchive(schemaURL) {
		return schemaURL, nil // Weaver downloads such a schema_url
	}
	if registryPath == "" {
		return "", fmt.Errorf("semconv: the dependency %s has no registry_path; download the registry "+
			"and set registry_path to its directory", schemaURL)
	}
	if isRemote(registryPath) || filepath.IsAbs(registryPath) {
		return registryPath, nil
	}
	if p := filepath.Join(dir, registryPath); exists(p) {
		return p, nil
	}
	return registryPath, nil
}

// downloaded gives the download directory that holds dir, if any.
func (b *builder) downloaded(dir string) (string, bool) {
	for _, t := range b.temp {
		if dir == t || strings.HasPrefix(dir, t+string(filepath.Separator)) {
			return t, true
		}
	}
	return "", false
}

// allowedDep refuses a local dependency of a downloaded registry outside
// its download: the manifest of a remote registry is not trusted, so it
// may not make the loader read local directories.
func (b *builder) allowedDep(dir, dep string) error {
	t, ok := b.downloaded(dir)
	if !ok || isRemote(dep) {
		return nil
	}
	if p := filepath.Clean(dep); p == t || strings.HasPrefix(p, t+string(filepath.Separator)) {
		return nil
	}
	return fmt.Errorf("semconv: the downloaded registry %s names the local dependency %s; "+
		"a downloaded registry can only depend on its own folders or on remote registries", dir, dep)
}

// cleanup removes the downloads.
func (b *builder) cleanup() {
	for _, d := range b.temp {
		_ = os.RemoveAll(d)
	}
}

func isDir(p string) bool {
	fi, err := os.Stat(p) //nolint:gosec // paths of the config or the CLI user
	return err == nil && fi.IsDir()
}

func exists(p string) bool {
	_, err := os.Stat(p) //nolint:gosec // paths of the config or the CLI user
	return err == nil
}

// mark marks a metric, event or span of a dependency.
func (b *builder) mark(def any) {
	if b.depth > 0 {
		b.fromDep[def] = true
	}
}

// dropUnimported removes the metrics, events and spans of dependencies
// that the imports do not name. Their attributes and attribute groups
// stay, for the references.
func (b *builder) dropUnimported() {
	for name, m := range b.metrics {
		if b.fromDep[m] && !matchAny(b.imports.Metrics, name) {
			delete(b.metrics, name)
			delete(b.sets, m)
		}
	}
	for name, e := range b.events {
		if b.fromDep[e] && !matchAny(b.imports.Events, name) {
			delete(b.events, name)
			delete(b.sets, e)
		}
	}
	for id, sp := range b.spans {
		if b.fromDep[sp] && !matchAny(b.imports.Spans, id) && !matchAny(b.imports.Spans, strings.TrimPrefix(id, "span.")) {
			delete(b.spans, id)
			delete(b.sets, sp)
		}
	}
}

// matchAny tells if a wildcard (* matches any text, also dots) matches.
func matchAny(pats []string, name string) bool {
	for _, p := range pats {
		if ok, _ := path.Match(p, name); ok {
			return true
		}
	}
	return false
}
