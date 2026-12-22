package config

import (
	"strings"
	"testing"
	"time"
)

const shared = "shared_storage: {type: file, dir: /tmp/osk}\n"

func TestRoles(t *testing.T) {
	cases := []struct {
		name, yaml, err string
	}{
		{"standalone default", "", ""},
		{"bad role", "runtime: {role: worker}\n", "runtime.role"},
		{"standalone with shared", "runtime: {role: standalone}\n" + shared, "standalone role does not use"},
		{"standalone with ingest", "ingest: {timeout: 1s}\n", "only the ingestor"},
		{"main needs shared", "runtime: {role: main}\n", "shared_storage is required"},
		{"main", "runtime: {role: main}\n" + shared, ""},
		{
			"main with receiver", "runtime: {role: main}\n" + shared + "receivers: {grpc: {listen: ':4317'}}\n",
			"receivers.grpc",
		},
		{
			"main with destination", "runtime: {role: main}\n" + shared + "destinations: [{name: b, type: blackhole}]\n",
			"destinations",
		},
		{"main with ingest", "runtime: {role: main}\n" + shared + "ingest: {timeout: 1s}\n", "only the ingestor"},
		{"ingestor", "runtime: {role: ingestor}\n" + shared, ""},
		{"ingestor with ui", "runtime: {role: ingestor}\n" + shared + "ui: {listen: ':8080'}\n", "no UI"},
		{"ingestor with reload", "runtime: {role: ingestor}\n" + shared + "config: {autosave: true}\n", "no UI"},
		{"ingestor with opamp", "runtime: {role: ingestor}\n" + shared + "opamp: {listen: ':4320'}\n", "management"},
		{"ingestor with opamp client", "runtime: {role: ingestor}\n" + shared + "opamp: {client: {enabled: true, endpoint: 'ws://x'}}\n", "from Main"},
		{"ingestor no metrics listener", "runtime: {role: ingestor}\n" + shared +
			"telemetry: {metrics: {prometheus: {listen: ''}}}\n", "serves its metrics only there"},
		{"ingestor metrics off", "runtime: {role: ingestor}\n" + shared +
			"telemetry: {metrics: {prometheus: {disabled: true, listen: ''}}}\n", ""},
		{"ingestor with captures", "runtime: {role: ingestor}\n" + shared +
			"captures: [{name: c, signal: traces}]\n", "captures"},
		{"analyzer", "runtime: {role: analyzer}\n" + shared, ""},
		{"analyzer with captures", "runtime: {role: analyzer}\n" + shared +
			"captures: [{name: c, signal: traces}]\n", "takes its captures from Main"},
		{"main with captures", "runtime: {role: main}\n" + shared + "captures: [{name: c, signal: traces}]\n", ""},
		{"analyzer with kafka", "runtime: {role: analyzer}\n" + shared +
			"receivers: {kafka: {brokers: [b:9092]}}\n", "receivers.kafka"},
		{"analyzer section", "runtime: {role: analyzer}\n" + shared + "analyzer: {max_partitions: 2}\n", ""},
		{
			"ingestor with analyzer", "runtime: {role: ingestor}\n" + shared + "analyzer: {max_partitions: 2}\n",
			"only the analyzer",
		},
		{
			"short lease", "runtime: {role: analyzer}\n" + shared + "analyzer: {lease_ttl: 2s, poll_interval: 1s}\n",
			"lease_ttl",
		},
		{"negative batch", "runtime: {role: analyzer}\n" + shared + "analyzer: {batch_segments: -1}\n", "negative"},
		{"one segment compaction", "runtime: {role: analyzer}\n" + shared +
			"analyzer: {compaction: {max_segments: 1}}\n", "max_segments"},
		{"negative compaction parallelism", "runtime: {role: analyzer}\n" + shared +
			"analyzer: {compaction: {parallelism: -1}}\n", "negative"},
		{"bad shared type", "runtime: {role: analyzer}\nshared_storage: {type: x}\n", "shared_storage.type"},
		{"file without dir", "runtime: {role: analyzer}\nshared_storage: {type: file}\n", "needs dir"},
		{"s3 without bucket", "runtime: {role: analyzer}\nshared_storage: {type: s3}\n", "s3.bucket"},
		{
			"bad partitions", "runtime: {role: analyzer}\nshared_storage: {type: file, dir: d, partitions: 2000}\n",
			"partitions",
		},
		{
			"show_gone too long", "runtime: {role: main}\nshared_storage: {type: file, dir: d, show_gone: 25h}\n",
			"show_gone",
		},
		{
			"main with sqlite", "runtime: {role: main}\n" + shared + "storage: {type: sqlite, data_dir: d}\n",
			"keeps its captures in shared_storage",
		},
		{
			"analyzer with s3 store", "runtime: {role: analyzer}\n" + shared + "storage: {s3: {bucket: b}}\n",
			"keeps its captures in shared_storage",
		},
		{
			"ingestor with file type", "runtime: {role: ingestor}\n" + shared + "storage: {type: file}\n",
			"keeps its captures in shared_storage",
		},
		{"analyzer retention", "runtime: {role: analyzer}\n" + shared +
			"storage: {data_dir: d, raw: {max_age: 1h}, stats: {enabled: false}}\n", ""},
		{"bad listen", "telemetry: {metrics: {prometheus: {listen: nope}}}\n", "host:port"},
		{"metrics on a health path", "telemetry: {metrics: {prometheus: {path: /livez}}}\n", "is a health check"},
		{"metrics on the UI path", "telemetry: {metrics: {prometheus: {path: /}}}\n", "must start with /"},
		{"metrics path with a wildcard", "telemetry: {metrics: {prometheus: {path: '/{x}'}}}\n", "braces"},
		{"reload on a health path", "config: {reload: {path: /leaderz, method: GET}}\n", "is a health check"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parse([]byte(tc.yaml))
			if tc.err == "" && err != nil || tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)) {
				t.Errorf("got %v, want %q", err, tc.err)
			}
		})
	}
}

