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
		{"bad role", "role: worker\n", "role"},
		{"standalone with shared", "role: standalone\n" + shared, "standalone role does not use"},
		{"standalone with ingest", "ingest: {timeout: 1s}\n", "only the ingestor"},
		{"main needs shared", "role: main\n", "shared_storage is required"},
		{"main", "role: main\n" + shared, ""},
		{
			"main with receiver", "role: main\n" + shared + "receivers: {grpc: {listen: ':4317'}}\n",
			"receivers.grpc",
		},
		{
			"main with destination", "role: main\n" + shared + "destinations: [{name: b, type: blackhole}]\n",
			"destinations",
		},
		{"main with ingest", "role: main\n" + shared + "ingest: {timeout: 1s}\n", "only the ingestor"},
		{"ingestor", "role: ingestor\n" + shared, ""},
		{"ingestor with ui", "role: ingestor\n" + shared + "ui: {listen: ':8080'}\n", "no UI"},
		{"ingestor with reload", "role: ingestor\n" + shared + "config_file: {autosave: true}\n", "no UI"},
		{"ingestor with opamp", "role: ingestor\n" + shared + "opamp: {server: {listen: ':4320'}}\n", "management"},
		{"ingestor with opamp client", "role: ingestor\n" + shared + "opamp: {client: {endpoint: 'ws://x'}}\n", "from Main"},
		{"ingestor no metrics listener", "role: ingestor\n" + shared +
			"telemetry: {metrics: {prometheus: {listen: ''}}}\n", "serves its metrics only there"},
		{"ingestor metrics off", "role: ingestor\n" + shared +
			"telemetry: {metrics: {prometheus: {enabled: false, listen: ''}}}\n", ""},
		{"ingestor with captures", "role: ingestor\n" + shared +
			"captures: [{name: c, signal: traces}]\n", "captures"},
		{"analyzer", "role: analyzer\n" + shared, ""},
		{"analyzer with captures", "role: analyzer\n" + shared +
			"captures: [{name: c, signal: traces}]\n", "takes its captures from Main"},
		{"main with captures", "role: main\n" + shared + "captures: [{name: c, signal: traces}]\n", ""},
		{"analyzer with kafka", "role: analyzer\n" + shared +
			"receivers: {kafka: {brokers: [b:9092]}}\n", "receivers.kafka"},
		{"kafka log", "role: analyzer\n" + shared + "kafka_log: {brokers: [b:9092]}\n", ""},
		{"kafka log without brokers", "role: main\n" + shared + "kafka_log: {topic: t}\n", "kafka_log.brokers"},
		{
			"kafka log with bad sasl", "role: ingestor\n" + shared +
				"kafka_log: {brokers: [b:9092], sasl: {mechanism: x, username: u, password: p}}\n", "kafka_log",
		},
		{"kafka log in standalone", "kafka_log: {brokers: [b:9092]}\n", "standalone role does not use it"},
		{"analyzer section", "role: analyzer\n" + shared + "analyzer: {max_partitions: 2}\n", ""},
		{
			"ingestor with analyzer", "role: ingestor\n" + shared + "analyzer: {max_partitions: 2}\n",
			"only the analyzer",
		},
		{
			"short lease", "role: analyzer\n" + shared + "analyzer: {lease_ttl: 2s, poll_interval: 1s}\n",
			"lease_ttl",
		},
		{"negative batch", "role: analyzer\n" + shared + "analyzer: {batch_segments: -1}\n", "negative"},
		{"one segment compaction", "role: analyzer\n" + shared +
			"analyzer: {compaction: {max_segments: 1}}\n", "max_segments"},
		{"negative compaction parallelism", "role: analyzer\n" + shared +
			"analyzer: {compaction: {parallelism: -1}}\n", "negative"},
		{"bad shared type", "role: analyzer\nshared_storage: {type: x}\n", "shared_storage.type"},
		{"file without dir", "role: analyzer\nshared_storage: {type: file}\n", "needs dir"},
		{"s3 without bucket", "role: analyzer\nshared_storage: {type: s3}\n", "s3.bucket"},
		{
			"bad partitions", "role: analyzer\nshared_storage: {type: file, dir: d, partitions: 2000}\n",
			"partitions",
		},
		{
			"show_gone too long", "role: main\nshared_storage: {type: file, dir: d}\ncluster: {show_gone: 25h}\n",
			"show_gone",
		},
		{
			"main with sqlite", "role: main\n" + shared + "storage: {type: sqlite, data_dir: d}\n",
			"keeps its captures in shared_storage",
		},
		{
			"analyzer with s3 store", "role: analyzer\n" + shared + "storage: {s3: {bucket: b}}\n",
			"keeps its captures in shared_storage",
		},
		{
			"ingestor with file type", "role: ingestor\n" + shared + "storage: {type: file}\n",
			"keeps its captures in shared_storage",
		},
		{"analyzer retention", "role: analyzer\n" + shared +
			"storage: {data_dir: d, raw: {max_age: 1h}, stats: {enabled: false}}\n", ""},
		{"bad listen", "telemetry: {metrics: {prometheus: {listen: nope}}}\n", "host:port"},
		{"metrics on a health path", "telemetry: {metrics: {prometheus: {path: /livez}}}\n", "is a health check"},
		{"metrics on the UI path", "telemetry: {metrics: {prometheus: {path: /}}}\n", "must start with /"},
		{"metrics path with a wildcard", "telemetry: {metrics: {prometheus: {path: '/{x}'}}}\n", "braces"},
		{"reload on a health path", "config_file: {reload: {path: /leaderz, method: GET}}\n", "is a health check"},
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
	c, err := parse([]byte("role: ingestor\n" + shared))
	if err != nil {
		t.Fatal(err)
	}
	in := c.Ingest
	if c.Receivers.GRPC.Listen == "" || c.UI.Listen != "" || !in.RawOn() || in.Timeout.D() != 10*time.Second ||
		in.MaxEventSize != 4<<20 || in.Segment.MaxAge.D() != 50*time.Millisecond ||
		c.Telemetry.Metrics.Prometheus.Listen != DefaultPrometheusListen || !c.Headless() {
		t.Errorf("ingestor defaults %+v %+v", in, c.Receivers.GRPC)
	}
	c, err = parse([]byte("role: main\n" + shared))
	if err != nil {
		t.Fatal(err)
	}
	if c.Receivers.GRPC.Listen != "" || c.UI.Listen == "" || c.Headless() || !c.Distributed() {
		t.Errorf("main defaults %+v", c)
	}
	c, err = parse([]byte("role: analyzer\n" + shared))
	if err != nil {
		t.Fatal(err)
	}
	an := c.Analyzer
	if an.LeaseTTL.D() != 30*time.Second || an.CheckpointInterval.D() != 5*time.Second || an.BatchSegments != 16 ||
		an.Compaction.Interval.D() != time.Minute || an.Compaction.Parallelism != 2 || an.Retention.MaxAge.D() != 24*time.Hour {
		t.Errorf("analyzer defaults %+v", an)
	}
	if c, _ := parse(nil); c.Role != RoleStandalone || c.Distributed() {
		t.Errorf("standalone %q", c.Role)
	}
}

