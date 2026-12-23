package parity

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eenchev/otel-swissknife/internal/mcpserver"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

const mcpToken = "parity-test-token"

type bearer struct{}

func (bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+mcpToken)
	return http.DefaultTransport.RoundTrip(r)
}

// mcpClient connects a client to an MCP server for the API at url.
func mcpClient(t *testing.T, url string) *mcp.ClientSession {
	t.Helper()
	cfg := mcpserver.DefaultConfig()
	cfg.Auth.Tokens = []mcpserver.Token{{Token: mcpToken, Role: mcpserver.RoleWrite}}
	cfg.Proxy.URL = url
	if err := cfg.Validate(false); err != nil {
		t.Fatal(err)
	}
	s, err := mcpserver.New(cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(s.Handler())
	t.Cleanup(hs.Close)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "parity", Version: "1"}, nil).Connect(t.Context(),
		&mcp.StreamableClientTransport{
			Endpoint: hs.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer{}}, DisableStandaloneSSE: true,
		}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func toolNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(res.Tools))
	for _, tl := range res.Tools {
		out = append(out, tl.Name)
	}
	slices.Sort(out)
	return out
}

// clusterTools are the tools for the cluster itself. A standalone process
// does not list them.
var clusterTools = []string{
	"get_cluster", "list_instances", "get_instance", "list_command_audit", "list_partitions",
	"list_finding_snapshots", "get_cluster_settings", "get_ingestor_settings", "list_settings_changes",
	"get_analyzer_settings", "get_analyzer_overrides", "reload_instance", "set_cluster_settings",
	"set_ingestor_settings", "set_analyzer_settings", "set_analyzer_overrides",
}

// whereFields are the fields with which Main tells where it did something:
// the ingestors, the version and the revision of the settings and the event
// in the archive.
var whereFields = []string{"ingestor", "instances", "version", "revision", "event_id"}

// timeFields come and go with the clock: history_from is there when a minute
// ended since the start of the deployment.
var timeFields = []string{"history_from"}

// aiAgent is an MCP client and what it learned.
type aiAgent struct {
	d    *deployment
	cs   *mcp.ClientSession
	out  m
	last map[string]any // the last answer
}

// use calls a tool, and keeps the fields of the answer or the text of the
// error. note tells two calls of one tool apart.
func (a *aiAgent) use(tool, note string, args m) {
	a.d.t.Helper()
	ans, err := a.cs.CallTool(a.d.t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		a.d.t.Fatalf("%s: %v", tool, err)
	}
	a.last, _ = ans.StructuredContent.(map[string]any)
	text := ""
	if len(ans.Content) > 0 {
		if tc, ok := ans.Content[0].(*mcp.TextContent); ok {
			text = tc.Text
		}
	}
	key := strings.TrimSpace(tool + " " + note)
	switch {
	case ans.IsError:
		// Main also tells where the error comes from.
		a.out[key] = "error: " + strings.TrimSuffix(text, " (ingestor ing-1)")
	case a.last == nil:
		a.out[key] = "text"
	default:
		names := slices.Sorted(maps.Keys(a.last))
		a.out[key] = strings.Join(slices.DeleteFunc(names, func(f string) bool {
			return slices.Contains(whereFields, f) || slices.Contains(timeFields, f)
		}), " ")
	}
}

// mcpStory: an agent has the same tools, each tool answers in the same way,
// and the instructions fit the role.
func mcpStory(d *deployment) any {
	d.send(traces(1, "GET /pay", testutil.Str("user.email", "jane@example.com")))
	d.captured("GET /pay")
	var stats struct {
		Items int `json:"items"`
	}
	d.wait("the statistics", func() bool { d.get("/stats/traces", &stats); return stats.Items == 1 })
	a := &aiAgent{d: d, cs: mcpClient(d.t, d.api), out: m{}}
	a.reads()
	a.writes()
	names := toolNames(d.t, a.cs)
	inCluster := 0
	names = slices.DeleteFunc(names, func(n string) bool {
		if slices.Contains(clusterTools, n) {
			inCluster++
			return true
		}
		return false
	})
	for _, n := range names {
		used := func(k string) bool { return k == n || strings.HasPrefix(k, n+" ") }
		if !slices.ContainsFunc(slices.Collect(maps.Keys(a.out)), used) {
			d.t.Errorf("no scenario uses the tool %s: add it to mcpStory", n)
		}
	}
	var ov struct {
		Role string `json:"role"`
	}
	d.get("/stats/overview", &ov)
	if want := map[string]int{"main": len(clusterTools)}[ov.Role]; inCluster != want {
		d.t.Errorf("role %s: %d cluster tools, want %d", ov.Role, inCluster, want)
	}
	text := a.cs.InitializeResult().Instructions
	return m{"tools": names, "answers": a.out, "instructions fit": strings.Contains(text, "list_instances") == (ov.Role == "main")}
}

