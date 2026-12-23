package mcpserver

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The tool list follows the role of the proxy and the rights of its user;
// the server asks for each list, so that a new right works without a restart.
func TestToolsFollowTheRights(t *testing.T) {
	role, settings := "", ""
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out := map[string]string{"/api/v1/stats/overview": role, "/api/v1/cluster/settings": settings}[r.URL.Path]
		if out == "" {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(out))
	}))
	defer api.Close()
	cfg := DefaultConfig()
	cfg.Proxy.URL = api.URL
	s, err := New(cfg, "v")
	if err != nil {
		t.Fatal(err)
	}
	all := len(s.Tools())
	const isMain, none = `{"role": "main"}`, `{"editor": false, "traffic_editor": false}`
	for _, c := range []struct {
		name, role, settings string
		has, not             []string
	}{
		{"unknown role", "", "", []string{"get_cluster", "reload_instance", "set_processors"}, nil},
		{
			"standalone", `{"role": "standalone"}`, "",
			[]string{"set_processors", "update_receiver"},
			[]string{"get_cluster", "set_cluster_settings", "reload_instance"},
		},
		{
			"no right", isMain, none,
			[]string{"get_cluster", "create_capture", "set_self_metric_groups"},
			[]string{"set_processors", "set_cluster_settings", "reload_instance"},
		},
		{
			"settings editor", isMain, `{"editor": true, "traffic_editor": false}`,
			[]string{"set_processors", "set_analyzer_overrides"},
			[]string{"reload_instance", "update_receiver"},
		},
		{
			"traffic editor", isMain, `{"editor": true, "traffic_editor": true}`,
			[]string{"set_cluster_settings", "reload_instance", "update_receiver"},
			nil,
		},
		{"rights unknown", isMain, "", []string{"set_cluster_settings", "reload_instance"}, nil},
	} {
		role, settings = c.role, c.settings
		// A new client for each case: a client keeps a list for its TTL.
		ct, st := mcp.NewInMemoryTransports()
		go func() { _ = s.Serve(t.Context(), st) }()
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(t.Context(), ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := cs.ListTools(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		names := make([]string, 0, len(res.Tools))
		for _, tl := range res.Tools {
			names = append(names, tl.Name)
		}
		for _, n := range c.has {
			if !slices.Contains(names, n) {
				t.Errorf("%s: no tool %s", c.name, n)
			}
		}
		for _, n := range c.not {
			if slices.Contains(names, n) {
				t.Errorf("%s: has the tool %s", c.name, n)
			}
		}
		if c.not == nil && len(names) != all {
			t.Errorf("%s: %d tools, want %d", c.name, len(names), all)
		}
	}
	for n := range mainRights {
		if i := slices.IndexFunc(s.tools, func(t tool) bool { return t.name == n }); i < 0 || !s.tools[i].write {
			t.Errorf("mainRights has %s, which is not a write tool", n)
		}
	}
	a := access{Role: roleMain}
	if txt := instructions(a, false); !strings.Contains(txt, "cluster.settings.editors") {
		t.Errorf("instructions without a right: %s", txt)
	}
	a.Settings = true
	if txt := instructions(a, false); !strings.Contains(txt, "traffic_editors") {
		t.Errorf("instructions of a settings editor: %s", txt)
	}
}

func TestLogs(t *testing.T) {
	var b bytes.Buffer
	l, err := Logs{Level: "warn", Format: "JSON"}.Logger(&b)
	if err != nil {
		t.Fatal(err)
	}
	l.Info("hidden")
	l.Warn("shown")
	var line struct{ Msg string }
	if err := json.Unmarshal(b.Bytes(), &line); err != nil || line.Msg != "shown" {
		t.Errorf("log %q: %v", b.String(), err)
	}
	b.Reset()
	if l, err = (Logs{Level: "debug"}).Logger(&b); err != nil {
		t.Fatal(err)
	}
	l.Debug("text")
	if !strings.Contains(b.String(), "level=DEBUG msg=text") {
		t.Errorf("log %q", b.String())
	}
	for _, bad := range []Logs{{Level: "loud"}, {Format: "xml"}} {
		if _, err := bad.Logger(&b); err == nil {
			t.Errorf("%+v is accepted", bad)
		}
	}
}

func TestRuntimeGroup(t *testing.T) {
	for _, on := range []bool{false, true} {
		rec := httptest.NewRecorder()
		newMetrics("v", on).serve(rec, nil)
		if strings.Contains(rec.Body.String(), "\ngo_goroutines ") != on {
			t.Errorf("runtime %v: %s", on, rec.Body)
		}
	}
	cfg := DefaultConfig()
	cfg.Metrics.Groups = map[string]bool{"nope": true}
	if err := cfg.Validate(false); err == nil {
		t.Error("an unknown group is accepted")
	}
}

// metrics.auth has its own tokens; /healthz stays open.
func TestMetricsAuth(t *testing.T) {
	const scrape, client = "a-token-of-the-scraper", "a-token-of-the-client"
	cfg := DefaultConfig()
	cfg.Auth.Tokens = []Token{{Token: client, Role: RoleWrite}}
	get := func(path, token string) int {
		s, err := New(cfg, "v")
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+path, http.NoBody)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w.Code
	}
	if c := get("/metrics", ""); c != 200 {
		t.Errorf("without metrics.auth: %d", c)
	}
	cfg.Metrics.Auth = &MetricsAuth{Tokens: []string{scrape}}
	if err := cfg.Validate(false); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path, token string
		want        int
	}{
		{"/metrics", "", 401},
		{"/metrics", client, 401},
		{"/metrics", scrape, 200},
		{"/mcp", scrape, 401},
		{"/healthz", "", 200},
	} {
		if got := get(c.path, c.token); got != c.want {
			t.Errorf("%s with %q: %d, want %d", c.path, c.token, got, c.want)
		}
	}
	for _, bad := range [][]string{nil, {"short"}} {
		cfg.Metrics.Auth.Tokens = bad
		if err := cfg.Validate(false); err == nil {
			t.Errorf("metrics.auth.tokens %q is accepted", bad)
		}
	}
}
