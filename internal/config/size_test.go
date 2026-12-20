package config

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

func TestByteSize(t *testing.T) {
	for in, want := range map[string]ByteSize{
		"1024": 1024, "1KiB": 1024, "500MB": 500e6, "1.5 GiB": 3 << 29, "2TB": 2e12, "10B": 10,
	} {
		if got, err := ParseByteSize(in); err != nil || got != want {
			t.Errorf("%s: %d %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "-1", "1XB", "MB"} {
		if _, err := ParseByteSize(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for b, want := range map[ByteSize]string{1 << 30: "1GiB", 1536: "1536", 0: "0", 5 << 20: "5MiB"} {
		if b.String() != want {
			t.Errorf("%d: %s", b, b.String())
		}
	}
	var r Retention
	if err := yaml.Unmarshal([]byte("max_age: 7d\nmax_size: 2GiB\n"), &r); err != nil || r.MaxAge.D() != 7*24*time.Hour || r.MaxSize != 2<<30 {
		t.Errorf("yaml: %+v %v", r, err)
	}
	if err := yaml.Unmarshal([]byte("max_age: xd\n"), &r); err == nil {
		t.Error("bad days accepted")
	}
	if err := json.Unmarshal([]byte(`{"max_age":"1h","max_size":100}`), &r); err != nil || r.MaxSize != 100 {
		t.Errorf("json: %+v %v", r, err)
	}
	if err := json.Unmarshal([]byte(`{"max_size":"1MB"}`), &r); err != nil || r.MaxSize != 1e6 {
		t.Errorf("json string: %+v %v", r, err)
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	y, _ := yaml.Marshal(r)
	if string(b) != `{"max_age":"1h0m0s","max_size":"1000000"}` || string(y) != "max_age: 1h0m0s\nmax_size: \"1000000\"\n" {
		t.Errorf("marshal %s %s", b, y)
	}
}

func TestCaptureStorage(t *testing.T) {
	cfg, err := parse([]byte(`
capture:
  storage:
    type: s3
    s3: { bucket: b, access_key: k, secret_key: s3cret }
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Capture.Retention.MaxAge.D() != 7*24*time.Hour || cfg.Capture.Retention.MaxSize != 1<<30 {
		t.Errorf("retention defaults %+v", cfg.Capture.Retention)
	}
	if r := cfg.Redacted().Capture.Storage.S3; r.SecretKey != redactedValue || cfg.Capture.Storage.S3.SecretKey != "s3cret" {
		t.Errorf("redacted %+v", r)
	}
	k := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	cfg, err = parse([]byte("capture:\n  data_dir: /tmp/x\n  storage: { encryption_key: " + k +
		", previous_encryption_keys: [" + k + "] }\n"))
	if err != nil {
		t.Fatal(err)
	}
	if r := cfg.Redacted().Capture.Storage; r.EncryptionKey != redactedValue || r.PreviousEncryptionKeys[0] != redactedValue ||
		cfg.Capture.Storage.EncryptionKey != k {
		t.Errorf("redacted keys %+v", r)
	}
	if _, err := parse([]byte("capture:\n  storage: { encryption_key: short }\n")); err == nil {
		t.Error("bad key accepted")
	}
	if _, err := parse([]byte("capture:\n  storage: { type: sqlite }\n")); err == nil {
		t.Error("sqlite without a path accepted")
	}
}

func TestReloadEndpoint(t *testing.T) {
	cfg, err := parse([]byte("config:\n  reload: { method: put }\n"))
	if err != nil {
		t.Fatal(err)
	}
	if r := cfg.File.Reload; r.Path != "/-/reload" || r.Method != http.MethodPut || r.NoAuth {
		t.Errorf("reload %+v", r)
	}
	for _, bad := range []string{"path: /api/v1/reload", "path: reload", "method: \"PO ST\""} {
		if _, err := parse([]byte("config:\n  reload: { " + bad + " }\n")); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}
