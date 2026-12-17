package auth

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/eenchev/otel-swissknife/internal/config"
)

// provider is a minimal OpenID Connect provider for tests.
type provider struct {
	*httptest.Server
	key       *rsa.PrivateKey
	challenge string // the PKCE challenge from the last authorize URL
	nonce     string
	email     string
	verified  bool
}

func newProvider(t *testing.T) *provider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &provider{key: key, email: "dev@example.com", verified: true}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{
			"issuer": p.URL, "authorization_endpoint": p.URL + "/authorize", "token_endpoint": p.URL + "/token",
			"jwks_uri": p.URL + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"},
		}})
	})
	mux.HandleFunc("POST /token", p.token)
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Close)
	return p
}

func (p *provider) token(w http.ResponseWriter, r *http.Request) {
	sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
	if r.FormValue("code") != "good-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != p.challenge {
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
		return
	}
	signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: p.key},
		(&jose.SignerOptions{}).WithHeader("kid", "k1"))
	claims, err := json.Marshal(map[string]any{
		"iss": p.URL, "aud": "client", "sub": "1", "email": p.email, "email_verified": p.verified,
		"nonce": p.nonce, "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	sig, _ := signer.Sign(claims)
	idt, _ := sig.CompactSerialize()
	writeJSON(w, map[string]any{"access_token": "at", "token_type": "Bearer", "id_token": idt})
}

func oidcAuth(t *testing.T, p *provider) http.Handler {
	t.Helper()
	a, err := New(config.UIAuth{SessionTTL: config.Duration(time.Hour), OIDC: &config.OIDCAuth{
		Issuer: p.URL, ClientID: "client", RedirectURL: "http://ui/auth/callback", AllowedDomains: []string{"Example.com"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return a.Wrap(okHandler)
}

// signIn runs the login and the callback; it returns the callback response.
func signIn(t *testing.T, h http.Handler, p *provider, code string, mangle func(url.Values)) *httptest.ResponseRecorder {
	t.Helper()
	w := do(h, "/auth/login", nil)
	loc, err := url.Parse(w.Header().Get("Location"))
	if w.Code != http.StatusFound || err != nil || !strings.HasPrefix(loc.String(), p.URL+"/authorize") {
		t.Fatalf("login: %d %s", w.Code, loc)
	}
	q := loc.Query()
	p.challenge, p.nonce = q.Get("code_challenge"), q.Get("nonce")
	cb := url.Values{"state": {q.Get("state")}, "code": {code}}
	if mangle != nil {
		mangle(cb)
	}
	login := w.Result().Cookies()[0]
	return do(h, "/auth/callback?"+cb.Encode(), func(r *http.Request) { r.AddCookie(login) })
}

func TestOIDCSignIn(t *testing.T) {
	p := newProvider(t)
	h := oidcAuth(t, p)
	if w := do(h, "/traces", nil); w.Code != http.StatusFound || w.Header().Get("Location") != "/auth/login" {
		t.Fatalf("page without session: %d %v", w.Code, w.Header())
	}
	if w := do(h, "/api/v1/stats", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("api without session: %d", w.Code)
	}
	w := signIn(t, h, p, "good-code", nil)
	if w.Code != http.StatusFound {
		t.Fatalf("callback: %d %s", w.Code, w.Body)
	}
	var session *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie && c.Value != "" {
			session = c
		}
	}
	if session == nil {
		t.Fatal("no session cookie")
	}
	w = do(h, "/auth/me", func(r *http.Request) { r.AddCookie(session) })
	if !strings.Contains(w.Body.String(), `"user":"dev@example.com","method":"oidc"`) {
		t.Errorf("me: %s", w.Body)
	}
	if w := do(h, "/api/v1/stats", func(r *http.Request) { r.AddCookie(session) }); w.Code != 200 {
		t.Errorf("api with session: %d", w.Code)
	}
}

// The sign-in state cookie is signed with the same secret as the session,
// but it must not work as a session.
func TestOIDCLoginCookieIsNoSession(t *testing.T) {
	p := newProvider(t)
	h := oidcAuth(t, p)
	login := do(h, "/auth/login", nil).Result().Cookies()[0]
	forged := &http.Cookie{Name: sessionCookie, Value: login.Value}
	if w := do(h, "/api/v1/stats", func(r *http.Request) { r.AddCookie(forged) }); w.Code != http.StatusUnauthorized {
		t.Fatalf("a login cookie used as the session: %d", w.Code)
	}
}

func TestOIDCFailures(t *testing.T) {
	p := newProvider(t)
	h := oidcAuth(t, p)
	cases := []struct {
		name, code, email string
		verified          bool
	}{
		{"exchange", "bad-code", "dev@example.com", true},
		{"denied", "good-code", "dev@other.org", true},
		{"unverified", "good-code", "dev@example.com", false},
	}
	for _, c := range cases {
		p.email, p.verified = c.email, c.verified
		if w := signIn(t, h, p, c.code, nil); w.Code != http.StatusForbidden {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body)
		}
	}
	p.email, p.verified = "dev@example.com", true
	if w := signIn(t, h, p, "good-code", func(v url.Values) { v.Set("state", "other") }); w.Code != http.StatusForbidden {
		t.Errorf("state: %d", w.Code)
	}
	if w := signIn(t, h, p, "good-code", func(v url.Values) { v.Set("error", "access_denied") }); !strings.Contains(w.Body.String(), "access_denied") {
		t.Errorf("provider error: %s", w.Body)
	}
	if w := do(h, "/auth/callback?state=x", nil); w.Code != http.StatusForbidden {
		t.Errorf("no login cookie: %d", w.Code)
	}
}

func TestOIDCProviderDown(t *testing.T) {
	p := newProvider(t)
	h := oidcAuth(t, p)
	p.Close()
	if w := do(h, "/auth/login", nil); w.Code != http.StatusBadGateway {
		t.Errorf("login with provider down: %d", w.Code)
	}
}