func TestSharedStorageRedacted(t *testing.T) {
	c, err := parse([]byte("role: main\nshared_storage: {type: s3, s3: {bucket: b, secret_key: s}}\n"))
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
	c, err := parse([]byte("role: main\nshared_storage: {type: s3, encryption: {key: " + key +
		", previous_keys: [" + key + "]}, s3: {bucket: b, sse: aws:kms, sse_kms_key_id: k}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if ci, err := c.SharedStorage.Cipher(); err != nil || ci == nil {
		t.Errorf("cipher %v", err)
	}
	r := c.Redacted().SharedStorage
	if r.Encryption.Key != redactedValue || r.Encryption.PreviousKeys[0] != redactedValue || c.SharedStorage.Encryption.Key != key {
		t.Errorf("keys not redacted: %+v", r)
	}
	for body, want := range map[string]string{
		"encryption: {key: nope}":                         "encryption.key",
		"s3: {bucket: b, sse: x}":                         "s3.sse",
		"s3: {bucket: b, sse_kms_key_id: k}":              "sse_kms_key_id",
		"s3: {bucket: b, sse: AES256, sse_kms_key_id: k}": "sse_kms_key_id",
	} {
		typ := "file, dir: d"
		if strings.HasPrefix(body, "s3") {
			typ = "s3"
		}
		_, err := parse([]byte("role: main\nshared_storage: {type: " + typ + ", " + body + "}\n"))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", body, err, want)
		}
	}
}
