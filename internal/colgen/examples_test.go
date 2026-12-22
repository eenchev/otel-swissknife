package colgen

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/lint"
)

var fileRef = regexp.MustCompile(`\$\{file:[^}]+\}`)

// loadExample loads an example config. Each ${file:/path} points at a
// temporary file, as the example's paths exist only in a deployment.
func loadExample(t *testing.T, path string) *config.Config {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	secret := filepath.Join(dir, "secret")
	if err := os.WriteFile(secret, []byte("test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw = fileRef.ReplaceAll(raw, []byte("${file:"+secret+"}"))
	p := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// TestExamplesGenerateCleanConfigs makes a Collector config from every
// example. The linter must find no error, and no secret value may leak.
func TestExamplesGenerateCleanConfigs(t *testing.T) {
	for k, v := range map[string]string{
		"VENDOR_API_KEY": "s3cret-vendor", "OSK_METRICS_TOKEN": "s3cret-metrics-token", "OPAMP_TOKEN": "s3cret-opamp", "OSK_ADMIN_PASSWORD": "s3cret-admin",
		"OSK_SESSION_SECRET": "0123456789abcdef0123456789abcdef", "KAFKA_PASSWORD": "s3cret-kafka", "OTLP_TOKEN": "s3cret-otlp",
	} {
		t.Setenv(k, v)
	}
	files, err := filepath.Glob("../../examples/*/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, "../../examples/config.yaml", "../../examples/docker-compose/otel-swissknife.yaml")
	for _, f := range files {
		t.Run(f, func(t *testing.T) {
			res := Generate(loadExample(t, f))
			for _, d := range res.Diagnostics {
				if d.Severity == lint.Error {
					t.Errorf("line %d: %s\n%s", d.Line, d.Message, res.YAML)
				}
			}
			if strings.Contains(res.YAML, "s3cret") {
				t.Errorf("a secret is in the config:\n%s", res.YAML)
			}
		})
	}
}
