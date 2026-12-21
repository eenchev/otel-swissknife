package config

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// Ingest roles (docs/ingest.md).
const (
	// RoleStandalone is one process with no internal Kafka (the default).
	RoleStandalone = "standalone"
	// RoleIngestor publishes each received request to the internal Kafka
	// before it accepts the request.
	RoleIngestor = "ingestor"
	// RoleWorker consumes the internal Kafka, archives the events and
	// inspects and captures them. It never forwards them.
	RoleWorker = "worker"
)

// DefaultIngestTopicPrefix starts the names of the internal topics: one
// topic for each signal, <prefix>.<signal>. The prefix holds the major
// version of the event schema.
const DefaultIngestTopicPrefix = "otel-swissknife.ingress.v1"

// Ingest is the distributed ingestion setup. Change it with a restart
// only.
type Ingest struct {
	Role string `yaml:"role,omitempty" json:"role"`
	// Kafka is the internal Kafka: brokers, client id, TLS and SASL. Its
	// topics and encoding are not used.
	Kafka *Kafka `yaml:"kafka,omitempty" json:"kafka,omitempty"`
	// TopicPrefix starts the internal topic names.
	TopicPrefix string `yaml:"topic_prefix,omitempty" json:"topic_prefix"`
	// Acks is all (default: all in-sync replicas, idempotent producer) or
	// leader (the leader only: an event can be lost).
	Acks string `yaml:"acks,omitempty" json:"acks"`
	// Timeout is the longest wait for the broker acknowledgement of one
	// event, retries included.
	Timeout Duration `yaml:"timeout,omitempty" json:"timeout"`
	// MaxEventSize is the largest encoded event. The topics (and the
	// brokers) must accept messages of this size.
	MaxEventSize ByteSize `yaml:"max_event_size,omitempty" json:"max_event_size"`
	// Raw keeps the original payload in each event (default true).
	Raw *bool `yaml:"raw,omitempty" json:"raw"`
	// GroupID is the consumer group of the workers.
	GroupID string `yaml:"group_id,omitempty" json:"group_id"`
	// InitialOffset is where a new worker group starts: earliest
	// (default) or latest.
	InitialOffset string `yaml:"initial_offset,omitempty" json:"initial_offset"`
	// Dedup is how many event ids a worker remembers to drop duplicates.
	Dedup int `yaml:"dedup,omitempty" json:"dedup"`
	// Archive keeps every consumed event. The worker role needs it: the
	// worker commits its offsets only after the archive has the events.
	Archive *IngestStore `yaml:"archive,omitempty" json:"archive,omitempty"`
	// PayloadStore keeps the payloads of events over max_event_size; the
	// event in Kafka has a reference. The ingestor writes and the worker
	// reads it, thus both need the same store (S3 for more than one host).
	// Without it, such requests are refused.
	PayloadStore *IngestStore `yaml:"payload_store,omitempty" json:"payload_store,omitempty"`
}

// IngestStore is a folder or an S3-compatible bucket for the archive or
// the payload store.
type IngestStore struct {
	Type string `yaml:"type" json:"type"` // file | s3
	// Dir is the folder of type file (default <data_dir>/ingress or
	// <data_dir>/ingress-payloads).
	Dir string            `yaml:"dir,omitempty" json:"dir,omitempty"`
	S3  *storage.S3Config `yaml:"s3,omitempty" json:"s3,omitempty"`
	// MaxAge removes objects older than this, once an hour. 0 keeps them
	// (for S3, a lifecycle rule of the bucket can do the same).
	MaxAge Duration `yaml:"max_age,omitempty" json:"max_age,omitempty"`
}

// RawOn tells whether the events keep the original payload.
func (in Ingest) RawOn() bool { return in.Raw == nil || *in.Raw }

// Active tells whether the role uses the internal Kafka.
func (in Ingest) Active() bool { return in.Role == RoleIngestor || in.Role == RoleWorker }

// Topic is the internal topic of a signal.
func (in Ingest) Topic(s model.Signal) string { return in.TopicPrefix + "." + string(s) }

func (in *Ingest) validate(dataDir string) error {
	switch in.Role {
	case "":
		in.Role = RoleStandalone
	case RoleStandalone, RoleIngestor, RoleWorker:
	default:
		return errors.New("ingest.role must be standalone, ingestor or worker")
	}
	if !in.Active() {
		return nil
	}
	if in.Kafka == nil || len(in.Kafka.Brokers) == 0 {
		return fmt.Errorf("ingest: kafka.brokers is required for the %s role", in.Role)
	}
	if err := in.Kafka.checkSASL("ingest"); err != nil {
		return err
	}
	if in.TopicPrefix == "" {
		in.TopicPrefix = DefaultIngestTopicPrefix
	}
	if !topicName.MatchString(in.TopicPrefix) {
		return fmt.Errorf("ingest.topic_prefix %q: use letters, digits, '.', '_' or '-'", in.TopicPrefix)
	}
	if err := in.defaults(); err != nil {
		return err
	}
	return in.validateArchive(dataDir)
}

