package config

import (
	"strings"
	"testing"
)

func TestMetricsAuthConfig(t *testing.T) {
	const head = "telemetry: {metrics: {prometheus: {"
	for _, c := range []struct{ yaml, err string }{
		{`listen: ":9464", auth: {tokens: [0123456789abcdef]}`, ""},
		{`auth: {basic: {users: [{username: p, password: x}]}}`, ""},
		{`auth: {tokens: [short]}`, "16"},
		{`auth: {}`, "telemetry.metrics.prometheus.auth"},
		{`auth: {basic: {users: [{username: p}]}}`, "telemetry.metrics.prometheus.auth"},
		{`tls: {cert_file: a, key_file: b}`, "needs listen"},
		{`path: metrics`, "must start with /"},
		{`path: /api/x`, "must start with /"},
	} {
		_, err := parse([]byte(head + c.yaml + "}}}"))
		if (err == nil) != (c.err == "") || (err != nil && !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%s: %v, want %q", c.yaml, err, c.err)
		}
	}
	cfg, err := parse([]byte(head + `auth: {tokens: [0123456789abcdef], basic: {users: [{username: p, password: x}]}}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	red := cfg.Redacted().Telemetry.Metrics.Prometheus.Auth
	if red.Tokens[0] != redactedValue || red.Basic.Users[0].Password != redactedValue ||
		cfg.Telemetry.Metrics.Prometheus.Auth.Tokens[0] == redactedValue {
		t.Errorf("redacted %+v", red)
	}
}