func (a *aiAgent) reads() {
	for _, tool := range []string{
		"get_api_schema", "get_overview", "list_receivers", "list_destinations", "list_captures", "get_storage",
		"get_profile_functions", "get_profile_flame", "get_cardinality", "get_checks", "get_pipeline_draft", "get_sampling",
		"get_clock_skew", "get_pipeline_map", "get_duplicates", "get_arrow_sizes", "list_opamp_agents", "get_opamp_client",
		"get_pii_findings",
		"get_limits", "get_processors", "get_settings", "get_config_file", "get_config_file_redacted",
		"get_collector_config", "list_replays", "list_loads", "list_collector_targets", "get_contract_registry",
		"list_compose_templates", "list_compose_results", "get_live_config", "get_self_metric_groups",
		"get_self_telemetry", "get_readiness", "get_health",
	} {
		a.use(tool, "", nil)
	}
	for _, tool := range []string{
		"get_signal_stats", "get_stats_history", "get_attribute_stats", "list_requests", "get_signal_meta", "get_compose_template",
	} {
		a.use(tool, "", m{"signal": "traces"})
	}
	for _, tool := range []string{"get_capture_items", "get_capture_rows", "get_capture_groups", "get_capture_bundle"} {
		a.use(tool, "", m{"id": "all"})
		a.use(tool, "unknown", m{"id": "none"})
	}
	it := a.d.captured("GET /pay")
	a.use("get_capture_item", "", m{"id": "all", "seq": it.Seq})
	a.use("get_trace", "", m{"traceId": it.TraceID})
	a.use("get_destination_batches", "", m{"name": "backend"})
	a.use("test_destination", "", m{"name": "backend"})
	a.use("simulate_tail_sampling", "", m{"policies": `[{"name": "all", "type": "always_sample"}]`, "capture": "all"})
	a.use("simulate_pipeline", "", m{"capture": "all"})
	a.use("preview_span_metrics", "", m{"capture": "all"})
	a.use("lint_collector_config", "", m{"config": "receivers: {otlp: {}}"})
	a.use("lint_ottl", "", m{"type": "transform", "signal": "traces", "exprs": []string{"set("}})
	a.use("preview_processors", "", m{"body": m{"signal": "traces", "capture": "all", "processors": []m{}}})
	a.use("diff_captures", "", m{"a": m{"capture": "all"}, "b": m{"capture": "all"}})
	a.use("check_contract", "", m{"contract": "version: 1\nname: any\nrules:\n  - {name: service, signal: traces, require: [resource.service.name]}", "capture": "all"})
	a.use("get_cardinality_metric", "", m{"name": "none"})
	a.use("compose_from_capture", "", m{"capture": "all", "all": true})
	a.use("get_opamp_agent", "", m{"id": "none"})
	a.use("get_load", "unknown", m{"id": "none"})
	a.use("get_replay", "unknown", m{"id": "none"})
}

func (a *aiAgent) writes() {
	a.captures()
	a.pipeline()
	a.runs()
	a.ownSettings()
	for _, tool := range []string{
		"reset_clock_skew", "reset_pipeline_map", "reset_duplicates", "reset_arrow_sizes", "reset_pii",
		"delete_stats_history", "reset_cardinality", "reset_checks",
	} {
		a.use(tool, "", nil)
	}
	a.use("reset_stats", "", m{"signal": "traces"})
	a.use("reset_requests", "", m{"signal": "traces"})
	a.use("save_config", "", nil)
	a.use("reload_config", "", nil)
}

