package config

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// Destination is one place received data is forwarded to.
type Destination struct {
	Name string `yaml:"name" json:"name"`
	// Type is empty for an OTLP backend, "blackhole" (send nothing and
	// always answer OK), "kafka" or "arrow" (OTel Arrow over gRPC).
	Type string `yaml:"type,omitempty" json:"type,omitempty"`
	// Disabled destinations get nothing; they can be switched on from the UI.
	Disabled bool   `yaml:"disabled" json:"disabled"`
	Endpoint string `yaml:"endpoint" json:"endpoint"`
	// LoadBalance spreads data over several backends instead of Endpoint.
	LoadBalance *LoadBalance      `yaml:"loadbalance,omitempty" json:"loadbalance,omitempty"`
	Protocol    string            `yaml:"protocol" json:"protocol"` // grpc | http/protobuf | http/json
	Signals     []model.Signal    `yaml:"signals" json:"signals"`
	Primary     bool              `yaml:"primary" json:"primary"`
	TLS         TLS               `yaml:"tls" json:"tls"`
	Headers     map[string]string `yaml:"headers" json:"headers"`
	// ForwardHeaders copies these inbound headers / metadata keys to the
	// destination (e.g. authorization).
	ForwardHeaders []string `yaml:"forward_headers" json:"forward_headers"`
	Compression    string   `yaml:"compression" json:"compression"` // none (default) | gzip | zstd | snappy
	Timeout        Duration `yaml:"timeout" json:"timeout"`
	Queue          Queue    `yaml:"queue" json:"queue"`
	Retry          Retry    `yaml:"retry" json:"retry"`
	// Batch groups requests into bigger ones before they are sent. Nil or
	// disabled: each request is sent as it came in.
	Batch *Batch `yaml:"batch,omitempty" json:"batch,omitempty"`
	// Faults injects latency, errors, timeouts or partial success, to test
	// how exporters handle them. Nil or disabled: no faults.
	Faults *Faults `yaml:"faults,omitempty" json:"faults,omitempty"`
	// Kafka is the producer config of a kafka destination.
	Kafka *Kafka `yaml:"kafka,omitempty" json:"kafka,omitempty"`
}

// FaultCodes are the errors Faults can inject, as gRPC code names; HTTP
// clients get the matching status (503, 429, 500, 400, 504, 401).
var FaultCodes = []string{
	"unavailable", "resource_exhausted", "internal", "invalid_argument", "deadline_exceeded", "unauthenticated",
}

// Faults are injected on every send to a destination, in this order:
// latency, then a timeout or an error (sent nowhere), else the real send,
// whose success can be turned into a partial success.
type Faults struct {
	Disabled bool `yaml:"disabled,omitempty" json:"disabled,omitempty"`
	// Latency is added before each send; Jitter adds up to that much more.
	Latency Duration `yaml:"latency,omitempty" json:"latency,omitempty"`
	Jitter  Duration `yaml:"jitter,omitempty" json:"jitter,omitempty"`
	// ErrorPercent of sends fail with ErrorCode (default unavailable).
	ErrorPercent float64 `yaml:"error_percent,omitempty" json:"error_percent,omitempty"`
	ErrorCode    string  `yaml:"error_code,omitempty" json:"error_code,omitempty"`
	// TimeoutPercent of sends hang until the destination's timeout.
	TimeoutPercent float64 `yaml:"timeout_percent,omitempty" json:"timeout_percent,omitempty"`
	// PartialPercent of successful sends answer partial success with
	// PartialRejected items rejected (default 1, at most the request's).
	PartialPercent  float64 `yaml:"partial_percent,omitempty" json:"partial_percent,omitempty"`
	PartialRejected int64   `yaml:"partial_rejected,omitempty" json:"partial_rejected,omitempty"`
}

// Active reports whether any fault is configured and on.
func (f *Faults) Active() bool {
	return f != nil && !f.Disabled &&
		(f.Latency > 0 || f.Jitter > 0 || f.ErrorPercent > 0 || f.TimeoutPercent > 0 || f.PartialPercent > 0)
}