func TestRoleDefaults(t *testing.T) {
	c, err := parse([]byte("runtime: {role: ingestor}\n" + shared))
	if err != nil {
		t.Fatal(err)
	}
	in := c.Ingest
	if c.Receivers.GRPC.Listen == "" || c.UI.Listen != "" || !in.RawOn() || in.Timeout.D() != 10*time.Second ||
		in.MaxEventSize != 4<<20 || in.Segment.MaxAge.D() != 200*time.Millisecond ||
		c.Telemetry.Metrics.Prometheus.Listen != DefaultPrometheusListen || !c.Runtime.Headless() {
		t.Errorf("ingestor defaults %+v %+v", in, c.Receivers.GRPC)
	}
	c, err = parse([]byte("runtime: {role: main}\n" + shared))
	if err != nil {
		t.Fatal(err)
	}
	if c.Receivers.GRPC.Listen != "" || c.UI.Listen == "" || c.Runtime.Headless() || !c.Runtime.Distributed() {
		t.Errorf("main defaults %+v", c)
	}
	c, err = parse([]byte("runtime: {role: analyzer}\n" + shared))
	if err != nil {
		t.Fatal(err)
	}
	an := c.Analyzer
	if an.LeaseTTL.D() != 30*time.Second || an.CheckpointInterval.D() != 5*time.Second || an.BatchSegments != 16 ||
		an.Compaction.Interval.D() != time.Minute || an.Compaction.Parallelism != 2 || an.Retention.MaxAge.D() != 24*time.Hour {
		t.Errorf("analyzer defaults %+v", an)
	}
	if c, _ := parse(nil); c.Runtime.Role != RoleStandalone || c.Runtime.Distributed() {
		t.Errorf("standalone %q", c.Runtime.Role)
	}
}

func TestSharedStorageRedacted(t *testing.T) {
	c, err := parse([]byte("runtime: {role: main}\nshared_storage: {type: s3, s3: {bucket: b, secret_key: s}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if r := c.Redacted(); r.SharedStorage.S3.SecretKey != redactedValue || c.SharedStorage.S3.SecretKey != "s" {
		t.Error("secret key not redacted")
	}
	var none *SharedStorage
	if none.redacted() != nil {
		t.Error("nil")
	}
}

func TestSharedStorageEncryption(t *testing.T) {
	key := "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="
	c, err := parse([]byte("runtime: {role: main}\nshared_storage: {type: s3, encryption_key: " + key +
		", previous_encryption_keys: [" + key + "], s3: {bucket: b, sse: aws:kms, sse_kms_key_id: k}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if ci, err := c.SharedStorage.Cipher(); err != nil || ci == nil {
		t.Errorf("cipher %v", err)
	}
	r := c.Redacted().SharedStorage
	if r.EncryptionKey != redactedValue || r.PreviousEncryptionKeys[0] != redactedValue || c.SharedStorage.EncryptionKey != key {
		t.Errorf("keys not redacted: %+v", r)
	}
	for body, want := range map[string]string{
		"encryption_key: nope":                            "encryption_key",
		"s3: {bucket: b, sse: x}":                         "s3.sse",
		"s3: {bucket: b, sse_kms_key_id: k}":              "sse_kms_key_id",
		"s3: {bucket: b, sse: AES256, sse_kms_key_id: k}": "sse_kms_key_id",
	} {
		typ := "file, dir: d"
		if strings.HasPrefix(body, "s3") {
			typ = "s3"
		}
		_, err := parse([]byte("runtime: {role: main}\nshared_storage: {type: " + typ + ", " + body + "}\n"))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", body, err, want)
		}
	}
}
