package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/confval"
)

const pem = "-----BEGIN TOKEN-----\nab\"c: d\n-----END TOKEN-----\n"

func TestRefs(t *testing.T) {
	dir := t.TempDir()
	tok := filepath.Join(dir, "token")
	if err := os.WriteFile(tok, []byte(pem), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OSK_MIB", "7")
	t.Setenv("OSK_KEY", "k: v # not yaml")
	src := `receivers:
  grpc:
    listen: 127.0.0.1:0
    max_request_size: ${env:OSK_MIB}MiB
destinations:
  - name: b
    endpoint: http://b:4318
    headers:
      authorization: Bearer ${file:` + tok + `}
      x-api-key: ${OSK_KEY}
      x-literal: $${env:OSK_KEY}
`
	cfg, err := parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Receivers.GRPC.MaxRequestSize != 7<<20 {
		t.Errorf("max %d", cfg.Receivers.GRPC.MaxRequestSize)
	}
	h := cfg.Destinations[0].Headers
	if h["authorization"] != "Bearer "+strings.TrimSuffix(pem, "\n") {
		t.Errorf("file: %q", h["authorization"])
	}
	if h["x-api-key"] != "k: v # not yaml" || h["x-literal"] != "${env:OSK_KEY}" {
		t.Errorf("env: %q, escape: %q", h["x-api-key"], h["x-literal"])
	}

	// The saved file keeps the references, not the secrets.
	path := filepath.Join(dir, "osk.yaml")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	live, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	_, out, err := NewFile(path).Render(live)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"${file:" + tok + "}", "${OSK_KEY}", "${env:OSK_MIB}"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("saved file lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(string(out), "BEGIN TOKEN") {
		t.Errorf("saved file has the secret:\n%s", out)
	}
}

func TestRefErrors(t *testing.T) {
	for src, want := range map[string]string{
		"ui: { listen: \"${file:/does/not/exist}\" }\n": "line 1: ${file:/does/not/exist}",
		"ui: { listen: \"${env:not a name}\" }\n":       "not an environment variable name",
		"ui:\n  listen: x\n  nope: 1\n":                 "line 3",
		"ui: [\n":                                       "did not find",
	} {
		_, err := parse([]byte(src))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, want %q", src, err, want)
		}
	}
	// A wrong field next to a reference keeps the file's line number.
	t.Setenv("OSK_LISTEN", "127.0.0.1:1")
	_, err := parse([]byte("ui: { listen: \"${env:OSK_LISTEN}\" }\n\n\nreceivers:\n  nope: 1\n"))
	if err == nil || !strings.Contains(err.Error(), "line 5") {
		t.Errorf("line: %v", err)
	}
	// An unquoted reference in a { } mapping still works, as text.
	cfg, err := parse([]byte("receivers: { grpc: { listen: ${env:OSK_LISTEN} } }\n"))
	if err != nil || cfg.Receivers.GRPC.Listen != "127.0.0.1:1" {
		t.Errorf("flow: %v %+v", err, cfg)
	}
	if _, err := parse([]byte("ui: { listen: ${file:/does/not/exist} }\n")); err == nil {
		t.Error("flow: a missing file is accepted")
	}
	if confval.ExpandEnv("${file:/does/not/exist}") != "${file:/does/not/exist}" {
		t.Error("ExpandEnv changed a failed reference")
	}
}

// The server TLS is checked when the file loads.
func TestServerTLSInFile(t *testing.T) {
	if _, err := parse([]byte("ui:\n  tls:\n    cert_file: c\n")); err == nil || !strings.Contains(err.Error(), "ui.tls") {
		t.Errorf("parse: %v", err)
	}
}
