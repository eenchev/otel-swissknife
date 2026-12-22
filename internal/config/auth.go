package config

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/eenchev/otel-swissknife/internal/confval"
)

// UI configures the web UI / API listener.
type UI struct {
	Listen string `yaml:"listen" json:"listen"`
	// Auth protects the UI and the API; off when nil.
	Auth *UIAuth `yaml:"auth,omitempty" json:"auth,omitempty"`
	// TLS serves the UI and the API over HTTPS, with optional mTLS.
	TLS *ServerTLS `yaml:"tls,omitempty" json:"tls,omitempty"`
	// AllowedHosts are the host names that the UI and the API accept in
	// the Host header ("osk.example.com", "*.example.com"), against DNS
	// rebinding. IP addresses and loopback names are always accepted.
	// Empty: on a loopback listener only loopback names, on other
	// listeners all names.
	AllowedHosts []string `yaml:"allowed_hosts,omitempty" json:"allowed_hosts,omitempty"`
	// ListRateLimit is the items per second above which the item list
	// asks for a filter before it shows items live (default 50; 0 = no
	// limit). The counters and charts always count all items.
	ListRateLimit float64 `yaml:"list_rate_limit" json:"list_rate_limit"`
}

// DefaultListRateLimit is the default of UI.ListRateLimit.
const DefaultListRateLimit = 50

// UIAuth configures sign-in to the UI and the API: HTTP basic auth,
// OpenID Connect, or both (browsers then use OIDC, scripts basic auth).
// The health endpoints stay open; MetricsAuth protects /metrics.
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
	if err := a.Basic.validate("ui.auth"); err != nil {
		return err
	}
	return a.OIDC.validate()
}

// validate checks the users; where names the auth section in errors.
func (b *BasicAuth) validate(where string) error {
	if b == nil {
		return nil
	}
	if len(b.Users) == 0 {
		return errors.New(where + ".basic needs users")
	}
	for _, u := range b.Users {
		if u.Username == "" || (u.Password == "") == (u.PasswordHash == "") {
			return fmt.Errorf("%s.basic user %q needs a username and one of password or password_hash", where, u.Username)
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

// redacted hides passwords, hashes and secrets.
func (a *UIAuth) redacted() *UIAuth {
	if a == nil {
		return nil
	}
	x := *a
	if x.SessionSecret != "" {
		x.SessionSecret = redactedValue
	}
	x.Basic = a.Basic.redacted()
	if a.OIDC != nil {
		o := *a.OIDC
		if o.ClientSecret != "" {
			o.ClientSecret = redactedValue
		}
		x.OIDC = &o
	}
	return &x
}

func (u *UI) validate() error {
	if err := u.Auth.validate(); err != nil {
		return err
	}
	if err := u.TLS.Validate("ui"); err != nil {
		return err
	}
	if u.ListRateLimit < 0 {
		return errors.New("ui.list_rate_limit must be 0 (no limit) or more")
	}
	return confval.ValidateHosts("ui.allowed_hosts", u.AllowedHosts)
}

func (b *BasicAuth) redacted() *BasicAuth {
	if b == nil {
		return nil
	}
	x := BasicAuth{Users: make([]BasicUser, len(b.Users))}
	for i, u := range b.Users {
		x.Users[i] = BasicUser{Username: u.Username, Password: redactedValue}
	}
	return &x
}

// MetricsAuth protects the metrics path: a scraper signs in with a bearer
// token or with basic auth. /livez and /readyz stay open for the probes.
type MetricsAuth struct {
	// Tokens are the bearer tokens (Authorization: Bearer <token>).
	Tokens []string `yaml:"tokens,omitempty" json:"-"`
	// Basic are the users, as in ui.auth.basic.
	Basic *BasicAuth `yaml:"basic,omitempty" json:"basic,omitempty"`
}

// minMetricsToken is the shortest metrics token.
const minMetricsToken = 16

func (a *MetricsAuth) validate(where string) error {
	if a == nil {
		return nil
	}
	if len(a.Tokens) == 0 && a.Basic == nil {
		return errors.New(where + " needs tokens or basic")
	}
	for _, t := range a.Tokens {
		if len(t) < minMetricsToken {
			return fmt.Errorf("%s.tokens: a token must have at least %d characters", where, minMetricsToken)
		}
	}
	return a.Basic.validate(where)
}

func (a *MetricsAuth) redacted() *MetricsAuth {
	if a == nil {
		return nil
	}
	return &MetricsAuth{Tokens: slices.Repeat([]string{redactedValue}, len(a.Tokens)), Basic: a.Basic.redacted()}
}
