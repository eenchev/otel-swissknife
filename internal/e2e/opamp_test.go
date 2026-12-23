package e2e

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/open-telemetry/opamp-go/client"
	"github.com/open-telemetry/opamp-go/client/types"
	"github.com/open-telemetry/opamp-go/protobufs"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/mcpserver"
	"github.com/eenchev/otel-swissknife/internal/opamp"
)

// collector is an OpAMP agent like a Collector with the supervisor: it
// applies remote configs and counts restarts.
type collector struct {
	c        client.OpAMPClient
	mu       sync.Mutex
	config   string
	restarts int
}

func (o *collector) effective(context.Context) (*protobufs.EffectiveConfig, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return &protobufs.EffectiveConfig{ConfigMap: &protobufs.AgentConfigMap{ConfigMap: map[string]*protobufs.AgentConfigObject{
		"": {Body: []byte(o.config), ContentType: "text/yaml"},
	}}}, nil
}

func (o *collector) onMessage(ctx context.Context, m *types.MessageData) {
	if m.RemoteConfig == nil {
		return
	}
	o.mu.Lock()
	o.config = string(m.RemoteConfig.GetConfig().GetConfigMap()[""].GetBody())
	o.mu.Unlock()
	_ = o.c.SetRemoteConfigStatus(&protobufs.RemoteConfigStatus{
		LastRemoteConfigHash: m.RemoteConfig.GetConfigHash(),
		Status:               protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLIED,
	})
	_ = o.c.UpdateEffectiveConfig(ctx)
}

func (o *collector) restarted() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.restarts
}

func kv(k, v string) *protobufs.KeyValue {
	return &protobufs.KeyValue{Key: k, Value: &protobufs.AnyValue{Value: &protobufs.AnyValue_StringValue{StringValue: v}}}
}

