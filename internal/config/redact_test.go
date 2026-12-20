package config

import (
	"strings"
	"testing"
)

func TestRedactYAML(t *testing.T) {
	src := `# keep me
destinations:
  - name: main
    endpoint: collector:4317 # the backend
    headers:
      authorization: Bearer abc
      x-api-key: ${env:KEY}
      empty: ""
    kafka: {sasl: {mechanism: PLAIN, username: u, password: hunter2}}
ui:
  auth:
    session_secret: zz-s1
    basic: {users: [{username: admin, password_hash: $2a$10$x}]}
    oidc: {client_id: osk, client_secret: zz-s2}
opamp: {tokens: [zz-t1, "${file:/secrets/t}"]}
capture: {storage: {s3: {access_key: ak, secret_key: zz-sk}, encryption_key: zz-ek, previous_encryption_keys: [zz-pk]}}
`
	out, err := RedactYAML([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, secret := range []string{"Bearer abc", "hunter2", "zz-s1", "$2a$10$x", "zz-s2", "zz-t1", "zz-sk", "zz-ek", "zz-pk"} {
		if strings.Contains(got, secret) {
			t.Errorf("secret %q is in:\n%s", secret, got)
		}
	}
	for _, keep := range []string{
		"# keep me", "# the backend", "${env:KEY}", "${file:/secrets/t}", "username: u", "access_key: ak",
		"client_id: osk", `empty: ""`, "authorization: <redacted>",
	} {
		if !strings.Contains(got, keep) {
			t.Errorf("%q is missing from:\n%s", keep, got)
		}
	}
	if _, err := RedactYAML([]byte("a: [")); err == nil {
		t.Error("bad YAML: want an error")
	}
}

func TestDownload(t *testing.T) {
	path := writeConfig(t)
	live, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	live.Destinations[0].Headers["x-other"] = "plain-secret"
	name, data, err := NewFile(path).Download(live)
	if err != nil {
		t.Fatal(err)
	}
	if name != "osk.yaml" {
		t.Errorf("name %q", name)
	}
	got := string(data)
	if strings.Contains(got, "plain-secret") || strings.Contains(got, "s3cret") {
		t.Errorf("secret in download:\n%s", got)
	}
	if !strings.Contains(got, "${env:OSK_FILE_KEY}") || !strings.Contains(got, "# the main backend") {
		t.Errorf("download lost the file look:\n%s", got)
	}
	name, _, err = NewFile("").Download(live)
	if err != nil || name != "otel-swissknife.yaml" {
		t.Errorf("no file: %q %v", name, err)
	}
}
