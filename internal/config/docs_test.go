package config

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"go.yaml.in/yaml/v3"
)

var (
	yamlBlock = regexp.MustCompile("(?s)```yaml\n(.*?)```")
	envRef    = regexp.MustCompile(`\$\{(?:env:)?([A-Za-z_][A-Za-z0-9_]*)\}`)
)

// proxyKeys are the top-level keys of the proxy config file.
var proxyKeys = map[string]bool{
	"receivers": true, "ui": true, "config_file": true, "response_mode": true, "destinations": true,
	"processors": true, "buffers": true, "storage": true, "captures": true, "telemetry": true,
	"limits": true, "sampling": true, "clock_skew": true, "duplicates": true, "opamp": true, "ingest": true,
	"role": true, "instance_id": true, "shared_storage": true, "cluster": true, "contracts": true, "analyzer": true,
}

// TestDocsExamplesLoad loads each YAML example in docs/ that is a proxy
// config, so a document cannot show a key that does not exist. A block
// with no proxy top-level key (an MCP server config, a Collector config,
// a part of a section) is not a proxy config.
func TestDocsExamplesLoad(t *testing.T) {
	files, err := filepath.Glob("../../docs/*.md")
	if err != nil {
		t.Fatal(err)
	}
	tested := 0
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, m := range yamlBlock.FindAllSubmatch(raw, -1) {
			block := m[1]
			if !isProxyConfig(block) {
				continue
			}
			tested++
			for _, e := range envRef.FindAllSubmatch(block, -1) {
				t.Setenv(string(e[1]), "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
			}
			p := filepath.Join(t.TempDir(), "doc.yaml")
			if err := os.WriteFile(p, block, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := parse(withTestFiles(t, p)); err != nil {
				t.Errorf("%s, YAML block %d: %v", filepath.Base(f), i+1, err)
			}
		}
	}
	if tested < 10 {
		t.Errorf("only %d proxy config examples found in docs/", tested)
	}
}

func isProxyConfig(block []byte) bool {
	var top map[string]yaml.Node
	if err := yaml.NewDecoder(bytes.NewReader(block)).Decode(&top); err != nil || len(top) == 0 {
		return false
	}
	if _, ok := top["agent"]; ok { // an OpAMP supervisor, with its own storage section
		return false
	}
	for k := range top {
		if proxyKeys[k] {
			return true
		}
	}
	return false
}
