package mcpserver

import (
	"fmt"
	"slices"
	"strings"
)

// Tools chooses the tools that the server has. Each entry is a tool name or
// a group name (see groupsOf).
type Tools struct {
	// Allow keeps only these tools. Empty: all tools.
	Allow []string `yaml:"allow"`
	// Deny removes these tools, after Allow.
	Deny []string `yaml:"deny"`
}

// Trait groups: from the kind of the tool.
const (
	groupRead        = "read"
	groupWrite       = "write"
	groupDestructive = "destructive"
	groupNetwork     = "network"
	groupConfig      = "config"
)

// areaGroups give the area groups, each with the first segments of the
// API paths of its tools.
var areaGroups = map[string][]string{
	"stats":      {"stats", "requests", "meta", "readyz", "health"},
	"capture":    {"captures", "traces", "profiles", "storage"},
	"pipeline":   {"receivers", "destinations", "map", "ingest"},
	"analysis":   {"cardinality", "checks", "contracts", "clockskew", "duplicates", "arrow", "pii"},
	"processing": {"processors", "sampling", "limits", "pipeline"},
	groupConfig:  {groupConfig, "settings", "self-metrics", "self-telemetry", "collector-config", "lint", "openapi.json"},
	"send":       {"compose", "replays", "loads", "compare"},
	"opamp":      {"opamp"},
	"cluster":    {"cluster"},
}

// area gives the area group of a tool, or "" when its path has none.
func area(t tool) string {
	seg, _, _ := strings.Cut(strings.TrimPrefix(t.path, "/"), "/")
	for g, segs := range areaGroups {
		if slices.Contains(segs, seg) {
			return g
		}
	}
	return ""
}

// groupsOf gives the groups of a tool: its area, and read or write,
// destructive and network.
func groupsOf(t tool) []string {
	out := []string{area(t), groupRead}
	if t.write {
		out[1] = groupWrite
	}
	if t.destructive {
		out = append(out, groupDestructive)
	}
	if t.network {
		out = append(out, groupNetwork)
	}
	return out
}

// matches is true when an entry names the tool or one of its groups.
func matches(t tool, entries []string) bool {
	return slices.Contains(entries, t.name) || slices.ContainsFunc(groupsOf(t), func(g string) bool {
		return slices.Contains(entries, g)
	})
}

// known is true when an entry is a tool name or a group name.
func known(all []tool, entry string) bool {
	for _, t := range all {
		if t.name == entry || slices.Contains(groupsOf(t), entry) {
			return true
		}
	}
	return false
}

// selectTools gives the tools that Allow, Deny and readOnly keep, in the
// order of all. An unknown entry, or no tool at the end, is an error.
func selectTools(all []tool, sel Tools, readOnly bool) ([]tool, error) {
	for _, e := range slices.Concat(sel.Allow, sel.Deny) {
		if !known(all, e) {
			return nil, fmt.Errorf("tools: %q is not a tool or a group (see --list-tools)", e)
		}
	}
	deny := sel.Deny
	if readOnly {
		deny = append(slices.Clone(deny), groupWrite)
	}
	var out []tool
	for _, t := range all {
		if (len(sel.Allow) == 0 || matches(t, sel.Allow)) && !matches(t, deny) {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("tools: allow %v and deny %v keep no tool", sel.Allow, deny)
	}
	return out, nil
}

// ToolList gives one line for each tool that cfg keeps: its name and its
// groups.
func ToolList(cfg Config) ([]string, error) {
	tools, err := selectTools(allTools(), cfg.Tools, cfg.ReadOnly)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(tools))
	for i, t := range tools {
		out[i] = t.name + " " + strings.Join(groupsOf(t), ",")
	}
	return out, nil
}

// SplitList splits a comma-separated list of a flag or an environment
// variable. Empty entries are removed.
func SplitList(s string) []string {
	var out []string
	for e := range strings.SplitSeq(s, ",") {
		if e = strings.TrimSpace(e); e != "" {
			out = append(out, e)
		}
	}
	return out
}
