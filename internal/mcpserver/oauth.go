package mcpserver

import (
	"context"
	"encoding/json"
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
	// Roles maps a claim to the read and the write role. Empty: every
	// valid token has the write role.
	Roles *OAuthRoles `yaml:"roles"`
	// UserClaim is the claim with the user name for the audit, for example
	// email. Empty: sub.
	UserClaim string `yaml:"user_claim"`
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
	if o.Roles != nil {
		return o.Roles.validate()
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
		Resource: o.Resource, AuthorizationServers: []string{o.Issuer}, ScopesSupported: o.allScopes(),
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

// verify checks a JWT access token: signature, issuer, audience, expiry
// and scopes. It gives the user and the role of the token.
func (j *jwtVerifier) verify(ctx context.Context, raw string) (identity, error) {
	v, err := j.verifier(ctx)
	if err != nil {
		return identity{}, err
	}
	tok, err := v.Verify(ctx, raw)
	if err != nil {
		return identity{}, fmt.Errorf("%w: %w", errInvalidToken, err)
	}
	var claims map[string]any
	if err := tok.Claims(&claims); err != nil {
		return identity{}, fmt.Errorf("%w: %w", errInvalidToken, err)
	}
	have := scopesOf(claims)
	for _, want := range j.cfg.Scopes {
		if !slices.Contains(have, want) {
			return identity{}, errScope
		}
	}
	id := identity{"oauth:" + j.cfg.user(tok.Subject, claims), RoleWrite}
	if j.cfg.Roles != nil {
		if id.role = j.cfg.Roles.role(claims); id.role == "" {
			return identity{}, errRole
		}
	}
	return id, nil
}

// user is the name of the user for the audit: UserClaim, or the subject.
func (o *OAuth) user(sub string, claims map[string]any) string {
	if s, ok := claim(claims, o.UserClaim).(string); ok && s != "" {
		return s
	}
	return sub
}
