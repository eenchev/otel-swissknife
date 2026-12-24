// Package config loads the YAML configuration, expands environment
// variables and applies defaults.
package config

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/confval"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// Config is the whole configuration file.
type Config struct {
	// Role is the role of the process (docs/roles.md). Change it with a
	// restart only.
	Role string `yaml:"role,omitempty" json:"role"`
	// InstanceID identifies the process in the storage and in a cluster.
	// Empty: the id in <storage.data_dir>/instance-id, which the first
	// start makes, or a new id at each start without a data_dir.
	InstanceID string `yaml:"instance_id,omitempty" json:"instance_id,omitempty"`
	// SharedStorage is the storage of the distributed roles; the
	// standalone role does not use it.
	SharedStorage *SharedStorage `yaml:"shared_storage,omitempty" json:"shared_storage,omitempty"`
	// KafkaLog makes a Kafka topic the durable log between the ingestors and
	// the analyzers (docs/kafka-log.md). Without it, the shared storage is
	// the log.
	KafkaLog *KafkaLog `yaml:"kafka_log,omitempty" json:"kafka_log,omitempty"`
	// Cluster sets how the distributed roles work together
	// (docs/cluster.md).
	Cluster   Cluster   `yaml:"cluster,omitempty" json:"cluster"`
	Receivers Receivers `yaml:"receivers" json:"receivers"`
	UI        UI        `yaml:"ui" json:"ui"`
	// File is about the config file itself.
	File FileSettings `yaml:"config_file" json:"config_file"`
	// ResponseMode decides what inbound clients get back:
	//   primary - (default) wait for the destination marked primary: true
	//             (the first one if none is marked) and return its answer:
	//             errors, partial success, back-pressure.
	//   async   - OK as soon as the request is queued for every destination.
	ResponseMode string `yaml:"response_mode" json:"response_mode"`
	// ServiceAttributes are the resource attributes that name the service
	// of an item, in order, for apps that do not set service.name. The
	// first one that a resource has wins; service.name is always the last
	// fallback. Empty: service.name only.
	ServiceAttributes []string      `yaml:"service_attributes,omitempty" json:"service_attributes,omitempty"`
	Destinations      []Destination `yaml:"destinations" json:"destinations"`
	// Processors is the ordered chain of OTTL transforms and filters that
	// every forwarded request goes through.
	Processors []Processor `yaml:"processors,omitempty" json:"processors"`
	// Buffers are the sizes of the buffers in memory.
	Buffers   Buffers              `yaml:"buffers" json:"buffers"`
	Storage   StorageSettings      `yaml:"storage" json:"storage"`
	Captures  []capture.Definition `yaml:"captures" json:"captures"`
	Telemetry Telemetry            `yaml:"telemetry" json:"telemetry"`
	// Limits are the backend limits that the checks look for.
	Limits Limits `yaml:"limits,omitempty" json:"limits"`
	// Sampling is the opt-in head and tail sampling of forwarded traces.
	Sampling Sampling `yaml:"sampling,omitempty" json:"sampling"`
	// ClockSkew sets the thresholds of the clock-skew detector.
	ClockSkew ClockSkew `yaml:"clock_skew,omitempty" json:"clock_skew"`
	// Duplicates sets the window of the duplicate detector.
	Duplicates Duplicates `yaml:"duplicates,omitempty" json:"duplicates"`
	// OpAMP is the opt-in OpAMP server for Collectors and SDKs, and the
	// opt-in OpAMP client.
	OpAMP OpAMP `yaml:"opamp,omitempty" json:"opamp"`
	// Contracts are the settings of the contract checks.
	Contracts Contracts `yaml:"contracts,omitempty" json:"contracts"`
	// Ingest sets how an ingestor writes to the shared storage
	// (docs/ingest.md).
	Ingest Ingest `yaml:"ingest,omitempty" json:"ingest"`
	// Analyzer sets how an analyzer processes the shared archive
	// (docs/analyzer.md). Only the analyzer role uses it.
	Analyzer Analyzer `yaml:"analyzer,omitempty" json:"analyzer"`
}

// Contracts are the settings of the contract checks of the API and UI.
type Contracts struct {
	// Registries lists the OpenTelemetry Weaver registry directories (or
	// files) that registry rules without a path use.
	Registries []string `yaml:"registries,omitempty" json:"registries,omitempty"`
}

// Telemetry configures the troubleshooter's own logs and metrics.
type Telemetry struct {
	Logs    LogsTelemetry    `yaml:"logs" json:"logs"`
	Metrics MetricsTelemetry `yaml:"metrics" json:"metrics"`
}

