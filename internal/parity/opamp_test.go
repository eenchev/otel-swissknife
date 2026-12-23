package parity

import (
	"context"
	"net/http"
	"strings"
	"sync"

	"github.com/open-telemetry/opamp-go/client"
	"github.com/open-telemetry/opamp-go/client/types"
	"github.com/open-telemetry/opamp-go/protobufs"

	"github.com/eenchev/otel-swissknife/internal/opamp"
)

// agent is an OpAMP agent like a Collector with the supervisor: it applies
// remote configs and counts restarts.
type agent struct {
	c        client.OpAMPClient
	mu       sync.Mutex
	config   string
	restarts int
	once     sync.Once
}

func (a *agent) effective(context.Context) (*protobufs.EffectiveConfig, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return &protobufs.EffectiveConfig{ConfigMap: &protobufs.AgentConfigMap{
		ConfigMap: map[string]*protobufs.AgentConfigObject{"": {Body: []byte(a.config), ContentType: "text/yaml"}},
	}}, nil
}

func (a *agent) onMessage(ctx context.Context, msg *types.MessageData) {
	if msg.RemoteConfig == nil {
		return
	}
	a.mu.Lock()
	a.config = string(msg.RemoteConfig.GetConfig().GetConfigMap()[""].GetBody())
	a.mu.Unlock()
	_ = a.c.SetRemoteConfigStatus(&protobufs.RemoteConfigStatus{
		LastRemoteConfigHash: msg.RemoteConfig.GetConfigHash(),
		Status:               protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLIED,
	})
	_ = a.c.UpdateEffectiveConfig(ctx)
}

func (a *agent) onCommand(context.Context, *protobufs.ServerToAgentCommand) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.restarts++
	return nil
}

func (a *agent) restarted() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.restarts
}

// stop ends the connection. The client can stop only one time.
func (a *agent) stop() { a.once.Do(func() { _ = a.c.Stop(context.Background()) }) }

// connect starts an agent that connects to the deployment, and connects
// again after a restart of it.
func connect(d *deployment) *agent {
	d.t.Helper()
	a := &agent{c: client.NewWebSocket(nil), config: collectorConfig("debug")}
	text := func(k, v string) *protobufs.KeyValue {
		return &protobufs.KeyValue{Key: k, Value: &protobufs.AnyValue{Value: &protobufs.AnyValue_StringValue{StringValue: v}}}
	}
	if err := a.c.SetAgentDescription(&protobufs.AgentDescription{
		IdentifyingAttributes: []*protobufs.KeyValue{text("service.name", "otelcol-contrib")},
	}); err != nil {
		d.t.Fatal(err)
	}
	if err := a.c.SetHealth(&protobufs.ComponentHealth{Healthy: true}); err != nil {
		d.t.Fatal(err)
	}
	if err := a.c.Start(context.Background(), types.StartSettings{
		OpAMPServerURL: "ws://" + d.opamp + "/v1/opamp", InstanceUid: types.InstanceUid{1, 15: 1},
		Capabilities: protobufs.AgentCapabilities_AgentCapabilities_ReportsStatus |
			protobufs.AgentCapabilities_AgentCapabilities_ReportsEffectiveConfig |
			protobufs.AgentCapabilities_AgentCapabilities_ReportsHealth |
			protobufs.AgentCapabilities_AgentCapabilities_ReportsRemoteConfig |
			protobufs.AgentCapabilities_AgentCapabilities_AcceptsRemoteConfig |
			protobufs.AgentCapabilities_AgentCapabilities_AcceptsRestartCommand,
		Callbacks: types.Callbacks{GetEffectiveConfig: a.effective, OnMessage: a.onMessage, OnCommand: a.onCommand},
	}); err != nil {
		d.t.Fatal(err)
	}
	d.t.Cleanup(a.stop)
	return a
}

// collectorConfig is a Collector config with one pipeline to exporter.
func collectorConfig(exporter string) string {
	return "receivers:\n  otlp:\n    protocols:\n      grpc: {}\nexporters:\n  " + exporter + ": {}\n" +
		"service:\n  pipelines:\n    traces:\n      receivers: [otlp]\n      exporters: [" + exporter + "]\n"
}

// opampStory: an agent connects, gets a config and a restart, and is there
// again after a restart of the process that it connects to.
func opampStory(d *deployment) any {
	a := connect(d)
	// seen waits until the agent shows as connected with exporter in its
	// effective config, and returns what the user sees of it.
	seen := func(exporter string) (id string, view m) {
		var list struct {
			Enabled bool          `json:"enabled"`
			Agents  []opamp.Agent `json:"agents"`
		}
		var one opamp.Agent
		d.wait("the agent with "+exporter, func() bool {
			d.get("/opamp/agents", &list)
			if len(list.Agents) != 1 || !list.Agents[0].Connected {
				return false
			}
			d.get("/opamp/agents/"+list.Agents[0].ID, &one)
			return len(one.EffectiveConfig) == 1 && strings.Contains(one.EffectiveConfig[0].Body, exporter)
		})
		return one.ID, m{
			"id": one.ID, "name": one.Name, "config": one.EffectiveConfig[0].Body, "remote": one.RemoteConfig,
			"accepts config": one.AcceptsRemoteConfig, "enabled": list.Enabled,
		}
	}
	id, first := seen("debug")
	put := func(config string) int {
		return d.code(http.MethodPut, "/opamp/agents/"+id+"/config", m{"config": config})
	}
	out := m{"first": first, "bad config": put("exporters: {}\n"), "config": put(collectorConfig("nop"))}
	_, out["with the config"] = seen("nop")
	out["restart"] = d.code(http.MethodPost, "/opamp/agents/"+id+"/restart", nil)
	d.wait("the restart of the agent", func() bool { return a.restarted() == 1 })
	d.restart(partAPI)
	_, out["after a restart"] = seen("nop")
	out["config after it"] = put(collectorConfig("debug"))
	_, out["last"] = seen("debug")
	for name, call := range map[string][2]string{
		"agent": {http.MethodGet, ""}, "config": {http.MethodPut, "/config"}, "restart": {http.MethodPost, "/restart"},
	} {
		out["unknown "+name] = d.value(call[0], "/opamp/agents/nope"+call[1], m{"config": collectorConfig("nop")})
	}
	// The agent goes away: it stays in the list, and takes no config.
	a.stop()
	d.wait("the end of the agent", func() bool {
		one := opamp.Agent{Connected: true}
		d.get("/opamp/agents/"+id, &one)
		return !one.Connected
	})
	out["config of a stopped agent"] = d.value(http.MethodPut, "/opamp/agents/"+id+"/config", m{"config": collectorConfig("nop")}, "connected_at", "remote_address")
	out["restart of a stopped agent"] = d.value(http.MethodPost, "/opamp/agents/"+id+"/restart", nil, "connected_at", "remote_address")
	return out
}