func (f *Faults) validate(dest string) error {
	if f == nil {
		return nil
	}
	for _, p := range []float64{f.ErrorPercent, f.TimeoutPercent, f.PartialPercent} {
		if p < 0 || p > 100 {
			return fmt.Errorf("destination %q: fault percentages must be between 0 and 100", dest)
		}
	}
	if f.Latency < 0 || f.Jitter < 0 || f.PartialRejected < 0 {
		return fmt.Errorf("destination %q: fault latency, jitter and partial_rejected cannot be negative", dest)
	}
	if f.ErrorCode == "" {
		f.ErrorCode = FaultCodes[0]
	}
	if !slices.Contains(FaultCodes, f.ErrorCode) {
		return fmt.Errorf("destination %q: fault error_code must be one of %v", dest, FaultCodes)
	}
	if f.PartialRejected == 0 {
		f.PartialRejected = 1
	}
	return nil
}

// LoadBalance sends to one of several backends, like the Collector's
// loadbalancing exporter. Routing "trace_id" keeps all spans (and logs) of a
// trace on one backend, "service" keeps a service.name on one backend (the
// only keyed routing for metrics), "round_robin" spreads whole requests.
// Backends come from a static list or from a DNS name (e.g. a Kubernetes
// headless service) that is re-resolved every DNSInterval.
type LoadBalance struct {
	Endpoints   []string `yaml:"endpoints,omitempty" json:"endpoints,omitempty"`
	DNS         string   `yaml:"dns,omitempty" json:"dns,omitempty"` // host:port
	DNSInterval Duration `yaml:"dns_interval,omitempty" json:"dns_interval,omitempty"`
	Routing     string   `yaml:"routing,omitempty" json:"routing,omitempty"`
}

// TLS settings of a destination.
type TLS struct {
	Insecure           bool   `yaml:"insecure" json:"insecure"` // plaintext
	CAFile             string `yaml:"ca_file" json:"ca_file"`
	CertFile           string `yaml:"cert_file" json:"cert_file"`
	KeyFile            string `yaml:"key_file" json:"key_file"`
	InsecureSkipVerify bool   `yaml:"insecure_skip_verify" json:"insecure_skip_verify"`
}

// Queue settings of a destination.
type Queue struct {
	Size    int `yaml:"size" json:"size"`
	Workers int `yaml:"workers" json:"workers"`
}

// Retry settings of a destination.
type Retry struct {
	Enabled    *bool    `yaml:"enabled" json:"enabled"`
	Initial    Duration `yaml:"initial" json:"initial"`
	Max        Duration `yaml:"max" json:"max"`
	MaxElapsed Duration `yaml:"max_elapsed" json:"max_elapsed"`
}

// On reports whether the proxy retries failed sends. By default the
// primary destination is not retried (the client's exporter retries and
// gets the backend's answer passed straight back) and the other
// destinations are retried in the background.
func (r Retry) On(primary bool) bool {
	if r.Enabled == nil {
		return !primary
	}
	return *r.Enabled
}

// Normalize applies defaults to a destination and validates it.
func (d *Destination) Normalize() error {
	if d.Name == "" {
		return errors.New("destination name is required")
	}
	if err := d.normalizeType(); err != nil {
		return err
	}
	if len(d.Signals) == 0 {
		// A black hole takes everything; a backend gets no profiles unless
		// the list names them.
		d.Signals = model.StableSignals
		if d.Type == TypeBlackhole {
			d.Signals = model.AllSignals
		}
	}
	for _, s := range d.Signals {
		if _, err := model.ParseSignal(string(s)); err != nil {
			return fmt.Errorf("destination %q: %w", d.Name, err)
		}
	}
	return d.normalizeSending()
}

// normalizeType checks the fields of the destination's type.
func (d *Destination) normalizeType() error {
	switch d.Type {
	case "":
		if err := d.normalizeEndpoint(); err != nil {
			return err
		}
		if err := d.normalizeProtocol(); err != nil {
			return err
		}
	case TypeBlackhole:
		d.Protocol, d.Endpoint, d.LoadBalance = TypeBlackhole, "", nil
	case TypeArrow:
		return d.normalizeArrow()
	case TypeKafka:
		if err := d.Kafka.normalize("destination " + strconv.Quote(d.Name)); err != nil {
			return err
		}
		if d.Kafka.Topics.hasRegex() || d.Kafka.Topics.All != "" {
			return fmt.Errorf("destination %q: a Kafka destination topic cannot be a regex or all", d.Name)
		}
		d.Protocol, d.Endpoint, d.LoadBalance = TypeKafka, strings.Join(d.Kafka.Brokers, ","), nil
		if len(d.Signals) == 0 {
			d.Signals = d.Kafka.Topics.Signals()
		}
	default:
		return fmt.Errorf("destination %q: type must be empty, blackhole, kafka or arrow", d.Name)
	}
	return nil
}

