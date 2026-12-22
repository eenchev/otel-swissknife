package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/confval"
)

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	tok := filepath.Join(dir, "token")
	if err := os.WriteFile(tok, []byte("abcdefghijklmnopqrstuvwxyz\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MCP_PROXY_PASSWORD", "pw")
	f := filepath.Join(dir, "mcp.yaml")
	body := "listen: 0.0.0.0:9000\nproxy:\n  url: http://proxy:8080/\n  username: u\n" +
		"  password: ${env:MCP_PROXY_PASSWORD}\nauth:\n  tokens: [\"${file:" + tok + "}\"]\nread_only: true\n"
	if err := os.WriteFile(f, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(false); err != nil {
		t.Fatal(err)
	}
	if cfg.Proxy.URL != "http://proxy:8080" || cfg.Proxy.Password != "pw" || cfg.Path != DefaultPath ||
		cfg.Auth.Tokens[0].Token != "abcdefghijklmnopqrstuvwxyz" || !cfg.ReadOnly {
		t.Errorf("config: %+v", cfg)
	}
	if err := os.WriteFile(f, []byte("bogus: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(f); err == nil {
		t.Error("an unknown key is accepted")
	}
	if _, err := LoadConfig(filepath.Join(dir, "none")); err == nil {
		t.Error("a missing file is accepted")
	}
	if cfg, err := LoadConfig(""); err != nil || cfg.Listen != DefaultListen {
		t.Errorf("defaults: %v %+v", err, cfg)
	}
}

func basicUsers(users ...BasicUser) func(*Config) {
	return func(c *Config) { c.Auth.Basic = &BasicAuth{Users: users} }
}

func TestValidate(t *testing.T) {
	cases := map[string]func(*Config){
		"bad url":           func(c *Config) { c.Proxy.URL = "proxy:8080" },
		"user only":         func(c *Config) { c.Proxy.Username = "u" },
		"no auth on public": func(c *Config) { c.Listen = "0.0.0.0:8090" },
		"short token":       func(c *Config) { c.Auth.Tokens = []Token{{Token: "short", Role: RoleWrite}} },
		"bad token role":    func(c *Config) { c.Auth.Tokens = []Token{{Token: "0123456789abcdef", Role: "admin"}} },
		"no basic users":    func(c *Config) { c.Auth.Basic = &BasicAuth{} },
		"basic no role":     basicUsers(BasicUser{Username: "u", Password: "p"}),
		"basic no password": basicUsers(BasicUser{Username: "u", Role: RoleRead}),
		"basic two secrets": basicUsers(BasicUser{Username: "u", Password: "p", PasswordHash: "h", Role: RoleRead}),
		"basic bad hash":    basicUsers(BasicUser{Username: "u", PasswordHash: "h", Role: RoleRead}),
		"basic colon":       basicUsers(BasicUser{Username: "u:v", Password: "p", Role: RoleRead}),
		"basic same name": basicUsers(BasicUser{Username: "u", Password: "p", Role: RoleRead},
			BasicUser{Username: "u", Password: "q", Role: RoleWrite}),
		"bad path":   func(c *Config) { c.Path = "mcp" },
		"same paths": func(c *Config) { c.Metrics.Path = c.Path },
		"cert only":  func(c *Config) { c.Proxy.TLS.CertFile = "x" },
		"tls no key": func(c *Config) { c.TLS = &confval.ServerTLS{CertFile: "x"} },
	}
	for name, mut := range cases {
		c := DefaultConfig()
		mut(&c)
		if err := c.Validate(false); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	ok := map[string]func(*Config){
		"loopback":  func(*Config) {},
		"localhost": func(c *Config) { c.Listen = "localhost:1" },
		"basic": func(c *Config) {
			c.Listen = ":8090"
			basicUsers(BasicUser{Username: "u", Password: "p", Role: RoleRead})(c)
		},
		"no_auth": func(c *Config) { c.Listen = ":8090"; c.Auth.NoAuth = true },
		"stdio":   func(c *Config) { c.Listen = "0.0.0.0:1"; c.Proxy.Timeout = 0 },
	}
	for name, mut := range ok {
		c := DefaultConfig()
		mut(&c)
		if err := c.Validate(name == "stdio"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if loopback("nonsense") {
		t.Error("loopback(nonsense)")
	}
}

func TestBuild(t *testing.T) {
	tl := tool{method: http.MethodPost, path: "/x/{id}/{n}", params: []param{
		{name: "id", in: inPath, required: true},
		{name: "n", in: inPath},
		{name: "q", in: inQuery},
		{name: "a", in: inBody},
		{name: "b", in: inBody},
	}}
	path, q, body, err := build(tl, map[string]any{"id": "a/b", "n": float64(7), "q": true, "a": 1, "b": nil})
	if err != nil || path != "/x/a%2Fb/7" || q.Get("q") != "true" {
		t.Fatalf("build: %v %s %v", err, path, q)
	}
	if m, _ := body.(map[string]any); len(m) != 1 || m["a"] != 1 {
		t.Errorf("body: %v", body)
	}
	if _, _, _, err := build(tl, map[string]any{}); err == nil {
		t.Error("a missing required argument is accepted")
	}
	if _, _, _, err := build(tl, map[string]any{"id": "x"}); err == nil {
		t.Error("a missing path argument is accepted")
	}
	whole := tool{method: http.MethodPut, path: "/w", params: []param{{name: "body", in: inWhole}}}
	if _, _, _, err := build(whole, map[string]any{"body": "text"}); err == nil {
		t.Error("a body that is not an object is accepted")
	}
	if _, _, body, _ := build(whole, nil); body == nil {
		t.Error("PUT without arguments has no body")
	}
}

// Every tool has a unique name, a description, and path arguments that
// fill its path.
func TestToolTable(t *testing.T) {
	seen := map[string]bool{}
	for _, tl := range allTools() {
		if seen[tl.name] || tl.desc == "" || tl.title == "" || len(tl.desc) > 400 {
			t.Errorf("%s: duplicate name, or description missing or too long", tl.name)
		}
		seen[tl.name] = true
		if tl.write == (tl.method == http.MethodGet) && tl.write {
			t.Errorf("%s: a write tool with GET", tl.name)
		}
		for _, p := range tl.params {
			if p.in == inPath && !strings.Contains(tl.path, "{"+p.name+"}") {
				t.Errorf("%s: path argument %s not in %s", tl.name, p.name, tl.path)
			}
		}
		if s := mcpTool(tl).InputSchema; s == nil {
			t.Errorf("%s: no schema", tl.name)
		}
	}
}

func TestClientErrors(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/text":
			_, _ = w.Write([]byte("plain"))
		case "/api/v1/big":
			_, _ = w.Write(make([]byte, maxResponse+10))
		case "/api/v1/boom":
			w.WriteHeader(http.StatusBadGateway)
		default:
			http.Error(w, `{"error":"nope"}`, http.StatusConflict)
		}
	}))
	defer api.Close()
	c, err := newClient(Proxy{URL: api.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if raw, err := c.do(ctx, http.MethodGet, "/text", nil); err != nil || !strings.Contains(string(raw), "plain") {
		t.Errorf("text: %v %s", err, raw)
	}
	if _, err := c.do(ctx, http.MethodGet, "/big", nil); err == nil {
		t.Error("a large answer is accepted")
	}
	_, err = c.do(ctx, http.MethodGet, "/boom", nil)
	if result(err) != resultProxy || !strings.Contains(err.Error(), "Bad Gateway") {
		t.Errorf("502: %v", err)
	}
	_, err = c.do(ctx, http.MethodPost, "/other", map[string]any{})
	if result(err) != resultRejected || !strings.Contains(err.Error(), "nope") {
		t.Errorf("409: %v", err)
	}
	if result(errors.New("x")) != resultError {
		t.Error("result of a plain error")
	}
	if _, err := newClient(Proxy{URL: api.URL, TLS: confval.TLS{CAFile: "/nonexistent"}}); err == nil {
		t.Error("a missing CA file is accepted")
	}
}

func TestReadOnlyTools(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ReadOnly = true
	s, err := New(cfg, "v")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Tools()) != len(readTools)+len(moreReadTools)+len(clusterTools) || !strings.Contains(instructions(access{}, true), "read-only") {
		t.Errorf("read-only tools: %v", s.Tools())
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", http.NoBody))
	if rec.Code != http.StatusOK {
		t.Errorf("healthz: %d", rec.Code)
	}
}

func TestMetricNames(t *testing.T) {
	m := newMetrics("v", false)
	m.observe("t", nil, 1e9)
	rec := httptest.NewRecorder()
	m.serve(rec, nil)
	for _, n := range MetricNames() {
		if !strings.Contains(rec.Body.String(), n) {
			t.Errorf("/metrics lacks %s", n)
		}
	}
}

// The example of docs/mcp.md loads, with its secret files in a temporary
// directory.
func TestExampleConfig(t *testing.T) {
	raw, err := os.ReadFile("../../examples/mcp/mcp.yaml")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	n := 0
	raw = regexp.MustCompile(`\$\{file:[^}]+\}`).ReplaceAllFunc(raw, func([]byte) []byte {
		n++
		p := filepath.Join(dir, strconv.Itoa(n))
		if err := os.WriteFile(p, []byte("0123456789abcdef-secret\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return []byte("${file:" + p + "}")
	})
	t.Setenv("MCP_TOKEN_CI", "0123456789abcdef-ci")
	f := filepath.Join(dir, "mcp.yaml")
	if err := os.WriteFile(f, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(false); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Auth.Tokens) != 2 || cfg.Auth.Tokens[0].Role != RoleWrite || cfg.Auth.Tokens[1].Role != RoleRead ||
		len(cfg.Auth.Basic.Users) != 2 || cfg.Auth.OAuth.Roles == nil || cfg.Proxy.TLS.CAFile == "" {
		t.Errorf("example: %+v", cfg)
	}
}

// A web page in a browser must not call the MCP server.
func TestSAMLExampleConfig(t *testing.T) {
	cfg, err := LoadConfig("../../examples/mcp/saml-keycloak/mcp.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(false); err != nil || cfg.Auth.OAuth.Roles.Claim != "realm_access.roles" {
		t.Errorf("%v %+v", err, cfg.Auth.OAuth)
	}
}

func TestCrossOrigin(t *testing.T) {
	s, err := New(DefaultConfig(), "v")
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	r.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, r)
	if rec.Code != http.StatusForbidden {
		t.Errorf("cross-site POST: %d %s", rec.Code, rec.Body)
	}
}

// Each tool calls an API route of the proxy's OpenAPI document.
func TestToolsMatchOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	param := regexp.MustCompile(`\{[^}]+\}`)
	for _, tl := range allTools() {
		found := false
		for path, ops := range spec.Paths {
			quoted := regexp.QuoteMeta(param.ReplaceAllString(path, "PARAM"))
			re := regexp.MustCompile("^" + strings.ReplaceAll(quoted, "PARAM", `[^/]+`) + "$")
			if _, ok := ops[strings.ToLower(tl.method)]; ok && re.MatchString(apiPath(tl)) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("tool %s: %s %s is not in api/openapi.json", tl.name, tl.method, tl.path)
		}
	}
}

// apiPath is the path of a tool's call, with x for the path arguments.
func apiPath(tl tool) string {
	p := regexp.MustCompile(`\{[^}]+\}`).ReplaceAllString(tl.path, "x")
	if tl.root {
		return p
	}
	return "/api/v1" + p
}

func TestRootToolAnyStatus(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/readyz" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"ready":false,"reason":"shutting down"}`))
	}))
	defer api.Close()
	cfg := DefaultConfig()
	cfg.Proxy.URL = api.URL
	s, err := New(cfg, "v")
	if err != nil {
		t.Fatal(err)
	}
	var ready tool
	for _, tl := range allTools() {
		if tl.name == "get_readiness" {
			ready = tl
		}
	}
	out, err := s.call(context.Background(), ready, nil)
	if err != nil || !strings.Contains(string(out), "shutting down") {
		t.Errorf("readiness: %v %s", err, out)
	}
	if _, err := s.call(context.Background(), tool{method: http.MethodGet, path: "/x"}, nil); err == nil {
		t.Error("a 404 of an API tool is no error")
	}
}
