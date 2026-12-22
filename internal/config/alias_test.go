package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const aliasSrc = `ui:
  tls: &files { cert_file: c.pem, key_file: k.pem }
receivers:
  grpc: { listen: "127.0.0.1:14317", tls: *files }
destinations:
  - &base
    name: a
    endpoint: a:4317
    # the token of the team
    headers: &h
      authorization: ${env:OSK_ALIAS_TOKEN}
  - name: b
    endpoint: b:4317
    headers: *h
  - <<: *base
    name: c
    timeout: 7s
  - <<: [{ timeout: 9s }, *base]
    name: d
`

// A save keeps the references of a mapping that several places share, and
// does not write their secret values.
func TestSaveKeepsReferencesBehindAliases(t *testing.T) {
	t.Setenv("OSK_ALIAS_TOKEN", "s3cret")
	path := filepath.Join(t.TempDir(), "osk.yaml")
	if err := os.WriteFile(path, []byte(aliasSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	live, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	live.Destinations[1].Timeout = Duration(3 * time.Second)
	if err := NewFile(path).Save(live, "", false); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	out := string(b)
	if strings.Contains(out, "s3cret") {
		t.Errorf("the save wrote the secret:\n%s", out)
	}
	if n := strings.Count(out, "authorization: ${env:OSK_ALIAS_TOKEN}"); n != 4 {
		t.Errorf("%d references, want 4:\n%s", n, out)
	}
	if !strings.Contains(out, "# the token of the team") || strings.ContainsAny(out, "*&") {
		t.Errorf("comment lost or an anchor left:\n%s", out)
	}
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !Same(again, live) {
		t.Errorf("the saved file is not the live config:\n%s", out)
	}
	for i, want := range []time.Duration{10 * time.Second, 3 * time.Second, 7 * time.Second, 9 * time.Second} {
		if d := again.Destinations[i]; time.Duration(d.Timeout) != want {
			t.Errorf("%s: timeout %v, want %v", d.Name, d.Timeout, want)
		}
	}
}

func TestResolveAliasesRefusesCycles(t *testing.T) {
	if _, err := render([]byte("destinations: &a [*a]\n"), Default()); err == nil {
		t.Error("an anchor that contains itself was accepted")
	}
}

func TestPercentageRefusesNaN(t *testing.T) {
	for _, src := range []string{
		"sampling: {head: {sampling_percentage: .nan}}",
		"destinations: [{name: a, type: blackhole, faults: {error_percent: .nan}}]",
	} {
		path := filepath.Join(t.TempDir(), "osk.yaml")
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Errorf("accepted: %s", src)
		}
	}
}
