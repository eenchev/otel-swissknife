package config

import (
	"errors"
	"fmt"
	"net"
	"reflect"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/eenchev/otel-swissknife/internal/storage"
)

// Roles of the process (docs/roles.md).
const (
	// RoleStandalone is the complete app in one process, with no shared
	// storage (the default).
	RoleStandalone = "standalone"
	// RoleMain serves the UI and the API of a distributed setup. It does
	// not receive or analyze telemetry.
	RoleMain = "main"
	// RoleIngestor receives and forwards telemetry and writes each
	// request to the shared storage before it accepts the request. It has
	// no UI and no API.
	RoleIngestor = "ingestor"
	// RoleAnalyzer reads the shared storage and captures and inspects the
	// telemetry. It has no UI and no API.
	RoleAnalyzer = "analyzer"
)

// Runtime is the role of the process. Change it with a restart only.
type Runtime struct {
	Role string `yaml:"role,omitempty" json:"role"`
}

// Headless tells whether the role has no UI and no API.
func (r Runtime) Headless() bool { return r.Role == RoleIngestor || r.Role == RoleAnalyzer }

// Distributed tells whether the role uses the shared storage.
func (r Runtime) Distributed() bool { return r.Role != RoleStandalone && r.Role != "" }

// SharedStorage is the storage that the distributed roles share: an
// S3-compatible bucket, or a folder for tests and development. The roles
// communicate only through it.
type SharedStorage struct {
	Type string `yaml:"type" json:"type"` // s3 | file
	// Dir is the folder of type file.
	Dir string            `yaml:"dir,omitempty" json:"dir,omitempty"`
	S3  *storage.S3Config `yaml:"s3,omitempty" json:"s3,omitempty"`
	// Partitions is the number of archive partitions. The first process
	// that opens the archive writes it; later processes use that value.
	Partitions int `yaml:"partitions,omitempty" json:"partitions,omitempty"`
	// EncryptionKey (base64, 32 bytes) encrypts every object with
	// AES-256-GCM before it leaves the process. All processes need the
	// same key.
	EncryptionKey string `yaml:"encryption_key,omitempty" json:"encryption_key,omitempty"`
	// PreviousEncryptionKeys only decrypt: the keys before a rotation.
	PreviousEncryptionKeys []string `yaml:"previous_encryption_keys,omitempty" json:"previous_encryption_keys,omitempty"`
	// EncryptionAllowPlaintext reads objects without encryption while a
	// key is set, to migrate.
	EncryptionAllowPlaintext bool `yaml:"encryption_allow_plaintext,omitempty" json:"encryption_allow_plaintext,omitempty"`
	// StatusInterval is the time between two status snapshots of the
	// process (the heartbeat that Main reads). Default 10s.
	StatusInterval Duration `yaml:"status_interval,omitempty" json:"status_interval,omitempty"`
	// CommandPoll is how often an ingestor reads the commands of Main
	// (the Send page of Main, docs/cluster.md). Default 1s.
	CommandPoll Duration `yaml:"command_poll,omitempty" json:"command_poll,omitempty"`
	// DisableCommands stops an ingestor from running the commands of Main.
	DisableCommands bool `yaml:"disable_commands,omitempty" json:"disable_commands,omitempty"`
	// SettleTime is how long a change of the live analyzers or of an
	// ingestor must stay before the cluster acts on it: the analyzers move
	// leases, Main sends its commands to a new ingestor boot. Default 1m.
	SettleTime Duration `yaml:"settle_time,omitempty" json:"settle_time,omitempty"`
	// ShowGone is how long Main still shows a process that stopped or
	// went away in the diagram of the Cluster page. Default 1h.
	ShowGone Duration `yaml:"show_gone,omitempty" json:"show_gone,omitempty"`
	// DisableSettings stops an ingestor from applying the desired
	// settings of Main (docs/cluster.md#settings-from-main).
	DisableSettings bool `yaml:"disable_settings,omitempty" json:"disable_settings,omitempty"`
	// SettingsEditors are the users of Main (basic:<name>, oidc:<email>
	// or anonymous) that can change the desired settings of the
	// ingestors. Empty: nobody, the settings are read-only.
	SettingsEditors []string `yaml:"settings_editors,omitempty" json:"settings_editors,omitempty"`
	// TrafficEditors can also switch receivers and destinations on or
	// off and inject faults: changes that can stop production traffic.
	TrafficEditors []string `yaml:"traffic_editors,omitempty" json:"traffic_editors,omitempty"`
	// PreflightTimeout is how long Main waits for the running instances
	// to check a candidate of the cluster-wide settings (default 10s).
	PreflightTimeout Duration `yaml:"preflight_timeout,omitempty" json:"preflight_timeout,omitempty"`
}