// LogsTelemetry configures the tool's own logs: they always go to the console (stderr); OTLP is optional.
type LogsTelemetry struct {
	Level  string `yaml:"level" json:"level"`   // debug, info, warn, error
	Format string `yaml:"format" json:"format"` // text or json
	// OTLP is the target of the OTLP export. The UI can switch it on and
	// off (enabled).
	OTLP *Destination `yaml:"otlp,omitempty" json:"otlp,omitempty"`
}

// MetricsTelemetry configures the tool's own metrics: a Prometheus endpoint on the UI port, and optional
// OTLP push.
type MetricsTelemetry struct {
	// SelfMetrics switches the groups of the metrics on and off.
	SelfMetrics `yaml:",inline"`
	Prometheus  Prometheus `yaml:"prometheus" json:"prometheus"`
	// OTLP is the target of the OTLP push. The UI can switch it on and off
	// (enabled).
	OTLP     *Destination `yaml:"otlp,omitempty" json:"otlp,omitempty"`
	Interval Duration     `yaml:"interval" json:"interval"`
}

// exportOn tells if the export to a target is on; it is also on without a
// target.
func exportOn(target *Destination) bool { return target == nil || !bool(target.Disabled) }

// setExport switches the export to a target. It copies the target: other
// configs can share it.
func setExport(target **Destination, on bool) {
	if exportOn(*target) != on && *target != nil {
		d := **target
		d.Disabled = Disabled(!on)
		*target = &d
	}
}

// LogsExport tells if the OTLP export of the logs is on.
func (t *Telemetry) LogsExport() bool { return exportOn(t.Logs.OTLP) }

// MetricsExport tells if the OTLP push of the metrics is on.
func (t *Telemetry) MetricsExport() bool { return exportOn(t.Metrics.OTLP) }

// SetExports switches the OTLP exports of the logs and the metrics.
func (t *Telemetry) SetExports(logs, metrics bool) {
	setExport(&t.Logs.OTLP, logs)
	setExport(&t.Metrics.OTLP, metrics)
}

// Prometheus configures the /metrics endpoint.
type Prometheus struct {
	Disabled Disabled `yaml:"enabled" json:"enabled"`
	Path     string   `yaml:"path" json:"path"`
	// Listen is a separate listener for the metrics, /livez and /readyz;
	// the metrics are then not on the UI port. The ingestor and analyzer
	// roles have no UI port: they have only this listener.
	Listen string `yaml:"listen,omitempty" json:"listen,omitempty"`
	// Auth protects the metrics path, on this listener and on the UI
	// port; off when nil.
	Auth *MetricsAuth `yaml:"auth,omitempty" json:"auth,omitempty"`
	// TLS serves the separate listener over HTTPS, with optional mTLS.
	TLS *ServerTLS `yaml:"tls,omitempty" json:"tls,omitempty"`
}

// checkPath checks the path of an endpoint beside the UI: it must not be the
// path of the UI, the API or a health check.
func checkPath(where, p string) error {
	switch {
	case !strings.HasPrefix(p, "/") || p == "/" || p == "/api" || strings.HasPrefix(p, "/api/"):
		return fmt.Errorf("%s must start with / and not be / or under /api/, got %q", where, p)
	case strings.ContainsAny(p, " {}"):
		return fmt.Errorf("%s must not have spaces or braces, got %q", where, p)
	case p == "/livez" || p == "/readyz" || p == "/leaderz":
		return fmt.Errorf("%s: %s is a health check", where, p)
	}
	return nil
}

func (p *Prometheus) validate() error {
	const where = "telemetry.metrics.prometheus"
	if p.Path == "" {
		p.Path = "/metrics"
	}
	if err := checkPath(where+".path", p.Path); err != nil {
		return err
	}
	if err := checkListen(where+".listen", p.Listen); err != nil {
		return err
	}
	if p.TLS != nil && p.Listen == "" {
		return errors.New(where + ".tls needs listen: without it, the metrics are on the UI port (ui.tls)")
	}
	if err := p.TLS.Validate(where); err != nil {
		return err
	}
	return p.Auth.validate(where + ".auth")
}

