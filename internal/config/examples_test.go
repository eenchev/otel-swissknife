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
		"../../examples/opamp/client.yaml",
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

// TestRemoteExampleLoads checks the config that an OpAMP server can send.
func TestRemoteExampleLoads(t *testing.T) {
	raw, err := os.ReadFile("../../examples/opamp/remote.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseRemote(raw); err != nil {
		t.Fatal(err)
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
	return replaceFileRefs(t, raw)
}

func replaceFileRefs(t *testing.T, raw []byte) []byte {
	t.Helper()
	return fileRef.ReplaceAllFunc(raw, func([]byte) []byte {
		p := filepath.Join(t.TempDir(), "secret")
		if err := os.WriteFile(p, []byte("a-secret-of-the-test\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return []byte("${file:" + p + "}")
	})
}

var fileRef = regexp.MustCompile(`\$\{file:[^}]+\}`)

// TestHelmExampleConfigsLoad checks the application configs inside the Helm
// values examples, merged for each role as the chart does it.
func TestHelmExampleConfigsLoad(t *testing.T) {
	for _, k := range []string{"VENDOR_API_KEY", "S3_ACCESS_KEY", "S3_SECRET_KEY", "OSK_ADMIN_PASSWORD"} {
		t.Setenv(k, "test-password")
	}
	t.Setenv("OSK_METRICS_TOKEN", "a-token-of-the-scraper")
	t.Setenv("OSK_SHARED_KEY", "a2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2s=")
	files, _ := filepath.Glob("../../examples/kubernetes/*.yaml")
	distributed, _ := filepath.Glob("../../examples/distributed/values*.yaml")
	for _, f := range append(files, distributed...) {
		if filepath.Base(f) == "sidecar.yaml" { // a manifest, not Helm values
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		if err := yaml.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		roles := []string{"standalone"}
		if v["mode"] == "distributed" {
			roles = []string{"main", "ingestor", "analyzer"}
		}
		for _, role := range roles {
			t.Run(filepath.Base(f)+"/"+role, func(t *testing.T) {
				own, _ := v[role].(map[string]any)
				if own["enabled"] == false {
					t.Skip("the example leaves the role out")
				}
				cfg := map[string]any{"runtime": map[string]any{"role": role}}
				if p, _ := v["persistence"].(map[string]any); p["enabled"] == true {
					cfg["storage"] = map[string]any{"data_dir": "/data"} // --data-dir
				}
				if shared, ok := v["sharedStorage"]; ok {
					cfg["shared_storage"] = shared
				}
				for _, c := range []any{v["config"], own["config"]} {
					m, _ := c.(map[string]any)
					mergeValues(cfg, m)
				}
				out, err := yaml.Marshal(cfg)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := parse(replaceFileRefs(t, out)); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

// mergeValues merges src into dst as Helm does: maps merge, all else is
// replaced. It copies the maps, thus the roles do not change each other.
func mergeValues(dst, src map[string]any) {
	for k, v := range src {
		m, ok := v.(map[string]any)
		if !ok {
			dst[k] = v
			continue
		}
		merged := map[string]any{}
		if old, ok := dst[k].(map[string]any); ok {
			mergeValues(merged, old)
		}
		mergeValues(merged, m)
		dst[k] = merged
	}
}