// Cipher is the client-side encryption of the shared storage; nil when
// no key is set.
func (s *SharedStorage) Cipher() (*storage.Cipher, error) {
	return storage.NewCipher("shared_storage", s.EncryptionKey, s.PreviousEncryptionKeys, s.EncryptionAllowPlaintext)
}

// Ingest configures how an ingestor writes the requests to the shared
// storage. Only the ingestor role uses it.
type Ingest struct {
	// Raw keeps the original payload in each event (default true).
	Raw *bool `yaml:"raw,omitempty" json:"raw,omitempty"`
	// Timeout is the longest wait for the durable write of one request.
	// When it expires, the client gets a retryable error.
	Timeout Duration `yaml:"timeout,omitempty" json:"timeout"`
	// MaxEventSize is the largest event in a segment. The payloads of a
	// larger event go to a payload object; the event keeps a reference.
	MaxEventSize ByteSize `yaml:"max_event_size,omitempty" json:"max_event_size"`
	// MaxPending is the most bytes that wait for their write. More
	// requests get a retryable error (backpressure).
	MaxPending ByteSize `yaml:"max_pending,omitempty" json:"max_pending"`
	// ResultsInterval is the time between two writes of the delivery
	// results: what the destinations answered.
	ResultsInterval Duration `yaml:"results_interval,omitempty" json:"results_interval"`
	// Segment sets when a segment is sealed and written.
	Segment Segment `yaml:"segment,omitempty" json:"segment"`
}

// Segment sets the limits of one archive segment: the first limit that a
// segment reaches seals it.
type Segment struct {
	MaxSize   ByteSize `yaml:"max_size,omitempty" json:"max_size"`
	MaxEvents int      `yaml:"max_events,omitempty" json:"max_events"`
	MaxAge    Duration `yaml:"max_age,omitempty" json:"max_age"`
}

// RawOn tells whether the events keep the original payload.
func (in Ingest) RawOn() bool { return in.Raw == nil || *in.Raw }

func (in *Ingest) defaults() {
	orDefault(&in.Timeout, Duration(10*time.Second))
	orDefault(&in.MaxEventSize, ByteSize(4<<20))
	orDefault(&in.MaxPending, ByteSize(64<<20))
	orDefault(&in.ResultsInterval, Duration(time.Second))
	orDefault(&in.Segment.MaxSize, ByteSize(8<<20))
	orDefault(&in.Segment.MaxEvents, 10000)
	orDefault(&in.Segment.MaxAge, Duration(200*time.Millisecond))
}

// Analyzer configures how an analyzer processes the shared archive. Only
// the analyzer role uses it.
type Analyzer struct {
	// LeaseTTL is how long a partition lease stays valid without a
	// renewal. Another analyzer takes the partition after it.
	LeaseTTL Duration `yaml:"lease_ttl,omitempty" json:"lease_ttl"`
	// PollInterval is the time between two reads of the archive.
	PollInterval Duration `yaml:"poll_interval,omitempty" json:"poll_interval"`
	// BatchSegments is the most segments of one stream in one step.
	BatchSegments int `yaml:"batch_segments,omitempty" json:"batch_segments"`
	// ReadParallelism is the most segment reads, and the most streams,
	// at the same time.
	ReadParallelism int `yaml:"read_parallelism,omitempty" json:"read_parallelism"`
	// MaxPartitions is the most partitions that the analyzer holds (0:
	// all that are free).
	MaxPartitions int `yaml:"max_partitions,omitempty" json:"max_partitions"`
	// CheckpointInterval is the time between two saves of the results,
	// each followed by the checkpoint moves.
	CheckpointInterval Duration `yaml:"checkpoint_interval,omitempty" json:"checkpoint_interval"`
	// DedupWindow is the count of recent event ids that drop duplicates.
	DedupWindow int `yaml:"dedup_window,omitempty" json:"dedup_window"`
	// Compaction merges the processed segments.
	Compaction Compaction `yaml:"compaction,omitempty" json:"compaction"`
	// Retention removes the processed segments after MaxAge.
	Retention ArchiveRetention `yaml:"retention,omitempty" json:"retention"`
	// Tail bounds the sample of recent items that the analyzer sends to
	// the live tails of Main.
	Tail AnalyzerTail `yaml:"tail,omitempty" json:"tail"`
}

