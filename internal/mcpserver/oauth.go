package mcpserver

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/eenchev/otel-swissknife/internal/hostguard"
)

// OAuth makes the MCP server an OAuth 2.1 resource server (MCP
// authorization spec): it accepts JWT access tokens of one authorization
// server and shows its protected resource metadata (RFC 9728).
type OAuth struct {
	// Issuer is the authorization server (OIDC discovery gives its keys).
	Issuer string `yaml:"issuer"`
	// Resource is the URL that the clients use for the MCP endpoint, for
	// example https://mcp.example.com/mcp.
	Resource string `yaml:"resource"`
	// Audience must be in the aud claim of a token. Empty: Resource.
	Audience string `yaml:"audience"`
	// Scopes must all be in a token. Empty: no scope check.
	Scopes []string `yaml:"scopes"`
}

const wellKnownPRM = "/.well-known/oauth-protected-resource"

func (o *OAuth) validate() error {
	for name, raw := range map[string]string{"issuer": o.Issuer, "resource": o.Resource} {
		u, err := url.Parse(raw)
		plain := u != nil && u.Scheme == "http" && hostguard.Loopback(u.Hostname())
		if err != nil || u.Host == "" || u.Fragment != "" || (u.Scheme != "https" && !plain) {
			return fmt.Errorf("auth.oauth.%s %q: want an https URL (http only on the loopback interface)", name, raw)
		}
	}
	if o.Audience == "" {
		o.Audience = o.Resource
	}
	return nil
}

// metadataPath is the path of the protected resource metadata: the
// well-known path and then the path of the resource (RFC 9728 3.1).
func (o *OAuth) metadataPath() string {
	u, _ := url.Parse(o.Resource) // validated
	return wellKnownPRM + strings.TrimRight(u.Path, "/")
}

func (o *OAuth) metadataURL() string {
	u, _ := url.Parse(o.Resource)
	return u.Scheme + "://" + u.Host + o.metadataPath()
}

// serveMetadata shows the protected resource metadata. It is public, as
// RFC 9728 tells, so that a client can find the authorization server.
func (o *OAuth) serveMetadata(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	err := json.NewEncoder(w).Encode(resourceMetadata{
		Resource: o.Resource, AuthorizationServers: []string{o.Issuer}, ScopesSupported: o.Scopes,
		BearerMethodsSupported: []string{"header"}, ResourceName: "OTEL SwissKnife MCP server",
	})
	if err != nil {
		slog.DebugContext(r.Context(), "write the resource metadata", "err", err)
	}
}

// resourceMetadata is the protected resource metadata (RFC 9728 2).
type resourceMetadata struct {
	Resource               string   `json:"resource"`
	AuthorizationServers   []string `json:"authorization_servers"`
	ScopesSupported        []string `json:"scopes_supported,omitempty"`
	BearerMethodsSupported []string `json:"bearer_methods_supported"`
	ResourceName           string   `json:"resource_name"`
}

// jwtVerifier checks JWT access tokens. It finds the keys of the issuer
// at the first token, thus an issuer that is down does not stop the start.
type jwtVerifier struct {
	cfg OAuth
	mu  sync.Mutex
	v   *oidc.IDTokenVerifier
}

func (j *jwtVerifier) verifier(ctx context.Context) (*oidc.IDTokenVerifier, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.v == nil {
		p, err := oidc.NewProvider(context.WithoutCancel(ctx), j.cfg.Issuer)
		if err != nil {
			return nil, fmt.Errorf("OIDC discovery: %w", err)
		}
		j.v = p.Verifier(&oidc.Config{ClientID: j.cfg.Audience})
	}
	return j.v, nil
}

var (
	errNoToken      = errors.New("a valid bearer token is necessary")
	errInvalidToken = errors.New("the bearer token is not valid")
	errScope        = errors.New("the bearer token does not have the necessary scopes")
)

// verify checks a JWT access token: signature, issuer, audience, expiry
// and scopes.
func (j *jwtVerifier) verify(ctx context.Context, raw string) error {
	v, err := j.verifier(ctx)
	if err != nil {
		return err
	}
	tok, err := v.Verify(ctx, raw)
	if err != nil {
		return fmt.Errorf("%w: %w", errInvalidToken, err)
	}
	var claims struct {
		Scope string `json:"scope"`
		Scp   any    `json:"scp"`
	}
	if err := tok.Claims(&claims); err != nil {
		return fmt.Errorf("%w: %w", errInvalidToken, err)
	}
	have := strings.Fields(claims.Scope)
	switch s := claims.Scp.(type) {
	case string:
		have = append(have, strings.Fields(s)...)
	case []any:
		for _, x := range s {
			if str, ok := x.(string); ok {
				have = append(have, str)
			}
		}
	}
	for _, want := range j.cfg.Scopes {
		if !slices.Contains(have, want) {
			return errScope
		}
	}
	return nil
}

// auth checks the bearer token of MCP clients. Without tokens and OAuth,
// it lets all requests through.
func (s *Server) auth(next http.Handler) http.Handler {
	return s.guard(s.cfg.Auth.Tokens, s.cfg.Auth.OAuth, next)
}

// metricsHandler is the metrics path, behind metrics.auth when it is set.
func (s *Server) metricsHandler() http.Handler {
	var tokens []string
	if a := s.cfg.Metrics.Auth; a != nil {
		tokens = a.Tokens
	}
	return s.guard(tokens, nil, http.HandlerFunc(s.metrics.serve))
}

func (s *Server) guard(tokens []string, oauth *OAuth, next http.Handler) http.Handler {
	if len(tokens) == 0 && oauth == nil {
		return next
	}
	var jwt *jwtVerifier
	if oauth != nil {
		jwt = &jwtVerifier{cfg: *oauth}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := checkToken(r, tokens, jwt)
		if err == nil {
			next.ServeHTTP(w, r)
			return
		}
		s.metrics.unauthorized.Add(1)
		code := http.StatusUnauthorized
		switch {
		case errors.Is(err, errScope):
			code = http.StatusForbidden
		case !errors.Is(err, errNoToken) && !errors.Is(err, errInvalidToken):
			code = http.StatusServiceUnavailable // the issuer cannot be reached
		}
		w.Header().Set("WWW-Authenticate", challenge(err, oauth))
		http.Error(w, err.Error(), code)
	})
}

func checkToken(r *http.Request, tokens []string, jwt *jwtVerifier) error {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || got == "" {
		return errNoToken
	}
	for _, t := range tokens {
		if subtle.ConstantTimeCompare([]byte(got), []byte(t)) == 1 {
			return nil
		}
	}
	if jwt == nil {
		return errInvalidToken
	}
	return jwt.verify(r.Context(), got)
}

// challenge is the WWW-Authenticate header (RFC 6750 3, RFC 9728 5.1).
func challenge(err error, oauth *OAuth) string {
	parts := []string{`Bearer realm="otel-swissknife-mcp"`}
	switch {
	case errors.Is(err, errScope):
		parts = append(parts, `error="insufficient_scope"`)
	case errors.Is(err, errInvalidToken):
		parts = append(parts, `error="invalid_token"`)
	}
	if oauth != nil {
		parts = append(parts, fmt.Sprintf("resource_metadata=%q", oauth.metadataURL()))
		if len(oauth.Scopes) > 0 {
			parts = append(parts, fmt.Sprintf("scope=%q", strings.Join(oauth.Scopes, " ")))
		}
	}
	return strings.Join(parts, ", ")
}
