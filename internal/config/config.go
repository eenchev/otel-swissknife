// Package config loads the YAML configuration, expands environment
// variables and applies defaults.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// Config is the whole configuration file.
type Config struct {
	Receivers Receivers `yaml:"receivers" json:"receivers"`
	UI        UI        `yaml:"ui" json:"ui"`
	// File is about the config file itself.
	File FileSettings `yaml:"config" json:"config"`
	// ResponseMode decides what inbound clients get back:
	//   primary - (default) wait for the destination marked primary: true
	//             (the first one if none is marked) and return its answer:
	//             errors, partial success, back-pressure.
	//   async   - OK as soon as the request is queued for every destination.
	ResponseMode string        `yaml:"response_mode" json:"response_mode"`
	Destinations []Destination `yaml:"destinations" json:"destinations"`
	// Processors is the ordered chain of OTTL transforms and filters that
	// every forwarded request goes through.
	Processors []Processor     `yaml:"processors,omitempty" json:"processors"`
	Capture    CaptureSettings `yaml:"capture" json:"capture"`
	Captures   []capture.Spec  `yaml:"captures" json:"captures"`
	Telemetry  Telemetry       `yaml:"telemetry" json:"telemetry"`
	// DestinationStats turns on the per-destination histograms.
	DestinationStats DestinationStats `yaml:"destination_stats,omitempty" json:"destination_stats"`
	// Limits are the backend limits that the checks look for.
	Limits Limits `yaml:"limits,omitempty" json:"limits"`
	// Sampling is the opt-in head and tail sampling of forwarded traces.
	Sampling Sampling `yaml:"sampling,omitempty" json:"sampling"`
	// ClockSkew sets the thresholds of the clock-skew detector.
	ClockSkew ClockSkew `yaml:"clock_skew,omitempty" json:"clock_skew"`
	// Duplicates sets the window of the duplicate detector.
	Duplicates Duplicates `yaml:"duplicates,omitempty" json:"duplicates"`
}

// DestinationStats are opt-in histograms of each destination's send
// latency, payload size and batch size (items per request), with p50, p95
// and p99.
type DestinationStats struct {
	Histograms bool `yaml:"histograms,omitempty" json:"histograms,omitempty"`
	// Export also puts them in the self-metrics (/metrics and OTLP).
	Export bool `yaml:"export,omitempty" json:"export,omitempty"`
}

// Telemetry configures the troubleshooter's own logs and metrics.
type Telemetry struct {
	Logs    LogsTelemetry    `yaml:"logs" json:"logs"`
	Metrics MetricsTelemetry `yaml:"metrics" json:"metrics"`
}

// LogsTelemetry configures the tool's own logs: they always go to the console (stderr); OTLP is optional.
type LogsTelemetry struct {
	Level  string       `yaml:"level" json:"level"`   // debug, info, warn, error
	Format string       `yaml:"format" json:"format"` // text or json
	OTLP   *Destination `yaml:"otlp,omitempty" json:"otlp,omitempty"`
}

// MetricsTelemetry configures the tool's own metrics: a Prometheus endpoint on the UI port, and optional
// OTLP push.
type MetricsTelemetry struct {
	Prometheus Prometheus   `yaml:"prometheus" json:"prometheus"`
	OTLP       *Destination `yaml:"otlp,omitempty" json:"otlp,omitempty"`
	Interval   Duration     `yaml:"interval" json:"interval"`
}

// Prometheus configures the /metrics endpoint.
type Prometheus struct {
	Disabled bool   `yaml:"disabled" json:"disabled"`
	Path     string `yaml:"path" json:"path"`
}

// Receivers configures the OTLP listeners.
type Receivers struct {
	GRPC Listener `yaml:"grpc" json:"grpc"`
	HTTP Listener `yaml:"http" json:"http"`
	// JaegerCompact and JaegerBinary are the Jaeger agent's UDP ports
	// (usually :6831 and :6832); off unless a listen address is set.
	JaegerCompact Listener `yaml:"jaeger_compact,omitempty" json:"jaeger_compact"`
	JaegerBinary  Listener `yaml:"jaeger_binary,omitempty" json:"jaeger_binary"`
	// Kafka consumes OTLP from Kafka topics; off when nil.
	Kafka *KafkaReceiver `yaml:"kafka,omitempty" json:"kafka,omitempty"`
}

// Listeners maps receiver kinds to their config.
func (r *Receivers) Listeners() map[string]*Listener {
	return map[string]*Listener{
		"grpc": &r.GRPC, "http": &r.HTTP, "jaeger_compact": &r.JaegerCompact, "jaeger_binary": &r.JaegerBinary,
	}
}