func startCollector(t *testing.T, url string) *collector {
	t.Helper()
	o := &collector{c: client.NewWebSocket(nil), config: "exporters:\n  debug: {}\n"}
	err := o.c.SetAgentDescription(&protobufs.AgentDescription{
		IdentifyingAttributes:    []*protobufs.KeyValue{kv("service.name", "otelcol-contrib"), kv("service.version", "0.140.0")},
		NonIdentifyingAttributes: []*protobufs.KeyValue{kv("host.name", "e2e-host"), kv("os.type", "linux")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := o.c.SetHealth(&protobufs.ComponentHealth{Healthy: true, Status: "StatusOK"}); err != nil {
		t.Fatal(err)
	}
	err = o.c.Start(context.Background(), types.StartSettings{
		OpAMPServerURL: url, Header: http.Header{"Authorization": {"Bearer agent-token"}},
		InstanceUid: types.InstanceUid{0x01, 0x93, 15: 0x42},
		Capabilities: protobufs.AgentCapabilities_AgentCapabilities_ReportsStatus |
			protobufs.AgentCapabilities_AgentCapabilities_ReportsEffectiveConfig |
			protobufs.AgentCapabilities_AgentCapabilities_ReportsHealth |
			protobufs.AgentCapabilities_AgentCapabilities_ReportsRemoteConfig |
			protobufs.AgentCapabilities_AgentCapabilities_AcceptsRemoteConfig |
			protobufs.AgentCapabilities_AgentCapabilities_AcceptsRestartCommand,
		Callbacks: types.Callbacks{
			GetEffectiveConfig: o.effective, OnMessage: o.onMessage,
			OnCommand: func(context.Context, *protobufs.ServerToAgentCommand) error {
				o.mu.Lock()
				o.restarts++
				o.mu.Unlock()
				return nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = o.c.Stop(context.Background()) })
	return o
}

func getAgent(t *testing.T, url string) opamp.Agent {
	t.Helper()
	var a opamp.Agent
	getJSON(t, url, &a)
	return a
}

// pipe is a valid Collector config with one traces pipeline from the otlp
// receiver to the exporter exp.
func pipe(exp string) string {
	return "receivers:\n  otlp:\n    protocols:\n      grpc: {}\nexporters:\n  " + exp + ": {}\n" +
		"service:\n  pipelines:\n    traces:\n      receivers: [otlp]\n      exporters: [" + exp + "]\n"
}

// remoteEnv sends a config with env refs while the proxy has the same
// variables set: the agent gets the refs as they are, for its own env.
func remoteEnv(t *testing.T, base, id string, col *collector) {
	t.Helper()
	t.Setenv("BACKEND", "proxy-value.invalid:4317")
	t.Setenv("TOKEN", "proxy-secret")
	cfg := strings.Replace(pipe("otlp"), "  otlp: {}\n",
		"  otlp:\n    endpoint: ${env:BACKEND}\n    headers: { authorization: \"Bearer ${TOKEN}\" }\n", 1)
	if code, body := putJSON(t, base+"/"+id+"/config", map[string]string{"config": cfg}); code != http.StatusOK {
		t.Fatalf("PUT a config with env refs: %d %s", code, body)
	}
	eventually(t, "the agent gets the env refs", func() bool {
		col.mu.Lock()
		defer col.mu.Unlock()
		return col.config == cfg
	})
	if a := getAgent(t, base+"/"+id); a.RemoteConfig != cfg {
		t.Errorf("stored remote config: %q", a.RemoteConfig)
	}
}

// A Collector connects over OpAMP; the API and MCP show it, send it a
// remote config and restart it.
func TestOpAMP(t *testing.T) {
	srv := opamp.New(opamp.Settings{Tokens: []string{"agent-token"}})
	if err := srv.Start("127.0.0.1:0", nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Stop(context.Background()) })
	proxy := startWith(t, "async", func(s *api.Server) { s.OpAMP = srv })
	col := startCollector(t, "ws://"+srv.Addr()+"/v1/opamp")
	base := proxy.api.URL + "/api/v1/opamp/agents"
	const id = "01930000-0000-0000-0000-000000000042"

	var list struct {
		Enabled bool          `json:"enabled"`
		Agents  []opamp.Agent `json:"agents"`
	}
	eventually(t, "the agent is listed", func() bool {
		getJSON(t, base, &list)
		return len(list.Agents) == 1 && list.Agents[0].Health != nil
	})
	if a := list.Agents[0]; !list.Enabled || a.ID != id || a.Name != "otelcol-contrib" || a.Host != "e2e-host" ||
		!a.Connected || !a.AcceptsRemoteConfig {
		t.Errorf("list: %+v", list)
	}
	eventually(t, "the effective config", func() bool {
		a := getAgent(t, base+"/"+id)
		return len(a.EffectiveConfig) == 1 && strings.Contains(a.EffectiveConfig[0].Body, "debug")
	})

	// A config with lint errors does not leave the proxy.
	code, body := putJSON(t, base+"/"+id+"/config", map[string]string{"config": "exporters:\n  nop: {}\n"})
	if code != http.StatusUnprocessableEntity || !strings.Contains(string(body), "no service section") {
		t.Fatalf("PUT a bad config: %d %s", code, body)
	}
	code, body = putJSON(t, base+"/"+id+"/config", map[string]string{"config": pipe("nop")})
	if code != http.StatusOK {
		t.Fatalf("PUT config: %d %s", code, body)
	}
	eventually(t, "the agent applies the remote config", func() bool {
		a := getAgent(t, base+"/"+id)
		st := a.RemoteConfigStatus
		return st != nil && st.Current && st.Status == "applied" && strings.Contains(a.EffectiveConfig[0].Body, "nop")
	})
	remoteEnv(t, base, id, col)
	if code, body := postJSON(t, base+"/"+id+"/restart", nil); code != http.StatusOK {
		t.Fatalf("restart: %d %s", code, body)
	}
	eventually(t, "the agent restarts", func() bool { return col.restarted() == 1 })
	if code, _ := postJSON(t, base+"/nope/restart", nil); code != http.StatusNotFound {
		t.Errorf("restart of an unknown agent: %d", code)
	}
	if code, _ := putJSON(t, base+"/"+id+"/config", map[string]int{"config": 1}); code != http.StatusBadRequest {
		t.Errorf("bad body: %d", code)
	}

	res, err := http.Get(proxy.api.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	m, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if !strings.Contains(string(m), `otel_swissknife_opamp_agents{state="connected"} 1`) {
		t.Errorf("metrics: no connected agent")
	}

	hs, _ := mcpServer(t, func(c *mcpserver.Config) { c.Proxy.URL = proxy.api.URL })
	cs := mcpSession(t, hs.URL)
	if text, isErr := callText(t, cs, "list_opamp_agents", nil); isErr || !strings.Contains(text, id) {
		t.Errorf("list_opamp_agents: %v %s", isErr, text)
	}
	if text, isErr := callText(t, cs, "get_opamp_agent", map[string]any{"id": id}); isErr ||
		!strings.Contains(text, "${env:BACKEND}") || strings.Contains(text, "proxy-secret") {
		t.Errorf("get_opamp_agent: %v %s", isErr, text)
	}
	if text, isErr := callText(t, cs, "set_opamp_remote_config",
		map[string]any{"id": id, "config": "exporters:\n  otlp: {}\n"}); !isErr || !strings.Contains(text, "lint") {
		t.Errorf("set_opamp_remote_config with lint errors: %v %s", isErr, text)
	}
	if _, isErr := callText(t, cs, "set_opamp_remote_config",
		map[string]any{"id": id, "config": pipe("debug")}); isErr {
		t.Error("set_opamp_remote_config")
	}
	eventually(t, "the MCP config arrives", func() bool {
		col.mu.Lock()
		defer col.mu.Unlock()
		return strings.Contains(col.config, "[debug]")
	})
	if _, isErr := callText(t, cs, "restart_opamp_agent", map[string]any{"id": id}); isErr {
		t.Error("restart_opamp_agent")
	}
	eventually(t, "the second restart", func() bool { return col.restarted() == 2 })
}

// Without opamp.server.listen the list says so and the agent routes are 404.
func TestOpAMPOff(t *testing.T) {
	proxy := start(t, "async")
	base := proxy.api.URL + "/api/v1/opamp/agents"
	var list struct {
		Enabled bool          `json:"enabled"`
		Agents  []opamp.Agent `json:"agents"`
	}
	getJSON(t, base, &list)
	if list.Enabled || list.Agents == nil || len(list.Agents) != 0 {
		t.Errorf("list: %+v", list)
	}
	for _, c := range []func() int{
		func() int { c, _ := postJSON(t, base+"/x/restart", nil); return c },
		func() int { c, _ := putJSON(t, base+"/x/config", map[string]string{"config": ""}); return c },
		func() int { c, _ := sendJSON(t, http.MethodGet, base+"/x", nil); return c },
	} {
		if code := c(); code != http.StatusNotFound {
			t.Errorf("code %d", code)
		}
	}
}