// AnalyzerTail sets the newest items that an analyzer writes for the live
// tails of Main at each shared_storage.status_interval, for each signal.
type AnalyzerTail struct {
	Disabled bool     `yaml:"disabled,omitempty" json:"disabled,omitempty"`
	MaxItems int      `yaml:"max_items,omitempty" json:"max_items"`
	MaxSize  ByteSize `yaml:"max_size,omitempty" json:"max_size"`
}

// Compaction sets how often and how much the analyzer compacts.
type Compaction struct {
	Disabled    bool     `yaml:"disabled,omitempty" json:"disabled,omitempty"`
	Interval    Duration `yaml:"interval,omitempty" json:"interval"`
	MaxSize     ByteSize `yaml:"max_size,omitempty" json:"max_size"`
	MaxSegments int      `yaml:"max_segments,omitempty" json:"max_segments"`
	// Parallelism is how many partitions the compaction and the retention
	// work on at the same time.
	Parallelism int `yaml:"parallelism,omitempty" json:"parallelism"`
}

// ArchiveRetention is the age after which the processed segments go.
type ArchiveRetention struct {
	MaxAge Duration `yaml:"max_age,omitempty" json:"max_age"`
}

func (an *Analyzer) defaults() {
	orDefault(&an.LeaseTTL, Duration(30*time.Second))
	orDefault(&an.PollInterval, Duration(time.Second))
	orDefault(&an.BatchSegments, 16)
	orDefault(&an.ReadParallelism, 8)
	orDefault(&an.DedupWindow, 100000)
	orDefault(&an.CheckpointInterval, Duration(5*time.Second))
	orDefault(&an.Compaction.Interval, Duration(time.Minute))
	orDefault(&an.Compaction.MaxSize, ByteSize(64<<20))
	orDefault(&an.Compaction.MaxSegments, 100)
	orDefault(&an.Compaction.Parallelism, 2)
	orDefault(&an.Retention.MaxAge, Duration(24*time.Hour))
	orDefault(&an.Tail.MaxItems, 200)
	orDefault(&an.Tail.MaxSize, ByteSize(1<<20))
}

// validate checks the counts, sets the defaults and checks the times.
func (an *Analyzer) validate() error {
	if an.BatchSegments < 0 || an.ReadParallelism < 0 || an.MaxPartitions < 0 || an.DedupWindow < 0 ||
		an.Compaction.MaxSegments < 0 || an.Compaction.Parallelism < 0 || an.Tail.MaxItems < 0 {
		return errors.New("analyzer: counts must not be negative")
	}
	an.defaults()
	switch {
	case an.LeaseTTL.D() < 3*an.PollInterval.D():
		return errors.New("analyzer.lease_ttl must be at least 3 poll_interval")
	case an.Compaction.MaxSegments == 1:
		return errors.New("analyzer.compaction.max_segments must be at least 2")
	}
	return nil
}

// DefaultPrometheusListen is the metrics listener of the headless roles.
const DefaultPrometheusListen = "0.0.0.0:9464"

// peekRole reads runtime.role before the full decode: the defaults
// depend on the role.
func peekRole(raw []byte) string {
	var doc struct {
		Runtime Runtime `yaml:"runtime"`
	}
	_ = yaml.Unmarshal(raw, &doc) // the strict decode reports errors
	return doc.Runtime.Role
}

