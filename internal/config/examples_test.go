package config

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestExamplesLoad loads every otel-swissknife config under examples/, so an
// example that drifts from the config format fails CI. Load decodes with
// KnownFields, so a misspelled or removed key fails too.
func TestExamplesLoad(t *testing.T) {
	t.Setenv("VENDOR_API_KEY", "test")
	t.Setenv("OPAMP_TOKEN", "test")
	t.Setenv("OTLP_TOKEN", "test")
	t.Setenv("KAFKA_PASSWORD", "test")
	t.Setenv("S3_SECRET_KEY", "test")
	t.Setenv("OSK_ADMIN_PASSWORD", "test")
	t.Setenv("OSK_METRICS_TOKEN", "a-token-of-the-scraper")
	t.Setenv("OSK_SESSION_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("OSK_STORAGE_KEY", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	files := []string{
		"../../examples/config.yaml",
		"../../examples/basic-forward/config.yaml",
		"../../examples/fan-out/config.yaml",
		"../../examples/load-balancing/config.yaml",
		"../../examples/blackhole/config.yaml",
		"../../examples/transforms/config.yaml",
		"../../examples/ui-auth/config.yaml",
		"../../examples/receiver-auth/config.yaml",
		"../../examples/kafka/config.yaml",
		"../../examples/distributed/main.yaml",
		"../../examples/distributed/ingestor.yaml",
		"../../examples/distributed/analyzer.yaml",
		"../../examples/arrow/config.yaml",
		"../../examples/opamp/config.yaml",
		"../../examples/storage/config.yaml",
		"../../examples/mcp/config.yaml",
		"../../examples/load-test/config.yaml",
		"../../examples/limits/config.yaml",
		"../../examples/tail-sampling/config.yaml",
		"../../examples/profiles/config.yaml",
		"../../examples/protocol-bridges/config.yaml",
		"../../examples/docker-compose/otel-swissknife.yaml",
		"../../demo/config.yaml",
	}
	for _, f := range files {
		t.Run(f, func(t *testing.T) {
			if _, err := parse(withTestFiles(t, f)); err != nil {
				t.Fatal(err)
			}
		})
	}
	// Every config.yaml under examples/ is in the list above.
	found, err := filepath.Glob("../../examples/*/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, f := range files {
		listed[f] = true
	}
	for _, f := range found {
		if !listed[f] {
			t.Errorf("%s is not loaded by this test; add it to the list", f)
		}
	}
}

// withTestFiles reads an example and points each ${file:/path} at a
// temporary file, as the example's paths exist only in a deployment.
func withTestFiles(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return fileRef.ReplaceAllFunc(raw, func([]byte) []byte {
		p := filepath.Join(t.TempDir(), "secret")
		if err := os.WriteFile(p, []byte("a-secret-of-the-test\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return []byte("${file:" + p + "}")
	})
}

var fileRef = regexp.MustCompile(`\$\{file:[^}]+\}`)

// TestHelmExampleConfigLoads checks the application config inside the Helm
// values example, which the chart writes to config.yaml as is.
func TestHelmExampleConfigLoads(t *testing.T) {
	t.Setenv("VENDOR_API_KEY", "test")
	raw, err := os.ReadFile("../../examples/kubernetes/values.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var values struct {
		Config yaml.Node `yaml:"config"`
	}
	if err := yaml.Unmarshal(raw, &values); err != nil {
		t.Fatal(err)
	}
	cfg, err := yaml.Marshal(&values.Config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parse(cfg); err != nil {
		t.Fatal(err)
	}
}