// Receivers configures the OTLP listeners.
type Receivers struct {
	GRPC Listener `yaml:"grpc" json:"grpc"`
	HTTP Listener `yaml:"http" json:"http"`
	// JaegerCompact and JaegerBinary are the Jaeger agent's UDP ports
	// (usually :6831 and :6832); off unless a listen address is set.
	JaegerCompact Listener `yaml:"jaeger_compact,omitempty" json:"jaeger_compact"`
	JaegerBinary  Listener `yaml:"jaeger_binary,omitempty" json:"jaeger_binary"`
	// Arrow is the OTel Arrow gRPC receiver (it also serves plain
	// OTLP/gRPC); off unless a listen address is set (usually :4319).
	Arrow Listener `yaml:"arrow,omitempty" json:"arrow"`
	// Kafka consumes OTLP from Kafka topics; off when nil.
	Kafka *KafkaReceiver `yaml:"kafka,omitempty" json:"kafka,omitempty"`
}

// Listeners maps receiver kinds to their config.
func (r *Receivers) Listeners() map[string]*Listener {
	return map[string]*Listener{
		"grpc": &r.GRPC, kindHTTP: &r.HTTP, "jaeger_compact": &r.JaegerCompact, "jaeger_binary": &r.JaegerBinary,
		"arrow": &r.Arrow,
	}
}

// Listener is one OTLP listener. An empty Listen disables it.
type Listener struct {
	Disabled Disabled `yaml:"enabled" json:"enabled"`
	Listen   string   `yaml:"listen" json:"listen"`
	// MaxRequestSize is the largest request, also after decompression
	// (default 16MiB).
	MaxRequestSize ByteSize `yaml:"max_request_size" json:"max_request_size"`
	// MaxStreams limits the open streams of the Arrow receiver (only
	// there); -1 is no limit.
	MaxStreams int `yaml:"max_streams,omitempty" json:"max_streams,omitempty"`
	// TLS serves the receiver over TLS, with optional mTLS (gRPC, OTLP/HTTP
	// and Arrow). It comes from the config file only.
	TLS *ServerTLS `yaml:"tls,omitempty" json:"tls,omitempty"`
	// Tokens, when set, are the bearer tokens that the senders must send
	// (Authorization: Bearer <token>). They come from the config file only.
	Tokens []string `yaml:"tokens,omitempty" json:"-"`
	// CORS lets browser apps send to the OTLP/HTTP receiver (only there).
	CORS *CORS `yaml:"cors,omitempty" json:"cors,omitempty"`
}

// FileSettings is about the config file itself.
type FileSettings struct {
	// Autosave writes UI changes to receivers, the response mode and
	// destinations back to the file right away, instead of on Save.
	Autosave bool `yaml:"autosave" json:"autosave"`
	// Reload is an HTTP endpoint on the UI port that reloads the config
	// file; off when nil. SIGHUP always reloads the file.
	Reload *ReloadEndpoint `yaml:"reload,omitempty" json:"reload,omitempty"`
}

// ReloadEndpoint configures the HTTP reload endpoint.
type ReloadEndpoint struct {
	// Path is the URL path (default /-/reload); it must not be under /api/.
	Path string `yaml:"path,omitempty" json:"path,omitempty"`
	// Method is the HTTP method (default POST).
	Method string `yaml:"method,omitempty" json:"method,omitempty"`
	// NoAuth makes the endpoint open when ui.auth is set; by default it
	// needs the same sign-in as the UI.
	NoAuth bool `yaml:"no_auth,omitempty" json:"no_auth,omitempty"`
}

var methodRe = regexp.MustCompile(`^[A-Z]+$`)

func (r *ReloadEndpoint) validate() error {
	if r == nil {
		return nil
	}
	if r.Path == "" {
		r.Path = "/-/reload"
	}
	if r.Method == "" {
		r.Method = http.MethodPost
	}
	r.Method = strings.ToUpper(r.Method)
	if !methodRe.MatchString(r.Method) {
		return fmt.Errorf("config_file.reload.method must be an HTTP method, got %q", r.Method)
	}
	return checkPath("config_file.reload.path", r.Path)
}

// Buffers are the sizes of the buffers in memory. Each capture has its own
// limits.
type Buffers struct {
	// TailItems is how many items the live tail of each signal keeps.
	TailItems int `yaml:"tail_items" json:"tail_items"`
	// Requests is how many requests the request log keeps.
	Requests int `yaml:"requests" json:"requests"`
}

// Default returns the configuration used without a file.
func Default() *Config {
	return &Config{
		Receivers: Receivers{
			GRPC: Listener{Listen: "0.0.0.0:4317"},
			HTTP: Listener{Listen: "0.0.0.0:4318"},
		},
		// Localhost by default: captured data can contain secrets.
		UI:           UI{Listen: "127.0.0.1:8080", ListRateLimit: DefaultListRateLimit},
		ResponseMode: ModePrimary,
	}
}

