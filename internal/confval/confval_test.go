package confval_test

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/eenchev/otel-swissknife/internal/confval"
)

func TestDuration(t *testing.T) {
	for in, want := range map[string]time.Duration{`"10s"`: 10 * time.Second, `"7d"`: 7 * 24 * time.Hour, `""`: 0, `5`: 5} {
		var d confval.Duration
		if err := json.Unmarshal([]byte(in), &d); err != nil || d.D() != want {
			t.Errorf("json %s: %s %v, want %s", in, d, err, want)
		}
	}
	for _, in := range []string{`"xd"`, `"soon"`, `{}`} {
		if err := json.Unmarshal([]byte(in), new(confval.Duration)); err == nil {
			t.Errorf("json %s: no error", in)
		}
	}
	var d confval.Duration
	if err := yaml.Unmarshal([]byte("2d"), &d); err != nil || d.D() != 48*time.Hour {
		t.Errorf("yaml: %s %v", d, err)
	}
	if b, err := yaml.Marshal(d); err != nil || strings.TrimSpace(string(b)) != "48h0m0s" {
		t.Errorf("yaml: %s %v", b, err)
	}
}

func TestExpandAndHosts(t *testing.T) {
	t.Setenv("OSK_PORT", "8080")
	out, err := confval.ExpandYAML([]byte("port: ${env:OSK_PORT}\ntext: $${env:OSK_PORT}\n"))
	if err != nil || string(out) != "port: 8080\ntext: ${env:OSK_PORT}\n" {
		t.Errorf("%q %v", out, err)
	}
	if err := confval.ValidateHosts("h", []string{"osk.example.com", "*.example.com"}); err != nil {
		t.Error(err)
	}
	for _, h := range []string{"", "a:80", "http://a", "*."} {
		if err := confval.ValidateHosts("h", []string{h}); err == nil {
			t.Errorf("%q: no error", h)
		}
	}
}

// The MCP server talks to the API of the application only: its binary has
// no storage, capture or pipeline code.
func TestMCPServerStaysSmall(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", "../../cmd/otel-swissknife-mcp").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, dep := range strings.Fields(string(out)) {
		for _, no := range []string{"modernc.org/", "github.com/minio/", "/otel-swissknife/internal/config", "/otel-swissknife/internal/storage"} {
			if strings.Contains(dep, no) {
				t.Errorf("the MCP server imports %s", dep)
			}
		}
	}
}
