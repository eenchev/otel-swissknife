package config

import (
	"strings"
	"testing"
	"time"
)

func TestOpAMP(t *testing.T) {
	t.Setenv("OPAMP_TOKEN", "from-env")
	cfg, err := parse([]byte(`
opamp:
  listen: 127.0.0.1:4320
  tokens: ["${env:OPAMP_TOKEN}", plain]
`))
	if err != nil {
		t.Fatal(err)
	}
	o := cfg.OpAMP
	if o.Listen != "127.0.0.1:4320" || o.MaxAgents != 1000 || o.ForgetAfter.D() != time.Hour ||
		len(o.Tokens) != 2 || o.Tokens[0] != "from-env" {
		t.Fatalf("opamp: %+v", o)
	}
	if r := cfg.Redacted().OpAMP; r.Tokens[0] != redactedValue || cfg.OpAMP.Tokens[0] != "from-env" {
		t.Errorf("redacted: %+v", r)
	}
	for body, want := range map[string]string{
		"opamp: {max_agents: -1}":      "max_agents",
		"opamp: {tokens: ['']}":        "empty",
		"opamp: {tls: {cert_file: x}}": "opamp.tls",
	} {
		if _, err := parse([]byte(body)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", body, want, err)
		}
	}
}
