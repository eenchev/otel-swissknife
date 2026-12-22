package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/open-telemetry/opamp-go/client"
	"github.com/open-telemetry/opamp-go/client/types"
	"github.com/open-telemetry/opamp-go/protobufs"
)

// collectorConfig is the made-up effective config of the Collector agents.
const collectorConfig = `receivers:
  otlp:
    protocols:
      grpc: { endpoint: 0.0.0.0:4317 }
      http: { endpoint: 0.0.0.0:4318 }
processors:
  batch: {}
  memory_limiter: { check_interval: 1s, limit_percentage: 80 }
exporters:
  otlp:
    endpoint: swissknife:4317
    tls: { insecure: true }
extensions:
  opamp:
    server:
      ws: { endpoint: ws://swissknife:4320/v1/opamp }
service:
  extensions: [opamp]
  pipelines:
    traces:
      receivers: [otlp]
      processors: [memory_limiter, batch]
      exporters: [otlp]
`

const (
	reports = protobufs.AgentCapabilities_AgentCapabilities_ReportsStatus |
		protobufs.AgentCapabilities_AgentCapabilities_ReportsEffectiveConfig |
		protobufs.AgentCapabilities_AgentCapabilities_ReportsHealth
	allCaps = reports |
		protobufs.AgentCapabilities_AgentCapabilities_AcceptsRemoteConfig |
		protobufs.AgentCapabilities_AgentCapabilities_ReportsRemoteConfig |
		protobufs.AgentCapabilities_AgentCapabilities_AcceptsRestartCommand
)

// agentSpec is one made-up agent.
type agentSpec struct {
	uid       byte
	name, ver string
	host      string
	http      bool // plain HTTP, else WebSocket
	caps      protobufs.AgentCapabilities
	health    *protobufs.ComponentHealth
	config    string
	failCfg   bool          // a remote config fails
	stopAfter time.Duration // the agent goes offline after this time
	extra     []*protobufs.KeyValue
}

func kv(k, v string) *protobufs.KeyValue {
	return &protobufs.KeyValue{Key: k, Value: &protobufs.AnyValue{Value: &protobufs.AnyValue_StringValue{StringValue: v}}}
}

func comp(ok bool, status, lastErr string) *protobufs.ComponentHealth {
	now := time.Now()
	return &protobufs.ComponentHealth{
		Healthy: ok, Status: status, LastError: lastErr,
		StartTimeUnixNano: nanos(now.Add(-3 * time.Hour)), StatusTimeUnixNano: nanos(now),
	}
}

// specs are the agents of the demo: a healthy gateway, a node agent with a
// failing exporter, an agent on plain HTTP, an SDK and an agent that goes
// offline.
func specs() []agentSpec {
	gateway := comp(true, "StatusOK", "")
	ok := func() *protobufs.ComponentHealth { return comp(true, "StatusOK", "") }
	gateway.ComponentHealthMap = map[string]*protobufs.ComponentHealth{
		"pipeline:traces": {
			Healthy: true, Status: "StatusOK",
			ComponentHealthMap: map[string]*protobufs.ComponentHealth{
				"receiver:otlp": ok(), "processor:batch": ok(), "exporter:otlp": ok(),
			},
		},
		"extension:opamp": ok(),
	}
	const vendorErr = "Post \"https://otlp.vendor.example/v1/metrics\": 503 Service Unavailable"
	node := comp(false, "StatusRecoverableError", "exporter:otlphttp/vendor: 503 Service Unavailable")
	node.ComponentHealthMap = map[string]*protobufs.ComponentHealth{
		"pipeline:metrics": {
			Healthy: false, Status: "StatusRecoverableError",
			ComponentHealthMap: map[string]*protobufs.ComponentHealth{
				"receiver:prometheus":      ok(),
				"exporter:otlphttp/vendor": comp(false, "StatusRecoverableError", vendorErr),
			},
		},
	}
	return []agentSpec{
		{
			uid: 1, name: "otelcol-contrib", ver: "0.142.0", host: "gateway-7d9f8-xk2lp",
			caps: allCaps, health: gateway, config: collectorConfig,
		},
		{
			uid: 2, name: "otelcol-contrib", ver: "0.141.0", host: "node-agent-ip-10-0-3-17",
			caps: allCaps, health: node, config: strings.ReplaceAll(collectorConfig, "traces", "metrics"), failCfg: true,
		},
		{
			uid: 3, name: "otelcol", ver: "0.140.1", host: "edge-laptop", http: true,
			caps: reports, health: ok(), config: collectorConfig,
		},
		{
			// The checkout service of demo/src/seed.ts, a Go program.
			uid: 4, name: "checkout", ver: "1.9.0", host: "checkout-7d9f8b6c5-x2x7q",
			caps:  protobufs.AgentCapabilities_AgentCapabilities_ReportsStatus,
			extra: []*protobufs.KeyValue{kv("telemetry.sdk.language", "go"), kv("telemetry.sdk.name", "opentelemetry")},
		},
		{
			uid: 5, name: "otelcol-contrib", ver: "0.139.0", host: "old-gateway",
			caps: allCaps, health: ok(), config: collectorConfig, stopAfter: 3 * time.Second,
		},
	}
}

