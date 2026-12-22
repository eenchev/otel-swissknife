package mcpserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A client gets the instructions for the role that the proxy has when it
// connects, and it can connect when the proxy does not answer.
func TestInstructionsForTheRole(t *testing.T) {
	answer := ""
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if answer == "" {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(answer))
	}))
	defer api.Close()
	cfg := DefaultConfig()
	cfg.Proxy.URL, cfg.ReadOnly = api.URL, true
	s, err := New(cfg, "v")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ answer, role string }{
		{`{"role": "main"}`, "main"}, {`{"role": "standalone"}`, "standalone"}, {"", ""},
	} {
		answer = c.answer
		ct, st := mcp.NewInMemoryTransports()
		go func() { _ = s.Serve(t.Context(), st) }()
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(t.Context(), ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := cs.InitializeResult().Instructions; got != instructions(access{Role: c.role, Settings: true, Traffic: true}, true) {
			t.Errorf("role %q: %s", c.role, got)
		}
		_ = cs.Close()
	}
	if s := instructions(access{Role: "standalone"}, false); strings.Contains(s, "Main") || strings.Contains(s, "instance") {
		t.Errorf("standalone: %s", s)
	}
}