// DefaultFor returns the configuration of a role without a file. Only
// the standalone and ingestor roles receive telemetry, and only the
// standalone and main roles have a UI.
func DefaultFor(role string) *Config {
	c := Default()
	c.Runtime.Role = role
	switch role {
	case RoleMain:
		c.Receivers = Receivers{}
	case RoleIngestor:
		c.UI = UI{}
		c.Telemetry.Metrics.Prometheus.Listen = DefaultPrometheusListen
	case RoleAnalyzer:
		c.Receivers, c.UI = Receivers{}, UI{}
		c.Telemetry.Metrics.Prometheus.Listen = DefaultPrometheusListen
	}
	return c
}

// validateRole checks the role and the sections that each role may
// have. A section that the role does not use is an error, not ignored.
func (c *Config) validateRole() error {
	switch c.Runtime.Role {
	case "":
		c.Runtime.Role = RoleStandalone
	case RoleStandalone, RoleMain, RoleIngestor, RoleAnalyzer:
	default:
		return errors.New("runtime.role must be standalone, main, ingestor or analyzer")
	}
	role := c.Runtime.Role
	if err := c.checkSections(); err != nil {
		return err
	}
	if !c.Runtime.Distributed() {
		if c.SharedStorage != nil {
			return errors.New("shared_storage: the standalone role does not use it")
		}
		return nil
	}
	if c.SharedStorage == nil {
		return fmt.Errorf("shared_storage is required for the %s role", role)
	}
	if err := c.SharedStorage.validate(); err != nil {
		return err
	}
	switch role {
	case RoleMain:
		if err := c.LeaderElection.validate(); err != nil {
			return err
		}
	case RoleIngestor:
		c.Ingest.defaults()
	case RoleAnalyzer:
		if err := c.Analyzer.validate(); err != nil {
			return err
		}
	}
	return errors.Join(c.checkHeadless(), c.checkNoData())
}

// checkSections refuses a section that only another role uses.
func (c *Config) checkSections() error {
	role := c.Runtime.Role
	for _, s := range []struct {
		section, role string
		value         any
	}{
		{"ingest", RoleIngestor, c.Ingest},
		{"analyzer", RoleAnalyzer, c.Analyzer},
		{"leader_election", RoleMain, c.LeaderElection},
	} {
		if role != s.role && !reflect.ValueOf(s.value).IsZero() {
			return fmt.Errorf("%s: only the %s role uses it, not the %s role", s.section, s.role, role)
		}
	}
	return nil
}

// checkCaptureStore refuses a capture store of its own in the distributed
// roles: their captures and stats history are in the shared storage
// (docs/roles.md#capture-store), thus the analyzers save their results
// where Main reads them. storage.data_dir keeps only the instance id
// there; storage.raw and storage.stats still set the retention.
func (c *Config) checkCaptureStore() error {
	sc := c.Storage.Config
	if sc.Type != "" || sc.S3 != nil || sc.SQLitePath != "" || sc.EncryptionKey != "" ||
		len(sc.PreviousEncryptionKeys) > 0 || sc.EncryptionAllowPlaintext {
		return fmt.Errorf("storage: the %s role keeps its captures in shared_storage (captures/v1/): "+
			"remove storage.type, s3, sqlite_path and the encryption settings (use shared_storage.encryption_key)",
			c.Runtime.Role)
	}
	return nil
}

// checkHeadless refuses the UI, API and management settings in the
// ingestor and analyzer roles.
func (c *Config) checkHeadless() error {
	if !c.Runtime.Headless() {
		return nil
	}
	role := c.Runtime.Role
	switch {
	case !reflect.ValueOf(c.UI).IsZero():
		return fmt.Errorf("ui: the %s role has no UI and no API; remove the ui section", role)
	case !reflect.ValueOf(c.File).IsZero():
		return fmt.Errorf("config: the %s role has no UI; autosave and the reload endpoint are off (SIGHUP reloads)",
			role)
	case c.OpAMP.Listen != "":
		return fmt.Errorf("opamp: the %s role has no management endpoints", role)
	case c.OpAMP.Client.Enabled:
		return fmt.Errorf("opamp.client: the %s role takes its settings from Main; set it in the config of Main", role)
	case c.Telemetry.Metrics.Prometheus.Listen == "" && !c.Telemetry.Metrics.Prometheus.Disabled:
		return fmt.Errorf("telemetry.metrics.prometheus.listen: the %s role serves its metrics only there", role)
	}
	return nil
}

