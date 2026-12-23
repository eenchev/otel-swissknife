// Package mcpserver is the otel-swissknife MCP server: it gives an AI agent
// tools that read and (unless read-only) change a running otel-swissknife
// proxy, through the proxy's HTTP API. It runs as its own program, for
// example as a sidecar next to the proxy.
package mcpserver

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/eenchev/otel-swissknife/internal/confval"
	"github.com/eenchev/otel-swissknife/internal/hostguard"
)

// Config is the MCP server's config file.
type Config struct {
	// Listen is the address of the HTTP transport (streamable HTTP).
	Listen string `yaml:"listen"`
	// Path is the URL path of the MCP endpoint.
	Path string `yaml:"path"`
	// AllowedHosts are the host names that the HTTP transport accepts in
	// the Host header, against DNS rebinding ("mcp.example.com",
	// "*.example.com"). IP addresses and loopback names are always
	// accepted. Empty: on a loopback address only loopback names, on
	// other addresses all names.
	AllowedHosts []string `yaml:"allowed_hosts"`
	// Proxy is the otel-swissknife the tools work on.
	Proxy Proxy `yaml:"proxy"`
	// ReadOnly removes every tool that changes the proxy.
	ReadOnly bool `yaml:"read_only"`
	// Tools chooses the tools by name or group, with allow and deny lists.
	Tools Tools `yaml:"tools"`
	// Auth is the authentication of MCP clients.
	Auth Auth `yaml:"auth"`
	// Metrics is the Prometheus endpoint of the MCP server's own metrics.
	Metrics Metrics `yaml:"metrics"`
	// Logs are the level and the format of the server's own logs.
	Logs Logs `yaml:"logs"`
	// TLS serves MCP over HTTPS, with optional mTLS for the clients.
	TLS *confval.ServerTLS `yaml:"tls"`
}

// Proxy is how the MCP server reaches the proxy's API.
type Proxy struct {
	// URL is the proxy's UI and API address.
	URL string `yaml:"url"`
	// Username and Password sign in when the proxy has basic auth (ui.auth).
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	// Timeout of one API call.
	Timeout confval.Duration `yaml:"timeout"`
	// TLS for an https URL: the CA of the proxy, and a client certificate
	// for mTLS (the proxy's ui.tls.client_ca_file).
	TLS confval.TLS `yaml:"tls"`
}

// Auth is the authentication of MCP clients: a bearer token (static or an
// OAuth 2.1 access token), or basic auth. Each client has a Role.
type Auth struct {
	// Tokens are the accepted bearer tokens. Use ${file:/path} or
	// ${env:VAR} for them.
	Tokens []Token `yaml:"tokens"`
	// Basic accepts a list of users with passwords.
	Basic *BasicAuth `yaml:"basic"`
	// OAuth accepts JWT access tokens of an authorization server, as the
	// MCP authorization spec tells.
	OAuth *OAuth `yaml:"oauth"`
	// NoAuth accepts clients without a token. Only for a listen address on
	// the loopback interface, or with a network policy in front.
	NoAuth bool `yaml:"no_auth"`
}

// Metrics is the MCP server's Prometheus endpoint.
type Metrics struct {
	Path     string           `yaml:"path"`
	Disabled confval.Disabled `yaml:"enabled"`
	// Groups switches on the groups that are off by default: runtime.
	Groups map[string]bool `yaml:"groups"`
	// Auth protects the metrics path; nil leaves it open. The tokens open
	// only the metrics path, and the tokens of the MCP clients do not.
	Auth *MetricsAuth `yaml:"auth"`
}

// MetricsAuth is the authentication of the scrapers.
type MetricsAuth struct {
	// Tokens are the bearer tokens, of at least 16 characters.
	Tokens []string `yaml:"tokens"`
}

func (a *MetricsAuth) validate() error {
	if a == nil {
		return nil
	}
	if len(a.Tokens) == 0 {
		return errors.New("metrics.auth needs tokens")
	}
	return validateTokens("metrics.auth.tokens", a.Tokens)
}

// Logs are the server's own logs, on stderr.
type Logs struct {
	// Level is debug, info, warn or error (default info).
	Level string `yaml:"level"`
	// Format is text or json (default text).
	Format string `yaml:"format"`
}