// Load reads a config file on top of the defaults.
func Load(path string) (*Config, error) { return LoadWith(path, Flags{}) }

// Flags are the command-line flags, which are stronger than the file. A
// reload of the file applies them again.
type Flags struct {
	// Role is used in place of role of the file; empty keeps it.
	Role string
	// Apply changes the config of the file before its validation (nil: no
	// change).
	Apply func(*Config) error
}

// LoadWith reads a config file on top of the defaults of its role, and
// applies the flags.
func LoadWith(path string, f Flags) (*Config, error) {
	var raw []byte
	if path != "" {
		var err error
		if raw, err = os.ReadFile(path); err != nil {
			return nil, err
		}
	}
	cfg, err := f.parse(raw)
	if path == "" {
		return cfg, err
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// parse decodes a config file's content on top of the defaults.
func parse(raw []byte) (*Config, error) { return Flags{}.parse(raw) }

// parse is parse with the flags.
func (f Flags) parse(raw []byte) (*Config, error) {
	expanded, err := confval.ExpandYAML(raw)
	if err != nil {
		return nil, err
	}
	role := cmp.Or(f.Role, peekRole(expanded))
	cfg := DefaultFor(role)
	if err := decodeStrict(expanded, cfg); err != nil {
		// The expanded text has other line numbers: give the error of the
		// file's own text when it has the same problem.
		if orig := decodeStrict(raw, DefaultFor(role)); orig != nil {
			return nil, orig
		}
		return nil, err
	}
	cfg.Role = role
	if f.Apply != nil {
		if err := f.Apply(cfg); err != nil {
			return nil, err
		}
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// decodeStrict decodes YAML into cfg and refuses unknown fields.
func decodeStrict(raw []byte, cfg *Config) error {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(cfg); err != nil && !errors.Is(err, io.EOF) {
		return plainError(err)
	}
	return nil
}

// notFound is the text of the YAML package for an unknown key.
var notFound = regexp.MustCompile(`field (\S+) not found in type \S+`)

// plainError names an unknown key without the Go type.
func plainError(err error) error {
	var t *yaml.TypeError
	if !errors.As(err, &t) {
		return err
	}
	lines := make([]string, len(t.Errors))
	for i, l := range t.Errors {
		lines[i] = notFound.ReplaceAllString(l, `unknown key "$1"`)
	}
	return errors.New(strings.Join(lines, "; "))
}

// AddForwards adds a destination for each URL, such as grpc://host:4317,
// grpcs://host:4317, http://host:4318, https://host/otlp or blackhole. A
// save writes these destinations to the file too: a destination that the
// file already has from an earlier save is not added again.
func (c *Config) AddForwards(urls []string) error {
	saved := slices.Clone(c.Destinations)
	for _, u := range urls {
		d, err := forwardOf(u)
		if err != nil {
			return err
		}
		if i := slices.IndexFunc(saved, d.savedAs); i >= 0 {
			saved = slices.Delete(saved, i, i+1) // one flag for each
			continue
		}
		for n := len(c.Destinations) + 1; ; n++ {
			d.Name = forwardPrefix + strconv.Itoa(n)
			if !slices.ContainsFunc(c.Destinations, func(o Destination) bool { return o.Name == d.Name }) {
				break
			}
		}
		c.Destinations = append(c.Destinations, d)
	}
	return nil
}

// forwardPrefix starts the names of the destinations of --forward.
const forwardPrefix = "forward-"

// savedAs reports whether o is d, a destination of --forward, in the file.
func (d Destination) savedAs(o Destination) bool {
	d.Name = o.Name
	return strings.HasPrefix(o.Name, forwardPrefix) && o.Type == d.Type && o.LoadBalance == nil &&
		d.Normalize() == nil && o.Normalize() == nil && o.Endpoint == d.Endpoint && o.Protocol == d.Protocol
}

func forwardOf(raw string) (Destination, error) {
	if raw == TypeBlackhole || raw == TypeBlackhole+"://" {
		return Destination{Type: TypeBlackhole}, nil
	}
	var d Destination
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return d, fmt.Errorf(
			"--forward %q: want grpc://host:port, grpcs://, http://, https://host[/path] or blackhole", raw,
		)
	}
	switch u.Scheme {
	case ProtocolGRPC:
		d.Protocol, d.Endpoint, d.TLS.Insecure = ProtocolGRPC, u.Host, true
	case "grpcs":
		d.Protocol, d.Endpoint = ProtocolGRPC, u.Host
	case "http", "https":
		d.Protocol, d.Endpoint = "http/protobuf", raw
	default:
		return d, fmt.Errorf("--forward %q: unknown scheme %q", raw, u.Scheme)
	}
	return d, nil
}

// DefaultMaxRequest is the default of Listener.MaxRequestSize.
const DefaultMaxRequest = ByteSize(16 << 20)

// defaults sets the request size limits and the Arrow stream limit.
func (r *Receivers) defaults() {
	for _, l := range []*Listener{&r.GRPC, &r.HTTP, &r.Arrow} {
		orDefault(&l.MaxRequestSize, DefaultMaxRequest)
	}
	if r.Arrow.MaxStreams == 0 {
		r.Arrow.MaxStreams = 32 // arrow.DefaultMaxStreams; -1 is no limit
	}
}

// validateStorage checks the storage section. The distributed roles keep
// their captures in the shared storage (checkCaptureStore).
func (c *Config) validateStorage() error {
	c.Storage.InstanceID = c.InstanceID
	if !c.Distributed() {
		return c.Storage.validate()
	}
	if err := c.checkCaptureStore(); err != nil {
		return err
	}
	if err := c.Storage.validate(); err != nil {
		return err
	}
	c.Storage.Type = "" // the shared storage: a later check sees the same config
	return nil
}

// Validate applies defaults and validates.
func (c *Config) Validate() error {
	switch c.ResponseMode {
	case "":
		c.ResponseMode = ModePrimary
	case ModeAsync, ModePrimary:
	default:
		return fmt.Errorf("response_mode must be async or primary, got %q", c.ResponseMode)
	}
	c.ServiceAttributes = model.CleanServiceAttributes(c.ServiceAttributes)
	if len(c.ServiceAttributes) == 0 {
		c.ServiceAttributes = nil
	}
	c.Receivers.defaults()
	orDefault(&c.Buffers.TailItems, 1000)
	orDefault(&c.Buffers.Requests, 500)
	if err := c.validateStorage(); err != nil {
		return err
	}
	if err := c.validateRole(); err != nil {
		return err
	}
	if err := errors.Join(c.File.Reload.validate(), c.validateUI()); err != nil {
		return err
	}
	if k := c.Receivers.Kafka; k != nil {
		if err := k.normalize(); err != nil {
			return err
		}
	}
	if err := errors.Join(c.Receivers.validate(), c.Limits.Validate(), c.Sampling.Validate(), c.ClockSkew.Validate(),
		c.Duplicates.Validate(), c.OpAMP.Validate()); err != nil {
		return err
	}
	if err := c.Telemetry.validate(); err != nil {
		return err
	}
	if err := c.validateDestinations(); err != nil {
		return err
	}
	for i := range c.Captures {
		if c.Captures[i].ID == "" {
			c.Captures[i].ID = fmt.Sprintf("config-%d", i+1)
		}
	}
	return nil
}

// orDefault sets *p to def when it is zero or negative.
func orDefault[T int | Duration | ByteSize](p *T, def T) {
	if *p <= 0 {
		*p = def
	}
}

func (t *Telemetry) validate() error {
	if t.Logs.Level == "" {
		t.Logs.Level = "info"
	}
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(t.Logs.Level)); err != nil {
		return fmt.Errorf("telemetry.logs.level must be debug, info, warn or error, got %q", t.Logs.Level)
	}
	if t.Logs.Format == "" {
		t.Logs.Format = "text"
	}
	if t.Logs.Format != "text" && t.Logs.Format != "json" {
		return errors.New("telemetry.logs.format must be text or json")
	}
	if err := errors.Join(t.Metrics.Validate(), t.Metrics.Prometheus.validate()); err != nil {
		return err
	}
	orDefault(&t.Metrics.Interval, Duration(30*time.Second))
	if iv := t.Metrics.Interval.D(); iv < time.Second || iv > time.Hour {
		return errors.New("telemetry.metrics.interval must be from 1s to 1h")
	}
	for _, d := range []*Destination{t.Logs.OTLP, t.Metrics.OTLP} {
		if d == nil {
			continue
		}
		d.Name = "self-telemetry"
		if err := d.Normalize(); err != nil {
			return fmt.Errorf("telemetry otlp: %w", err)
		}
	}
	return nil
}

func (c *Config) validateDestinations() error {
	names := map[string]bool{}
	primaries := 0
	for i := range c.Destinations {
		d := &c.Destinations[i]
		if d.Name == "" {
			d.Name = fmt.Sprintf("destination-%d", i+1)
		}
		if names[d.Name] {
			return fmt.Errorf("duplicate destination name %q", d.Name)
		}
		names[d.Name] = true
		if err := d.Normalize(); err != nil {
			return err
		}
		if d.Primary {
			primaries++
		}
	}
	if primaries > 1 {
		return errors.New("at most one destination can be primary")
	}
	if c.ResponseMode == ModePrimary && primaries == 0 && len(c.Destinations) > 0 {
		// Default the first destination to primary.
		c.Destinations[0].Primary = true
	}
	return nil
}

const redactedValue = "<redacted>"

// redactedEncryption hides the keys.
func redactedEncryption(e storage.Encryption) storage.Encryption {
	if e.Key != "" {
		e.Key = redactedValue
	}
	if n := len(e.PreviousKeys); n > 0 {
		e.PreviousKeys = slices.Repeat([]string{redactedValue}, n)
	}
	return e
}

// Redacted returns a copy safe to show in the UI.
func (c *Config) Redacted() *Config {
	cp := *c
	cp.Destinations = make([]Destination, len(c.Destinations))
	for i, d := range c.Destinations {
		h := map[string]string{}
		for k := range d.Headers {
			h[k] = redactedValue
		}
		d.Headers = h
		d.Kafka = d.Kafka.Redacted()
		cp.Destinations[i] = d
	}
	redact := func(d *Destination) *Destination {
		if d == nil {
			return nil
		}
		x := *d
		h := map[string]string{}
		for k := range d.Headers {
			h[k] = redactedValue
		}
		x.Headers = h
		return &x
	}
	cp.Telemetry.Logs.OTLP = redact(c.Telemetry.Logs.OTLP)
	cp.Telemetry.Metrics.OTLP = redact(c.Telemetry.Metrics.OTLP)
	cp.Telemetry.Metrics.Prometheus.Auth = c.Telemetry.Metrics.Prometheus.Auth.redacted()
	cp.UI.Auth = c.UI.Auth.redacted()
	cp.OpAMP = c.OpAMP.redacted()
	if s3 := c.Storage.S3; s3 != nil && s3.SecretKey != "" {
		x := *s3
		x.SecretKey = redactedValue
		cp.Storage.S3 = &x
	}
	cp.SharedStorage = c.SharedStorage.redacted()
	cp.KafkaLog = c.KafkaLog.redacted()
	cp.Storage.Encryption = redactedEncryption(c.Storage.Encryption)
	for _, l := range cp.Receivers.Listeners() {
		if n := len(l.Tokens); n > 0 {
			l.Tokens = slices.Repeat([]string{redactedValue}, n)
		}
	}
	if k := c.Receivers.Kafka; k != nil {
		x := *k
		x.Kafka = *k.Redacted()
		cp.Receivers.Kafka = &x
	}
	return &cp
}

// Response modes and the gRPC protocol name.
const (
	ModePrimary  = "primary"
	ModeAsync    = "async"
	ProtocolGRPC = "grpc"
	// TypeBlackhole is a destination that sends nothing and answers OK.
	TypeBlackhole = "blackhole"
	// TypeKafka is a destination that produces to Kafka topics.
	TypeKafka = "kafka"
	// TypeArrow is a destination that sends over OTel Arrow streams.
	TypeArrow = "arrow"
)

// Processor is one step of the transform and filter chain. It uses the
// OpenTelemetry Transformation Language (OTTL), as the Collector's
// transform and filter processors do.
type Processor struct {
	Name string `yaml:"name" json:"name"`
	// Type is transform (run Statements) or filter (drop the items for
	// which any of Conditions is true).
	Type   string `yaml:"type" json:"type"`
	Signal string `yaml:"signal" json:"signal"` // traces, metrics or logs
	// Context is the OTTL context the step runs on: resource, scope, span,
	// spanevent (traces), metric, datapoint (metrics) or log (logs). The
	// default is span, datapoint or log.
	Context    string   `yaml:"context,omitempty" json:"context,omitempty"`
	Statements []string `yaml:"statements,omitempty" json:"statements,omitempty"`
	Conditions []string `yaml:"conditions,omitempty" json:"conditions,omitempty"`
	Disabled   Disabled `yaml:"enabled,omitempty" json:"enabled"`
}