// normalizeSending applies the defaults of the timeout, the queue, the
// retries and the batching, and validates the batching and the faults.
func (d *Destination) normalizeSending() error {
	orDefault(&d.Timeout, Duration(10*time.Second))
	orDefault(&d.Queue.Size, 1000)
	orDefault(&d.Queue.Workers, 4)
	orDefault(&d.Retry.Initial, Duration(500*time.Millisecond))
	orDefault(&d.Retry.Max, Duration(30*time.Second))
	orDefault(&d.Retry.MaxElapsed, Duration(2*time.Minute))
	if err := d.Batch.normalize(d.Name); err != nil {
		return err
	}
	return d.Faults.validate(d.Name)
}

// plainEndpoint checks that endpoint e has no credentials. The UI and the
// API show endpoints as they are: a password or an API key in the URL
// would be shown. Credentials go in headers.
func plainEndpoint(name, e string) error {
	if _, rest, ok := strings.Cut(e, "://"); ok && strings.Contains(strings.SplitN(rest, "/", 2)[0], "@") {
		return fmt.Errorf("destination %q: the endpoint must not contain a user name or password; use headers", name)
	}
	if strings.ContainsAny(e, "?#") {
		return fmt.Errorf("destination %q: the endpoint must not contain a query or fragment; use headers", name)
	}
	return nil
}

func (d *Destination) normalizeEndpoint() error {
	eps := []string{d.Endpoint}
	if d.LoadBalance != nil {
		eps = append(eps, d.LoadBalance.Endpoints...)
	}
	for _, e := range eps {
		if err := plainEndpoint(d.Name, e); err != nil {
			return err
		}
	}
	lb := d.LoadBalance
	if lb == nil {
		if d.Endpoint == "" {
			return fmt.Errorf("destination %q: endpoint is required", d.Name)
		}
		return nil
	}
	if len(lb.Endpoints) == 0 && lb.DNS == "" {
		return fmt.Errorf("destination %q: loadbalance needs endpoints or dns", d.Name)
	}
	switch lb.Routing {
	case "":
		lb.Routing = "trace_id"
	case "trace_id", "service", "round_robin":
	default:
		return fmt.Errorf("destination %q: loadbalance.routing must be trace_id, service or round_robin", d.Name)
	}
	orDefault(&lb.DNSInterval, Duration(30*time.Second))
	switch {
	case d.Endpoint != "":
	case lb.DNS != "":
		d.Endpoint = "dns:" + lb.DNS
	default:
		d.Endpoint = strings.Join(lb.Endpoints, ",")
	}
	return nil
}

func (d *Destination) normalizeProtocol() error {
	switch d.Protocol {
	case "":
		d.Protocol = ProtocolGRPC
	case ProtocolGRPC, "http/protobuf", "http/json":
	case "http":
		d.Protocol = "http/protobuf"
	default:
		return fmt.Errorf("destination %q: protocol must be grpc, http/protobuf or http/json", d.Name)
	}
	return d.normalizeCompression()
}

// normalizeArrow checks an OTel Arrow destination: one gRPC endpoint, no
// load balancing.
func (d *Destination) normalizeArrow() error {
	if d.LoadBalance != nil {
		return fmt.Errorf("destination %q: an arrow destination cannot load balance", d.Name)
	}
	if err := d.normalizeEndpoint(); err != nil {
		return err
	}
	d.Protocol = TypeArrow
	// OTel Arrow has no profiles: the default is the other three signals.
	if len(d.Signals) == 0 {
		d.Signals = []model.Signal{model.Traces, model.Metrics, model.Logs}
	}
	if slices.Contains(d.Signals, model.Profiles) {
		return fmt.Errorf("destination %q: an arrow destination cannot send profiles", d.Name)
	}
	return d.normalizeCompression()
}

func (d *Destination) normalizeCompression() error {
	switch d.Compression {
	case "", "none", "gzip", "zstd", "snappy":
	default:
		return fmt.Errorf("destination %q: compression must be none, gzip, zstd or snappy", d.Name)
	}
	return nil
}
