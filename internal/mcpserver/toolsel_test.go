package mcpserver

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Every tool has an area group, and no group name is also a tool name.
func TestToolGroups(t *testing.T) {
	names := map[string]bool{}
	for _, tl := range allTools() {
		names[tl.name] = true
	}
	for _, tl := range allTools() {
		if area(tl) == "" {
			t.Errorf("%s: path %s has no area group", tl.name, tl.path)
		}
		for _, g := range groupsOf(tl) {
			if names[g] {
				t.Errorf("group %s is also a tool name", g)
			}
		}
	}
}

func names(tools []tool) []string {
	out := make([]string, len(tools))
	for i, t := range tools {
		out[i] = t.name
	}
	return out
}

func TestSelectTools(t *testing.T) {
	all := allTools()
	got, err := selectTools(all, Tools{}, false)
	if err != nil || len(got) != len(all) {
		t.Fatalf("no lists: %v %d", err, len(got))
	}
	got, err = selectTools(all, Tools{Allow: []string{"capture", "get_overview"}, Deny: []string{"destructive"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	n := names(got)
	if !slices.Contains(n, "get_overview") || !slices.Contains(n, "create_capture") ||
		slices.Contains(n, "delete_capture") || slices.Contains(n, "list_destinations") {
		t.Errorf("capture without destructive: %v", n)
	}
	got, err = selectTools(all, Tools{Deny: []string{"send_otlp"}}, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range got {
		if tl.write || tl.name == "send_otlp" {
			t.Errorf("read-only keeps %s", tl.name)
		}
	}
	bad := map[string]Tools{
		"unknown allow": {Allow: []string{"nope"}},
		"unknown deny":  {Deny: []string{"nope"}},
		"nothing left":  {Allow: []string{"opamp"}, Deny: []string{"opamp"}},
	}
	for name, sel := range bad {
		if _, err := selectTools(all, sel, false); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := selectTools(all, Tools{Allow: []string{"write"}}, true); err == nil {
		t.Error("allow write with read_only keeps a tool")
	}
}

func TestToolListAndValidate(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Tools = Tools{Allow: []string{"opamp"}}
	lines, err := ToolList(cfg)
	if err != nil || len(lines) != 5 || !strings.HasPrefix(lines[0], "list_opamp_agents opamp,read") {
		t.Errorf("list: %v %q", err, lines)
	}
	cfg.Tools.Deny = []string{"bogus"}
	if _, err := ToolList(cfg); err == nil {
		t.Error("list with an unknown entry")
	}
	if err := cfg.Validate(true); err == nil {
		t.Error("validate with an unknown entry")
	}
	if got := SplitList(" a, ,b,"); !slices.Equal(got, []string{"a", "b"}) || SplitList("") != nil {
		t.Errorf("split: %q", got)
	}
}

// A client sees only the chosen tools, and the instructions say read-only
// when no write tool is left.
func TestServerChosenTools(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Tools = Tools{Allow: []string{"capture"}, Deny: []string{"write"}}
	s, err := New(cfg, "v")
	if err != nil {
		t.Fatal(err)
	}
	ct, st := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = s.Serve(ctx, st) }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tools) != len(s.Tools()) || len(res.Tools) != 12 {
		t.Errorf("tools: %d, want 12", len(res.Tools))
	}
	if !strings.Contains(cs.InitializeResult().Instructions, "read-only") {
		t.Error("instructions do not say read-only")
	}
	cfg.Tools = Tools{Deny: []string{"bogus"}}
	if _, err := New(cfg, "v"); err == nil {
		t.Error("New with an unknown entry")
	}
}