// checkNoData refuses the receivers and destinations in the main and
// analyzer roles, and the captures in the ingestor and analyzer roles:
// Main owns the captures (docs/cluster.md).
func (c *Config) checkNoData() error {
	role := c.Runtime.Role
	if role != RoleMain && len(c.Captures) > 0 {
		return fmt.Errorf("captures: the %s role takes its captures from Main; set them in the config of Main", role)
	}
	if role == RoleIngestor {
		return nil
	}
	for kind, l := range c.Receivers.Listeners() {
		if l.Listen != "" {
			return fmt.Errorf("receivers.%s: the %s role does not receive telemetry", kind, role)
		}
	}
	switch {
	case c.Receivers.Kafka != nil:
		return fmt.Errorf("receivers.kafka: the %s role does not receive telemetry", role)
	case len(c.Destinations) > 0:
		return fmt.Errorf("destinations: the %s role does not forward telemetry", role)
	}
	return nil
}

func (s *SharedStorage) validateType() error {
	switch s.Type {
	case "file":
		if s.Dir == "" {
			return errors.New("shared_storage: type file needs dir")
		}
	case "s3":
		if s.S3 == nil || s.S3.Bucket == "" {
			return errors.New("shared_storage: type s3 needs s3.bucket")
		}
	default:
		return errors.New("shared_storage.type must be s3 or file")
	}
	return nil
}

func (s *SharedStorage) validate() error {
	if err := s.validateType(); err != nil {
		return err
	}
	orDefault(&s.StatusInterval, Duration(10*time.Second))
	orDefault(&s.CommandPoll, Duration(time.Second))
	orDefault(&s.SettleTime, Duration(time.Minute))
	orDefault(&s.ShowGone, Duration(time.Hour))
	orDefault(&s.PreflightTimeout, Duration(10*time.Second))
	if s.PreflightTimeout < 0 || s.PreflightTimeout > Duration(5*time.Minute) {
		return errors.New("shared_storage.preflight_timeout must be from 0 (default 10s) to 5m")
	}
	if s.ShowGone < 0 || s.ShowGone > Duration(24*time.Hour) {
		return errors.New("shared_storage.show_gone must be from 0 (default 1h) to 24h")
	}
	if s.SettleTime < 0 {
		return errors.New("shared_storage.settle_time must not be negative")
	}
	if s.Partitions < 0 || s.Partitions > 1024 {
		return errors.New("shared_storage.partitions must be from 1 to 1024 (0: default 8)")
	}
	if s.S3 != nil {
		if _, err := s.S3.ServerSide(); err != nil {
			return fmt.Errorf("shared_storage: %w", err)
		}
	}
	_, err := s.Cipher()
	return err
}

// redacted hides the S3 secret key and the encryption keys.
func (s *SharedStorage) redacted() *SharedStorage {
	if s == nil {
		return nil
	}
	x := *s
	if s.S3 != nil && s.S3.SecretKey != "" {
		s3 := *s.S3
		s3.SecretKey = redactedValue
		x.S3 = &s3
	}
	if x.EncryptionKey != "" {
		x.EncryptionKey = redactedValue
	}
	if n := len(x.PreviousEncryptionKeys); n > 0 {
		x.PreviousEncryptionKeys = slices.Repeat([]string{redactedValue}, n)
	}
	return &x
}

// checkListen checks a host:port listen address; empty is off.
func checkListen(field, addr string) error {
	if addr == "" {
		return nil
	}
	if _, _, err := net.SplitHostPort(addr); err != nil || strings.HasSuffix(addr, ":") {
		return fmt.Errorf("%s: %q is not host:port", field, addr)
	}
	return nil
}

// validateUI checks the UI section of the roles that have a UI.
func (c *Config) validateUI() error {
	if c.Runtime.Headless() {
		return nil
	}
	return c.UI.validate()
}
