package mcpserver

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"go.yaml.in/yaml/v3"
	"golang.org/x/crypto/bcrypt"

	"github.com/eenchev/otel-swissknife/internal/caller"
)

// fakeProxy records the caller and counts the changes that it gets.
type fakeProxy struct {
	srv     *httptest.Server
	caller  atomic.Value
	changes atomic.Int64
}

func newFakeProxy(t *testing.T) *fakeProxy {
	t.Helper()
	p := &fakeProxy{}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			p.changes.Add(1)
			p.caller.Store(r.Header.Get(caller.Header))
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *fakeProxy) server(t *testing.T, mut func(*Config)) http.Handler {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Proxy.URL = p.srv.URL
	mut(&cfg)
	if err := cfg.Validate(false); err != nil {
		t.Fatal(err)
	}
	s, err := New(cfg, "v")
	if err != nil {
		t.Fatal(err)
	}
	return s.Handler()
}

// rpc sends one request of protocol 2025-06-18 with an Authorization header.
func rpc(h http.Handler, authz, method, params string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/mcp",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+`}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("Mcp-Protocol-Version", "2025-06-18")
	r.Header.Set(caller.Header, "forged")
	if authz != "" {
		r.Header.Set("Authorization", authz)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func toolNames(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	body := rec.Body.String()
	if _, data, ok := strings.Cut(body, "data: "); ok {
		body = data
	}
	var out struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.NewDecoder(strings.NewReader(body)).Decode(&out); err != nil {
		t.Fatalf("%v: %d %s", err, rec.Code, rec.Body)
	}
	names := make([]string, len(out.Result.Tools))
	for i, x := range out.Result.Tools {
		names[i] = x.Name
	}
	return names
}

const callReset = `{"name":"reset_stats","arguments":{"signal":"traces"}}`

// checkRole lists the tools and calls a write tool. A client with the read
// role must not see the tool, and its call must not reach the proxy.
func checkRole(t *testing.T, p *fakeProxy, h http.Handler, authz string, role Role, who string) {
	t.Helper()
	names := toolNames(t, rpc(h, authz, "tools/list", `{}`))
	if !slices.Contains(names, "get_overview") || slices.Contains(names, "reset_stats") != (role == RoleWrite) {
		t.Errorf("%s: wrong tools for %s: %v", who, role, names)
	}
	before := p.changes.Load()
	rec := rpc(h, authz, "tools/call", callReset)
	if got := p.changes.Load() - before; (got == 1) != (role == RoleWrite) {
		t.Errorf("%s: %d changes with the role %s: %s", who, got, role, rec.Body)
	}
	if role == RoleWrite {
		if got := p.caller.Load(); got != who {
			t.Errorf("caller %q, want %q", got, who)
		}
	} else if !strings.Contains(rec.Body.String(), "unknown tool") {
		t.Errorf("%s: %s", who, rec.Body)
	}
}

func TestRolesOfTokensAndUsers(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("bob-pw"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	var tokens []Token
	if err := yaml.Unmarshal([]byte("- old-token-0123456789\n"+
		"- {name: ci, role: read, token: ci-token-0123456789}\n"+
		"- {role: write, token: rw-token-0123456789}\n"), &tokens); err != nil {
		t.Fatal(err)
	}
	p := newFakeProxy(t)
	h := p.server(t, func(c *Config) {
		c.Auth.Tokens = tokens
		c.Auth.Basic = &BasicAuth{Users: []BasicUser{
			{Username: "ann", Password: "ann-pw", Role: RoleRead},
			{Username: "bob", PasswordHash: string(hash), Role: RoleWrite},
		}}
	})
	basic := func(user, pass string) string {
		r := &http.Request{Header: http.Header{}}
		r.SetBasicAuth(user, pass)
		return r.Header.Get("Authorization")
	}
	checkRole(t, p, h, "Bearer old-token-0123456789", RoleWrite, "token:1") // as before roles
	checkRole(t, p, h, "bearer ci-token-0123456789", RoleRead, "token:ci")
	checkRole(t, p, h, "Bearer rw-token-0123456789", RoleWrite, "token:3")
	checkRole(t, p, h, basic("ann", "ann-pw"), RoleRead, "basic:ann")
	checkRole(t, p, h, basic("bob", "bob-pw"), RoleWrite, "basic:bob")

	rec := rpc(h, "", "tools/list", `{}`)
	if ch := rec.Header().Values("WWW-Authenticate"); rec.Code != 401 || len(ch) != 2 ||
		!strings.HasPrefix(ch[0], "Bearer ") || !strings.HasPrefix(ch[1], "Basic ") {
		t.Errorf("no credentials: %d %v", rec.Code, ch)
	}
	for _, a := range []string{"Digest x", "Bearer", "Bearer ann-pw", "Basic !"} {
		if rec := rpc(h, a, "tools/list", `{}`); rec.Code != 401 {
			t.Errorf("%s: %d", a, rec.Code)
		}
	}
	// Too many wrong passwords: also the right one must wait.
	for range 10 {
		rpc(h, basic("bob", "wrong"), "tools/list", `{}`)
	}
	if rec := rpc(h, basic("bob", "bob-pw"), "tools/list", `{}`); rec.Code != 429 || rec.Header().Get("Retry-After") == "" {
		t.Errorf("after wrong passwords: %d", rec.Code)
	}
}

func TestTokenConfig(t *testing.T) {
	for _, in := range []string{"{token: t, rol: read}", "[a]", "{token: [x], role: read}"} {
		var tok Token
		if err := yaml.Unmarshal([]byte(in), &tok); err == nil && tok.Role.validate("x") == nil {
			t.Errorf("%s is accepted: %+v", in, tok)
		}
	}
}

// Without sign-in, every client has all tools, as with no_auth before. The
// proxy gets no caller, also when the client writes one.
func TestRoleWithoutAuth(t *testing.T) {
	p := newFakeProxy(t)
	checkRole(t, p, p.server(t, func(*Config) {}), "", RoleWrite, "")
}

func TestReadOnlyIsAboveTheRole(t *testing.T) {
	p := newFakeProxy(t)
	h := p.server(t, func(c *Config) {
		c.ReadOnly = true
		c.Auth.Tokens = []Token{{Token: "rw-token-0123456789", Role: RoleWrite}}
	})
	if n := toolNames(t, rpc(h, "Bearer rw-token-0123456789", "tools/list", `{}`)); slices.Contains(n, "reset_stats") {
		t.Error("read_only does not remove the write tools")
	}
}

func TestOAuthRoles(t *testing.T) {
	is := newIssuer(t)
	p := newFakeProxy(t)
	type claims = map[string]any
	cases := []struct {
		name, claim string
		claims      claims
		role        Role // empty: 403
	}{
		{"scope read", "", claims{"scope": "openid r"}, RoleRead},
		{"scope write", "", claims{"scope": "r w"}, RoleWrite},
		{"scp list", "", claims{"scp": []string{"w"}}, RoleWrite},
		{"no scope", "", claims{"groups": []string{"w"}}, ""},
		{"groups", "groups", claims{"groups": []string{"x", "w"}}, RoleWrite},
		{"group text", "groups", claims{"groups": "r"}, RoleRead},
		{"scope is not a group", "groups", claims{"scope": "w"}, ""},
		{"part of a name", "groups", claims{"groups": []string{"ww", "W"}}, ""},
		{"nested", "realm_access.roles", claims{"realm_access": claims{"roles": []string{"r"}}}, RoleRead},
		{"nested, other type", "realm_access.roles", claims{"realm_access": "w"}, ""},
		{"URL", "https://example.com/roles", claims{"https://example.com/roles": []string{"w"}}, RoleWrite},
		{"other type", "groups", claims{"groups": 1}, ""},
	}
	for _, c := range cases {
		h := p.server(t, func(cfg *Config) {
			cfg.Auth.OAuth = &OAuth{
				Issuer: is.srv.URL, Resource: resourceURL, UserClaim: "email",
				Roles: &OAuthRoles{Claim: c.claim, Read: []string{"r"}, Write: []string{"w"}},
			}
		})
		c.claims["email"] = "ann@example.com"
		authz := "Bearer " + is.token(t, resourceURL, c.claims)
		if c.role != "" {
			checkRole(t, p, h, authz, c.role, "oauth:ann@example.com")
			continue
		}
		rec := rpc(h, authz, "tools/list", `{}`)
		// Only a client that can ask for a scope gets insufficient_scope.
		ch := rec.Header().Get("WWW-Authenticate")
		if rec.Code != 403 || strings.Contains(ch, "insufficient_scope") != (c.claim == "") ||
			strings.Contains(ch, `scope="r w"`) != (c.claim == "") {
			t.Errorf("%s: %d %s", c.name, rec.Code, ch)
		}
	}
	// Without roles, every valid token can write, as before.
	h := p.server(t, func(cfg *Config) { cfg.Auth.OAuth = &OAuth{Issuer: is.srv.URL, Resource: resourceURL} })
	checkRole(t, p, h, "Bearer "+is.token(t, resourceURL, nil), RoleWrite, "oauth:agent")
}
