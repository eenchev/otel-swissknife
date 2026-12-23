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
  server:
    listen: 127.0.0.1:4320
    tokens: ["${env:OPAMP_TOKEN}", plain]
`))
	if err != nil {
		t.Fatal(err)
	}
	o := cfg.OpAMP.Server
	if o.Listen != "127.0.0.1:4320" || o.MaxAgents != 1000 || o.ForgetAfter.D() != time.Hour ||
		len(o.Tokens) != 2 || o.Tokens[0] != "from-env" {
		t.Fatalf("opamp: %+v", o)
	}
	if r := cfg.Redacted().OpAMP.Server; r.Tokens[0] != redactedValue || cfg.OpAMP.Server.Tokens[0] != "from-env" {
		t.Errorf("redacted: %+v", r)
	}
	for body, want := range map[string]string{
		"opamp: {server: {max_agents: -1}}":      "max_agents",
		"opamp: {server: {tokens: ['']}}":        "empty",
		"opamp: {server: {tls: {cert_file: x}}}": "opamp.server.tls",
	} {
		if _, err := parse([]byte(body)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", body, want, err)
		}
	}
}

func TestOpAMPClient(t *testing.T) {
	ok := OpAMPClient{Endpoint: "wss://opamp.example/v1/opamp", TLS: TLS{CAFile: "ca.pem"}}
	if err := ok.validate(); err != nil || ok.PollInterval.D() != 30*time.Second {
		t.Errorf("a good client: %v, interval %v", err, ok.PollInterval)
	}
	// With enabled: false, the other fields have no effect.
	if err := (&OpAMPClient{Disabled: true, Endpoint: "nope"}).validate(); err != nil {
		t.Errorf("off: %v", err)
	}
	for want, c := range map[string]OpAMPClient{
		"endpoint must be": {Endpoint: "opamp.example:4320"},
		"user or a pass":   {Endpoint: "ws://a:b@opamp.example"},
		"insecure":         {Endpoint: "ws://opamp.example", TLS: TLS{Insecure: true}},
		"needs a wss://":   {Endpoint: "ws://opamp.example", TLS: TLS{CAFile: "ca.pem"}},
		"from 1s to 1h":    {Endpoint: "ws://opamp.example", PollInterval: Duration(time.Millisecond)},
	} {
		if err := c.validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v, want %q", c, err, want)
		}
	}
	red := OpAMP{Client: OpAMPClient{Headers: map[string]string{"authorization": "Bearer secret"}}}.redacted()
	if got := red.Client.Headers["authorization"]; got != redactedValue {
		t.Errorf("header: %q", got)
	}
}