// Logger makes the logger that writes to w.
func (l Logs) Logger(w io.Writer) (*slog.Logger, error) {
	var lvl slog.Level
	if l.Level != "" {
		if err := lvl.UnmarshalText([]byte(l.Level)); err != nil {
			return nil, fmt.Errorf("logs.level must be debug, info, warn or error, got %q", l.Level)
		}
	}
	opts := &slog.HandlerOptions{Level: lvl}
	switch strings.ToLower(l.Format) {
	case "", "text":
		return slog.New(slog.NewTextHandler(w, opts)), nil
	case "json":
		return slog.New(slog.NewJSONHandler(w, opts)), nil
	}
	return nil, fmt.Errorf("logs.format must be text or json, got %q", l.Format)
}

// Defaults.
const (
	DefaultListen = "127.0.0.1:8090"
	DefaultPath   = "/mcp"
	DefaultProxy  = "http://127.0.0.1:8080"
)

// DefaultConfig is the config without a file.
func DefaultConfig() Config {
	return Config{
		Listen: DefaultListen, Path: DefaultPath,
		Proxy:   Proxy{URL: DefaultProxy, Timeout: confval.Duration(30e9)},
		Metrics: Metrics{Path: "/metrics"},
	}
}

// LoadConfig reads a config file on top of the defaults. An empty path
// gives the defaults.
func LoadConfig(path string) (Config, error) {
	cfg := DefaultConfig()
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return cfg, err
		}
		raw, err = confval.ExpandYAML(raw)
		if err != nil {
			return cfg, fmt.Errorf("%s: %w", path, err)
		}
		dec := yaml.NewDecoder(bytes.NewReader(raw))
		dec.KnownFields(true)
		if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
			return cfg, fmt.Errorf("%s: %w", path, err)
		}
	}
	return cfg, nil
}

// Validate checks the config. stdio is true for the stdio transport, which
// needs no listen address and no client auth.
func (c *Config) Validate(stdio bool) error {
	u, err := url.Parse(c.Proxy.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("proxy.url %q: want http(s)://host:port", c.Proxy.URL)
	}
	c.Proxy.URL = strings.TrimRight(c.Proxy.URL, "/")
	if c.Proxy.Timeout <= 0 {
		c.Proxy.Timeout = confval.Duration(30e9)
	}
	if (c.Proxy.Username == "") != (c.Proxy.Password == "") {
		return errors.New("proxy: give both username and password, or neither")
	}
	if t := c.Proxy.TLS; (t.CertFile == "") != (t.KeyFile == "") {
		return errors.New("proxy.tls: give both cert_file and key_file, or neither")
	}
	for g := range c.Metrics.Groups {
		if g != groupRuntime {
			return fmt.Errorf("metrics.groups: unknown group %q (the group is %s)", g, groupRuntime)
		}
	}
	if _, err := selectTools(allTools(), c.Tools, c.ReadOnly); err != nil {
		return err
	}
	if stdio {
		return nil
	}
	return c.validateHTTP()
}

// validateHTTP checks the settings of the HTTP transport.
func (c *Config) validateHTTP() error {
	if err := c.TLS.Validate("mcp"); err != nil {
		return err
	}
	if err := confval.ValidateHosts("allowed_hosts", c.AllowedHosts); err != nil {
		return err
	}
	if !strings.HasPrefix(c.Path, "/") || (!bool(c.Metrics.Disabled) && !strings.HasPrefix(c.Metrics.Path, "/")) {
		return errors.New("path and metrics.path must start with /")
	}
	if !bool(c.Metrics.Disabled) && c.Metrics.Path == c.Path {
		return errors.New("path and metrics.path must be different")
	}
	if err := errors.Join(c.Auth.validate(), c.Metrics.Auth.validate()); err != nil {
		return err
	}
	if !c.Auth.on() && !c.Auth.NoAuth && !loopback(c.Listen) {
		return fmt.Errorf("listen %s is not on the loopback interface: set auth.tokens, "+
			"auth.basic or auth.oauth (or auth.no_auth)",
			c.Listen)
	}
	return nil
}

// on is true when clients must sign in.
func (a *Auth) on() bool { return len(a.Tokens) > 0 || a.Basic != nil || a.OAuth != nil }

func (a *Auth) validate() error {
	raw := make([]string, len(a.Tokens))
	for i, t := range a.Tokens {
		raw[i] = t.Token
		if err := t.Role.validate("auth.tokens " + t.name(i)); err != nil {
			return err
		}
	}
	if err := errors.Join(validateTokens("auth.tokens", raw), a.Basic.validate()); err != nil {
		return err
	}
	if a.OAuth != nil {
		return a.OAuth.validate()
	}
	return nil
}

func validateTokens(where string, tokens []string) error {
	for _, t := range tokens {
		if len(t) < 16 {
			return errors.New(where + ": a token must have at least 16 characters")
		}
	}
	return nil
}

func loopback(addr string) bool { return hostguard.Loopback(addr) }