// agent is one running fake agent.
type agent struct {
	spec   agentSpec
	c      client.OpAMPClient
	mu     sync.Mutex
	config string
	once   sync.Once
}

type agents struct{ list []*agent }

// startAgents connects the agents of specs to the OpAMP server at url
// (ws://...). The plain HTTP agent uses http://... on the same path.
func startAgents(ctx context.Context, url string) (*agents, error) {
	all := &agents{}
	for _, s := range specs() {
		a, err := startAgent(ctx, url, s)
		if err != nil {
			all.stop(ctx)
			return nil, err
		}
		all.list = append(all.list, a)
	}
	return all, nil
}

func (all *agents) stop(ctx context.Context) {
	for _, a := range all.list {
		a.close(ctx)
	}
}

func (a *agent) close(ctx context.Context) { a.once.Do(func() { _ = a.c.Stop(ctx) }) }

type quiet struct{}

func (quiet) Debugf(context.Context, string, ...any) {}

func (quiet) Errorf(_ context.Context, f string, v ...any) { log.Printf("opamp: "+f, v...) }

func startAgent(ctx context.Context, url string, s agentSpec) (*agent, error) {
	a := &agent{spec: s, config: s.config}
	if s.http {
		hc := client.NewHTTP(quiet{})
		hc.SetPollingInterval(5 * time.Second)
		a.c = hc
		url = strings.Replace(strings.Replace(url, "wss://", "https://", 1), "ws://", "http://", 1)
	} else {
		a.c = client.NewWebSocket(quiet{})
	}
	uid := types.InstanceUid{0x01, 0x93, 0x5f, 0x2a, 0x7c, 0x10, 0x7d, 0x40, 0x9a, 0x1e, 0, 0, 0, 0, 0x42, s.uid}
	desc := &protobufs.AgentDescription{
		IdentifyingAttributes: []*protobufs.KeyValue{
			kv("service.name", s.name), kv("service.version", s.ver), kv("service.instance.id", hex.EncodeToString(uid[:])),
		},
		NonIdentifyingAttributes: append([]*protobufs.KeyValue{
			kv("host.name", s.host), kv("os.type", "linux"), kv("host.arch", "amd64"),
		}, s.extra...),
	}
	if err := a.c.SetAgentDescription(desc); err != nil {
		return nil, err
	}
	if err := a.c.SetCapabilities(&s.caps); err != nil {
		return nil, err
	}
	if s.health != nil {
		if err := a.c.SetHealth(s.health); err != nil {
			return nil, err
		}
	}
	st := types.StartSettings{
		OpAMPServerURL: url, InstanceUid: uid,
		Callbacks: types.Callbacks{
			GetEffectiveConfig: a.effectiveConfig,
			OnMessage:          a.onMessage,
			OnCommand:          func(context.Context, *protobufs.ServerToAgentCommand) error { return nil },
		},
	}
	if err := a.c.Start(ctx, st); err != nil {
		return nil, fmt.Errorf("agent %s: %w", s.host, err)
	}
	if s.stopAfter > 0 {
		time.AfterFunc(s.stopAfter, func() { a.close(context.WithoutCancel(ctx)) })
	}
	return a, nil
}

func (a *agent) effectiveConfig(context.Context) (*protobufs.EffectiveConfig, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.config == "" {
		return &protobufs.EffectiveConfig{}, nil
	}
	files := map[string]*protobufs.AgentConfigObject{"": {Body: []byte(a.config), ContentType: "text/yaml"}}
	return &protobufs.EffectiveConfig{ConfigMap: &protobufs.AgentConfigMap{ConfigMap: files}}, nil
}

// onMessage applies a remote config: it fails on the agent with failCfg.
func (a *agent) onMessage(ctx context.Context, m *types.MessageData) {
	if m.RemoteConfig == nil {
		return
	}
	hash := m.RemoteConfig.GetConfigHash()
	status := &protobufs.RemoteConfigStatus{
		LastRemoteConfigHash: hash, Status: protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLIED,
	}
	if a.spec.failCfg {
		status.Status = protobufs.RemoteConfigStatuses_RemoteConfigStatuses_FAILED
		status.ErrorMessage = `service::pipelines::metrics: references exporter "otlphttp" which is not configured`
	} else {
		a.mu.Lock()
		a.config = string(m.RemoteConfig.GetConfig().GetConfigMap()[""].GetBody())
		a.mu.Unlock()
	}
	_ = a.c.SetRemoteConfigStatus(status)
	if !a.spec.failCfg {
		_ = a.c.UpdateEffectiveConfig(ctx)
	}
}
