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

func TestStorage(t *testing.T) {
	cfg, err := parse([]byte(`
storage:
  type: s3
  s3: { bucket: b, access_key: k, secret_key: s3cret }
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Storage.Raw.MaxAge.D() != 24*time.Hour || cfg.Storage.Raw.MaxSize != 1<<30 {
		t.Errorf("retention defaults %+v", cfg.Storage.Raw)
	}
	st := cfg.Storage.Stats
	if !st.On() || len(st.Levels()) != 2 || st.Levels()[1].Keep != 90*24*time.Hour || st.TopKeys != 100 {
		t.Errorf("stats defaults %+v", st)
	}
	if r := cfg.Redacted().Storage.S3; r.SecretKey != redactedValue || cfg.Storage.S3.SecretKey != "s3cret" {
		t.Errorf("redacted %+v", r)
	}
	k := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	cfg, err = parse([]byte("storage: { data_dir: /tmp/x, encryption: {key: " + k +
		", previous_keys: [" + k + "]} }\n"))
	if err != nil {
		t.Fatal(err)
	}
	if r := cfg.Redacted().Storage; r.Encryption.Key != redactedValue || r.Encryption.PreviousKeys[0] != redactedValue ||
		cfg.Storage.Encryption.Key != k {
		t.Errorf("redacted keys %+v", r)
	}
	for _, bad := range []string{
		"storage: { encryption: { key: short } }",
		"storage: { type: sqlite }",
		"storage: { stats: { resolutions: [{ step: 10m, keep: 1d }] } }",
		"capture: { data_dir: /tmp/x }",
	} {
		if _, err := parse([]byte(bad + "\n")); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	cfg, err = parse([]byte("storage: { stats: { enabled: false, resolutions: [{ step: 5m, keep: 1d }] } }\n"))
	if err != nil || cfg.Storage.Stats.On() || cfg.Storage.Stats.Levels()[0].Step != 5*time.Minute {
		t.Errorf("stats off: %+v %v", cfg.Storage.Stats, err)
	}
}

func TestReloadEndpoint(t *testing.T) {
	cfg, err := parse([]byte("config_file:\n  reload: { method: put }\n"))
	if err != nil {
		t.Fatal(err)
	}
	if r := cfg.File.Reload; r.Path != "/-/reload" || r.Method != http.MethodPut || r.NoAuth {
		t.Errorf("reload %+v", r)
	}
	for _, bad := range []string{"path: /api/v1/reload", "path: reload", "method: \"PO ST\""} {
		if _, err := parse([]byte("config_file:\n  reload: { " + bad + " }\n")); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}