var topicName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,200}$`)

func (in *Ingest) defaults() error {
	switch in.Acks {
	case "":
		in.Acks = "all"
	case "all", "leader":
	default:
		return errors.New("ingest.acks must be all or leader")
	}
	switch in.InitialOffset {
	case "":
		in.InitialOffset = "earliest"
	case "earliest", "latest":
	default:
		return errors.New("ingest.initial_offset must be earliest or latest")
	}
	orDefault(&in.Timeout, Duration(10*time.Second))
	orDefault(&in.MaxEventSize, ByteSize(8<<20))
	orDefault(&in.Dedup, 100000)
	if in.GroupID == "" {
		in.GroupID = "otel-swissknife-workers"
	}
	return nil
}

func (in *Ingest) validateArchive(dataDir string) error {
	if in.Role == RoleWorker && in.Archive == nil {
		return errors.New("ingest.archive is required for the worker role: the worker commits only archived events")
	}
	if in.Archive != nil && in.Role != RoleWorker {
		return errors.New("ingest.archive: only the worker role archives")
	}
	if err := in.Archive.validate("ingest.archive", dataDir, "ingress"); err != nil {
		return err
	}
	return in.PayloadStore.validate("ingest.payload_store", dataDir, "ingress-payloads")
}

func (a *IngestStore) validate(where, dataDir, sub string) error {
	if a == nil {
		return nil
	}
	switch a.Type {
	case "file":
		if a.Dir == "" && dataDir == "" {
			return fmt.Errorf("%s: type file needs dir or storage.data_dir", where)
		}
		if a.Dir == "" {
			a.Dir = strings.TrimRight(dataDir, "/") + "/" + sub
		}
	case "s3":
		if a.S3 == nil || a.S3.Bucket == "" {
			return fmt.Errorf("%s: type s3 needs s3.bucket", where)
		}
	default:
		return fmt.Errorf("%s.type must be file or s3", where)
	}
	return nil
}

// checkSASL checks the SASL mechanism, as normalize does.
func (k *Kafka) checkSASL(where string) error {
	s := k.SASL
	if s == nil {
		return nil
	}
	s.Mechanism = strings.ToUpper(s.Mechanism)
	switch s.Mechanism {
	case "PLAIN", "SCRAM-SHA-256", "SCRAM-SHA-512":
		return nil
	}
	return fmt.Errorf("%s: kafka.sasl.mechanism must be PLAIN, SCRAM-SHA-256 or SCRAM-SHA-512", where)
}

// checkIngestTopics refuses internal topics that are also source or
// destination topics: the audit stream must never mix with the OTLP
// topics.
func (c *Config) checkIngestTopics() error {
	in := c.Ingest
	if !in.Active() {
		return nil
	}
	var external []string
	if k := c.Receivers.Kafka; k != nil {
		external = append(external, k.Topics.list()...)
	}
	for _, d := range c.Destinations {
		if d.Kafka != nil {
			external = append(external, d.Kafka.Topics.list()...)
		}
	}
	for _, s := range model.AllSignals {
		internal := in.Topic(s)
		for _, t := range external {
			if t == internal || (strings.HasPrefix(t, "^") && matches(t, internal)) {
				return fmt.Errorf("ingest: the internal topic %q is also an OTLP Kafka topic; use another topic_prefix",
					internal)
			}
		}
	}
	return nil
}

func matches(pattern, s string) bool {
	re, err := regexp.Compile(pattern)
	return err == nil && re.MatchString(s)
}

// redacted hides the SASL password and the S3 secret keys.
func (in Ingest) redacted() Ingest {
	in.Kafka = in.Kafka.Redacted()
	in.Archive, in.PayloadStore = in.Archive.redacted(), in.PayloadStore.redacted()
	return in
}

func (a *IngestStore) redacted() *IngestStore {
	if a == nil || a.S3 == nil || a.S3.SecretKey == "" {
		return a
	}
	x, s3 := *a, *a.S3
	s3.SecretKey = redactedValue
	x.S3 = &s3
	return &x
}

// validateOutputs checks the destinations, then the ingest section and
// its internal topics, which must not be the topics of a destination.
func (c *Config) validateOutputs() error {
	if err := c.validateDestinations(); err != nil {
		return err
	}
	if err := c.Ingest.validate(c.Storage.DataDir); err != nil {
		return err
	}
	return c.checkIngestTopics()
}