// Listener is one OTLP listener. An empty Listen disables it.
type Listener struct {
	Disabled      bool   `yaml:"disabled" json:"disabled"`
	Listen        string `yaml:"listen" json:"listen"`
	MaxRequestMiB int    `yaml:"max_request_mib" json:"max_request_mib"`
}

// UI configures the web UI / API listener.
type UI struct {
	Listen string `yaml:"listen" json:"listen"`
	// Auth protects the UI and the API; off when nil.
	Auth *UIAuth `yaml:"auth,omitempty" json:"auth,omitempty"`
	// TLS serves the UI and the API over HTTPS, with optional mTLS.
	TLS *ServerTLS `yaml:"tls,omitempty" json:"tls,omitempty"`
}

// UIAuth configures sign-in to the UI and the API: HTTP basic auth,
// OpenID Connect, or both (browsers then use OIDC, scripts basic auth).
// The health endpoints and /metrics stay open.
type UIAuth struct {
	Basic *BasicAuth `yaml:"basic,omitempty" json:"basic,omitempty"`
	OIDC  *OIDCAuth  `yaml:"oidc,omitempty" json:"oidc,omitempty"`
	// SessionTTL is how long an OIDC sign-in lasts (default 12h).
	SessionTTL Duration `yaml:"session_ttl,omitempty" json:"session_ttl,omitempty"`
	// SessionSecret signs session cookies; set it (32+ characters) so
	// sessions survive restarts and work across replicas. Random if empty.
	SessionSecret string `yaml:"session_secret,omitempty" json:"-"`
}

// BasicAuth lists the users for HTTP basic auth.
type BasicAuth struct {
	Users []BasicUser `yaml:"users" json:"users"`
}

// BasicUser has a plain password (use ${ENV}) or a bcrypt hash.
type BasicUser struct {
	Username     string `yaml:"username" json:"username"`
	Password     string `yaml:"password,omitempty" json:"-"`
	PasswordHash string `yaml:"password_hash,omitempty" json:"-"`
}

// OIDCAuth signs users in with an OpenID Connect provider (authorization
// code flow with PKCE). Only the listed emails or email domains get in.
type OIDCAuth struct {
	Issuer       string   `yaml:"issuer" json:"issuer"`
	ClientID     string   `yaml:"client_id" json:"client_id"`
	ClientSecret string   `yaml:"client_secret,omitempty" json:"-"`
	RedirectURL  string   `yaml:"redirect_url" json:"redirect_url"` // https://<host>/auth/callback
	Scopes       []string `yaml:"scopes,omitempty" json:"scopes,omitempty"`
	// AllowedEmails and AllowedDomains: a user gets in when the verified
	// email is listed or its domain is. One of them is required.
	AllowedEmails  []string `yaml:"allowed_emails,omitempty" json:"allowed_emails,omitempty"`
	AllowedDomains []string `yaml:"allowed_domains,omitempty" json:"allowed_domains,omitempty"`
}

func (a *UIAuth) validate() error {
	if a == nil {
		return nil
	}
	if a.Basic == nil && a.OIDC == nil {
		return errors.New("ui.auth needs basic or oidc")
	}
	orDefault(&a.SessionTTL, Duration(12*time.Hour))
	if a.SessionSecret != "" && len(a.SessionSecret) < 32 {
		return errors.New("ui.auth.session_secret must have at least 32 characters")
	}
	if err := a.Basic.validate(); err != nil {
		return err
	}
	return a.OIDC.validate()
}

func (b *BasicAuth) validate() error {
	if b == nil {
		return nil
	}
	if len(b.Users) == 0 {
		return errors.New("ui.auth.basic needs users")
	}
	for _, u := range b.Users {
		if u.Username == "" || (u.Password == "") == (u.PasswordHash == "") {
			return fmt.Errorf("ui.auth.basic user %q needs a username and one of password or password_hash", u.Username)
		}
	}
	return nil
}

func (o *OIDCAuth) validate() error {
	switch {
	case o == nil:
		return nil
	case o.Issuer == "" || o.ClientID == "" || o.RedirectURL == "":
		return errors.New("ui.auth.oidc needs issuer, client_id and redirect_url")
	case len(o.AllowedEmails) == 0 && len(o.AllowedDomains) == 0:
		return errors.New("ui.auth.oidc needs allowed_emails or allowed_domains")
	}
	return nil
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
	switch {
	case !strings.HasPrefix(r.Path, "/") || strings.HasPrefix(r.Path, "/api/") || strings.ContainsAny(r.Path, " {}"):
		return fmt.Errorf("config.reload.path must start with / and not be under /api/, got %q", r.Path)
	case !methodRe.MatchString(r.Method):
		return fmt.Errorf("config.reload.method must be an HTTP method, got %q", r.Method)
	}
	return nil
}

