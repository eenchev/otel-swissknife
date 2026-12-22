package mcpserver

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// issuer is a fake OAuth authorization server: OIDC discovery and keys.
type issuer struct {
	srv    *httptest.Server
	signer jose.Signer
}

func newIssuer(t *testing.T) *issuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key},
		(&jose.SignerOptions{}).WithType("at+jwt").WithHeader("kid", "k1"))
	if err != nil {
		t.Fatal(err)
	}
	is := &issuer{signer: signer}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		err := json.NewEncoder(w).Encode(map[string]string{
			"issuer": is.srv.URL, "jwks_uri": is.srv.URL + "/jwks",
			"authorization_endpoint": is.srv.URL + "/auth", "token_endpoint": is.srv.URL + "/token",
		})
		if err != nil {
			t.Error(err)
		}
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		err := json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"},
		}})
		if err != nil {
			t.Error(err)
		}
	})
	is.srv = httptest.NewServer(mux)
	t.Cleanup(is.srv.Close)
	return is
}

func (is *issuer) token(t *testing.T, aud string, claims map[string]any) string {
	t.Helper()
	c := map[string]any{"iss": is.srv.URL, "aud": aud, "sub": "agent", "exp": time.Now().Add(time.Hour).Unix()}
	for k, v := range claims {
		c[k] = v
	}
	raw, err := jwt.Signed(is.signer).Claims(c).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

const resourceURL = "http://127.0.0.1:8090/mcp"

func oauthServer(t *testing.T, is *issuer, tokens ...Token) http.Handler {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Auth.Tokens = tokens
	cfg.Auth.OAuth = &OAuth{Issuer: is.srv.URL, Resource: resourceURL, Scopes: []string{"osk:read"}}
	if err := cfg.Validate(false); err != nil {
		t.Fatal(err)
	}
	s, err := New(cfg, "v")
	if err != nil {
		t.Fatal(err)
	}
	return s.Handler()
}

func post(h http.Handler, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{`+
			`"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	r.Header.Set("Mcp-Method", "server/discover")
	r.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestOAuth(t *testing.T) {
	is := newIssuer(t)
	static := "static-token-0123456789"
	h := oauthServer(t, is, Token{Token: static, Role: RoleWrite})
	cases := []struct {
		name, token string
		code        int
		challenge   string
	}{
		{"no token", "", http.StatusUnauthorized, `resource_metadata="http://127.0.0.1:8090/.well-known/oauth-protected-resource/mcp"`},
		{"garbage", "abc", http.StatusUnauthorized, `error="invalid_token"`},
		{"other audience", is.token(t, "https://other", map[string]any{"scope": "osk:read"}), http.StatusUnauthorized, `error="invalid_token"`},
		{"expired", is.token(t, resourceURL, map[string]any{"scope": "osk:read", "exp": time.Now().Add(-time.Hour).Unix()}), http.StatusUnauthorized, `error="invalid_token"`},
		{"no scope", is.token(t, resourceURL, map[string]any{"scope": "other"}), http.StatusForbidden, `error="insufficient_scope", resource_metadata=`},
		{"scope", is.token(t, resourceURL, map[string]any{"scope": "openid osk:read"}), 0, ""},
		{"scp list", is.token(t, resourceURL, map[string]any{"scp": []string{"osk:read"}}), 0, ""},
		{"scp text", is.token(t, resourceURL, map[string]any{"scp": "osk:read"}), 0, ""},
		{"static token", static, 0, ""},
	}
	for _, c := range cases {
		rec := post(h, c.token)
		if c.code == 0 {
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"supportedVersions"`) {
				t.Errorf("%s: refused: %d %s", c.name, rec.Code, rec.Body)
			}
			continue
		}
		if rec.Code != c.code || !strings.Contains(rec.Header().Get("WWW-Authenticate"), c.challenge) {
			t.Errorf("%s: %d %q", c.name, rec.Code, rec.Header().Get("WWW-Authenticate"))
		}
	}
}

func TestOAuthMetadata(t *testing.T) {
	is := newIssuer(t)
	h := oauthServer(t, is)
	for _, path := range []string{"/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, http.NoBody))
		var md struct {
			Resource string   `json:"resource"`
			Servers  []string `json:"authorization_servers"`
			Scopes   []string `json:"scopes_supported"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &md); err != nil || md.Resource != resourceURL ||
			md.Servers[0] != is.srv.URL || md.Scopes[0] != "osk:read" {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
}

// An issuer that does not answer is 503, not a refused token.
func TestOAuthIssuerDown(t *testing.T) {
	is := newIssuer(t)
	h := oauthServer(t, is)
	is.srv.Close()
	if rec := post(h, "a.b.c"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("issuer down: %d %s", rec.Code, rec.Body)
	}
}

func TestOAuthValidate(t *testing.T) {
	for _, o := range []OAuth{
		{Issuer: "http://idp.example.com", Resource: resourceURL},
		{Issuer: "https://idp.example.com", Resource: "mcp.example.com/mcp"},
		{Issuer: "https://idp.example.com", Resource: "https://mcp.example.com/mcp#x"},
	} {
		if err := o.validate(); err == nil {
			t.Errorf("%+v: no error", o)
		}
	}
	o := OAuth{Issuer: "https://idp.example.com", Resource: "https://mcp.example.com/"}
	if err := o.validate(); err != nil || o.Audience != o.Resource || o.metadataPath() != wellKnownPRM {
		t.Errorf("%+v %v %s", o, err, o.metadataPath())
	}
	o.Roles = &OAuthRoles{}
	if err := o.validate(); err == nil {
		t.Error("roles without values are accepted")
	}
	o.Roles.Read = []string{""}
	if err := o.validate(); err == nil {
		t.Error("an empty role value is accepted")
	}
	// OAuth alone is enough client auth on a public address.
	c := DefaultConfig()
	c.Listen = "0.0.0.0:8090"
	c.Auth.OAuth = &OAuth{Issuer: "https://idp.example.com", Resource: "https://mcp.example.com/mcp"}
	if err := c.Validate(false); err != nil {
		t.Error(err)
	}
}
