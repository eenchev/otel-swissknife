package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReceiverSecurityValidate(t *testing.T) {
	for _, c := range []struct {
		name string
		r    Receivers
		err  string
	}{
		{"cors on grpc", Receivers{GRPC: Listener{CORS: &CORS{AllowedOrigins: []string{"*"}}}}, "only the http"},
		{"tokens on udp", Receivers{JaegerCompact: Listener{Tokens: []string{"x"}}}, "UDP"},
		{"empty token", Receivers{HTTP: Listener{Tokens: []string{""}}}, "must not be empty"},
		{"no origins", Receivers{HTTP: Listener{CORS: &CORS{}}}, "allowed_origins"},
		{"negative max age", Receivers{HTTP: Listener{CORS: &CORS{AllowedOrigins: []string{"*"}, MaxAge: -1}}}, "max_age"},
		{"tls without key", Receivers{GRPC: Listener{TLS: &ServerTLS{CertFile: "c"}}}, "key_file"},
	} {
		err := c.r.validate()
		if err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s: %v, want %q", c.name, err, c.err)
		}
	}
	ok := Receivers{HTTP: Listener{Tokens: []string{"t"}, CORS: &CORS{AllowedOrigins: []string{"*"}}}}
	if err := ok.validate(); err != nil {
		t.Error(err)
	}
}

// A save keeps the ${env:} reference of a receiver token.
func TestSaveKeepsTokenRef(t *testing.T) {
	t.Setenv("OSK_RECV_TOKEN", "s3cret")
	path := filepath.Join(t.TempDir(), "c.yaml")
	src := "receivers:\n  http:\n    listen: 127.0.0.1:4318\n    tokens: [\"${env:OSK_RECV_TOKEN}\"]\n"
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	f := NewFile(path)
	if got := c.Receivers.HTTP.Tokens; len(got) != 1 || got[0] != "s3cret" {
		t.Fatalf("tokens %v", got)
	}
	c.Receivers.HTTP.MaxRequestSize = 8
	if err := f.Save(c, "", false); err != nil {
		t.Fatal(err)
	}
	out, _ := os.ReadFile(path)
	if strings.Contains(string(out), "s3cret") || !strings.Contains(string(out), "${env:OSK_RECV_TOKEN}") {
		t.Errorf("saved file:\n%s", out)
	}
}