func (a *aiAgent) captures() {
	a.use("get_capture_bundle", "to import", m{"id": "all"})
	a.use("import_capture_bundle", "", m{"body": a.last})
	spec := m{"id": "mine", "name": "mine", "signal": "traces"}
	a.use("create_capture", "", m{"body": spec})
	a.use("create_capture", "again", m{"body": spec})
	spec["name"] = "renamed"
	a.use("update_capture", "", m{"id": "mine", "body": spec})
	a.use("capture_action", "", m{"id": "mine", "action": "pause"})
	a.use("delete_capture", "", m{"id": "mine"})
}

func (a *aiAgent) pipeline() {
	const ing = "ing-1"
	hole := m{"name": "hole", "type": "blackhole"}
	a.use("add_blackhole", "", m{"instance": ing, "body": hole})
	a.d.wait("the black hole", func() bool { _, ok := a.d.destinations()["hole"]; return ok })
	a.use("destination_action", "", m{"instance": ing, "name": "hole", "action": "disable"})
	a.use("update_destination", "", m{"instance": ing, "name": "hole", "body": hole})
	a.use("delete_destination", "", m{"instance": ing, "name": "hole"})
	a.use("update_receiver", "wrong", m{"instance": ing, "kind": "smoke", "body": m{}})
	a.use("receiver_action", "", m{"instance": ing, "kind": "http", "action": "enable"})
	a.use("set_processors", "", m{"body": m{"processors": []m{}}})
	a.use("set_processors", "wrong", m{"body": m{"processors": []m{{"name": "x", "type": "smoke"}}}})
	a.use("set_sampling", "", m{"body": m{"head": m{"sampling_percentage": 100}}})
	a.use("set_limits", "", m{"body": m{"max_metric_labels": 27}})
	a.use("set_clock_skew_settings", "", m{"body": m{"future_tolerance": "1s"}})
	a.use("set_duplicate_settings", "", m{"body": m{"window": "5m"}})
	a.use("redact_pii", "", m{"signal": "traces", "where": "span", "key": "user.email", "kind": "email"})
	a.use("set_opamp_remote_config", "", m{"id": "none", "config": "receivers: {}"})
	a.use("restart_opamp_agent", "", m{"id": "none"})
}

func (a *aiAgent) runs() {
	const ing = "ing-1"
	req := m{"signal": "traces", "otlp": `{"resourceSpans": []}`, "route": "direct", "target": m{"destination": "backend"}}
	a.use("get_compose_template", "to send", m{"signal": "traces"})
	if t, ok := a.last["otlp"]; ok {
		req["otlp"] = t
	}
	a.use("send_otlp", "", m{"body": req})
	a.use("start_replay", "", m{"instance": ing, "capture": "all", "destination": "backend", "loops": 0, "rate": 5})
	a.run("get_replay", "stop_replay")
	a.use("compare_destinations", "", m{"instance": ing, "capture": "all", "destinations": []string{"backend", "none"}})
	req["rate"], req["duration_s"] = 1, 5
	a.use("start_load", "", m{"instance": ing, "body": req})
	a.run("get_load", "stop_load")
}

// run stops the run that started now, and reads it.
func (a *aiAgent) run(get, stop string) {
	id, _ := a.last["id"].(string)
	one := m{"instance": "ing-1", "id": id}
	a.use(stop, "", one)
	// The stop does not wait: its answer has "finished" only when the run
	// ended in time. The next answer always has it.
	a.out[stop] = strings.Replace(a.out[stop].(string), "finished ", "", 1)
	a.d.wait("the run", func() bool { a.use(get, "", one); return a.last["finished"] != nil })
}

func (a *aiAgent) ownSettings() {
	a.use("update_settings", "", m{"body": m{}})
	a.use("set_self_metric_groups", "", m{"groups": m{"pii": false}})
	a.use("set_self_metric_groups", "wrong", m{"groups": m{"smoke": false}})
	a.use("set_self_telemetry", "", m{"log_level": "warn"})
	a.use("set_config_autosave", "", m{"enabled": false})
}