// CaptureSettings configures buffers and persistence.
type CaptureSettings struct {
	TailSize       int `yaml:"tail_size" json:"tail_size"`
	RequestLogSize int `yaml:"request_log_size" json:"request_log_size"`
	// DataDir enables on-disk persistence of captures with persist: true.
	DataDir      string   `yaml:"data_dir" json:"data_dir"`
	SaveInterval Duration `yaml:"save_interval" json:"save_interval"`
	// Retention caps the stored items, by age and by size.
	Retention Retention `yaml:"retention" json:"retention"`
	// Storage is where captures with persist: true are kept.
	Storage storage.Config `yaml:"storage,omitempty" json:"storage,omitempty"`
}

// Retention caps the stored capture items. The oldest items go first.
type Retention struct {
	MaxAge  Duration `yaml:"max_age" json:"max_age"`
	MaxSize ByteSize `yaml:"max_size" json:"max_size"`
}

// Destination is one place received data is forwarded to.
type Destination struct {
	Name string `yaml:"name" json:"name"`
	// Type is empty for an OTLP backend, or "blackhole": send nothing and
	// always answer OK.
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
	Compression    string   `yaml:"compression" json:"compression"` // gzip | none
	Timeout        Duration `yaml:"timeout" json:"timeout"`
	Queue          Queue    `yaml:"queue" json:"queue"`
	Retry          Retry    `yaml:"retry" json:"retry"`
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

// Default returns the configuration used without a file.
func Default() *Config {
	return &Config{
		Receivers: Receivers{
			GRPC: Listener{Listen: "0.0.0.0:4317"},
			HTTP: Listener{Listen: "0.0.0.0:4318"},
		},
		// Localhost by default: captured data can contain secrets.
		UI:           UI{Listen: "127.0.0.1:8080"},
		ResponseMode: ModePrimary,
	}
}

// Load reads a config file on top of the defaults.
func Load(path string) (*Config, error) {
	if path == "" {
		return parse(nil)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg, err := parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// parse decodes a config file's content on top of the defaults.
func parse(raw []byte) (*Config, error) {
	cfg := Default()
	expanded, err := expandDoc(raw)
	if err != nil {
		return nil, err
	}
	if err := decodeStrict(expanded, cfg); err != nil {
		// The expanded text has other line numbers: give the error of the
		// file's own text when it has the same problem.
		if orig := decodeStrict(raw, Default()); orig != nil {
			return nil, orig
		}
		return nil, err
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
		return err
	}
	return nil
}

// AddForward adds a destination from a URL such as grpc://host:4317,
// grpcs://host:4317, http://host:4318 or https://host/otlp.
func (c *Config) AddForward(raw string) error {
	if raw == TypeBlackhole || raw == TypeBlackhole+"://" {
		c.Destinations = append(c.Destinations, Destination{
			Name: fmt.Sprintf("forward-%d", len(c.Destinations)+1), Type: TypeBlackhole,
		})
		return c.Validate()
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf(
			"--forward %q: want grpc://host:port, grpcs://, http://, https://host[/path] or blackhole", raw,
		)
	}
	d := Destination{Name: fmt.Sprintf("forward-%d", len(c.Destinations)+1)}
	switch u.Scheme {
	case ProtocolGRPC:
		d.Protocol, d.Endpoint, d.TLS.Insecure = ProtocolGRPC, u.Host, true
	case "grpcs":
		d.Protocol, d.Endpoint = ProtocolGRPC, u.Host
	case "http", "https":
		d.Protocol, d.Endpoint = "http/protobuf", raw
	default:
		return fmt.Errorf("--forward %q: unknown scheme %q", raw, u.Scheme)
	}
	c.Destinations = append(c.Destinations, d)
	return c.Validate()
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
	orDefault(&c.Receivers.GRPC.MaxRequestMiB, 16) // [guess]
	orDefault(&c.Receivers.HTTP.MaxRequestMiB, 16)
	orDefault(&c.Capture.TailSize, 1000)
	orDefault(&c.Capture.RequestLogSize, 500)
	orDefault(&c.Capture.SaveInterval, Duration(30*time.Second))
	orDefault(&c.Capture.Retention.MaxAge, Duration(7*24*time.Hour))
	orDefault(&c.Capture.Retention.MaxSize, ByteSize(1<<30))
	if err := c.Capture.Storage.Validate(c.Capture.DataDir); err != nil {
		return err
	}
	if err := c.File.Reload.validate(); err != nil {
		return err
	}
	if err := c.UI.Auth.validate(); err != nil {
		return err
	}
	if err := c.UI.TLS.Validate("ui"); err != nil {
		return err
	}
	if k := c.Receivers.Kafka; k != nil {
		if err := k.normalize(); err != nil {
			return err
		}
	}
	if err := errors.Join(c.Limits.Validate(), c.Sampling.Validate(), c.ClockSkew.Validate(),
		c.Duplicates.Validate()); err != nil {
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
	if t.Logs.Format == "" {
		t.Logs.Format = "text"
	}
	if t.Logs.Format != "text" && t.Logs.Format != "json" {
		return errors.New("telemetry.logs.format must be text or json")
	}
	if t.Metrics.Prometheus.Path == "" {
		t.Metrics.Prometheus.Path = "/metrics"
	}
	if !strings.HasPrefix(t.Metrics.Prometheus.Path, "/") || strings.HasPrefix(t.Metrics.Prometheus.Path, "/api/") {
		return errors.New("telemetry.metrics.prometheus.path must start with / and not be under /api/")
	}
	orDefault(&t.Metrics.Interval, Duration(30*time.Second))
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
	cp.UI.Auth = c.UI.Auth.redacted()
	if s3 := c.Capture.Storage.S3; s3 != nil && s3.SecretKey != "" {
		x := *s3
		x.SecretKey = redactedValue
		cp.Capture.Storage.S3 = &x
	}
	if k := c.Receivers.Kafka; k != nil {
		x := *k
		x.Kafka = *k.Redacted()
		cp.Receivers.Kafka = &x
	}
	return &cp
}

// Duration is a time.Duration written as "10s" in YAML and JSON.
type Duration time.Duration

// D returns the value as time.Duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

func (d Duration) String() string { return time.Duration(d).String() }

// MarshalJSON implements json.Marshaler.
func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

// UnmarshalJSON accepts "10s" or a number of nanoseconds.
func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		var n int64
		if err2 := json.Unmarshal(b, &n); err2 != nil {
			return err
		}
		*d = Duration(n)
		return nil
	}
	if s == "" {
		*d = 0
		return nil
	}
	v, err := parseDuration(s)
	*d = Duration(v)
	return err
}

// parseDuration is time.ParseDuration, plus whole days such as "7d".
func parseDuration(s string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	return time.ParseDuration(s)
}

// MarshalYAML implements yaml.Marshaler.
func (d Duration) MarshalYAML() (any, error) { return d.String(), nil }

// UnmarshalYAML implements yaml.Unmarshaler.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	v, err := parseDuration(n.Value)
	*d = Duration(v)
	return err
}

// Normalize applies defaults to a destination and validates it.
func (d *Destination) Normalize() error {
	if d.Name == "" {
		return errors.New("destination name is required")
	}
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
		return fmt.Errorf("destination %q: type must be empty, blackhole or kafka", d.Name)
	}
	if len(d.Signals) == 0 {
		d.Signals = model.AllSignals
	}
	for _, s := range d.Signals {
		if _, err := model.ParseSignal(string(s)); err != nil {
			return fmt.Errorf("destination %q: %w", d.Name, err)
		}
	}
	orDefault(&d.Timeout, Duration(10*time.Second))
	orDefault(&d.Queue.Size, 1000)
	orDefault(&d.Queue.Workers, 4)
	orDefault(&d.Retry.Initial, Duration(500*time.Millisecond))
	orDefault(&d.Retry.Max, Duration(30*time.Second))
	orDefault(&d.Retry.MaxElapsed, Duration(2*time.Minute))
	return d.Faults.validate(d.Name)
}

func (d *Destination) normalizeEndpoint() error {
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
	switch d.Compression {
	case "", "none", "gzip":
	default:
		return fmt.Errorf("destination %q: compression must be gzip or none", d.Name)
	}
	return nil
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
	Disabled   bool     `yaml:"disabled,omitempty" json:"disabled,omitempty"`
}

// redacted hides passwords, hashes and secrets.
func (a *UIAuth) redacted() *UIAuth {
	if a == nil {
		return nil
	}
	x := *a
	if x.SessionSecret != "" {
		x.SessionSecret = redactedValue
	}
	if a.Basic != nil {
		b := BasicAuth{Users: make([]BasicUser, len(a.Basic.Users))}
		for i, u := range a.Basic.Users {
			b.Users[i] = BasicUser{Username: u.Username, Password: redactedValue}
		}
		x.Basic = &b
	}
	if a.OIDC != nil {
		o := *a.OIDC
		if o.ClientSecret != "" {
			o.ClientSecret = redactedValue
		}
		x.OIDC = &o
	}
	return &x
}
