package opamp

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/open-telemetry/opamp-go/client"
	"github.com/open-telemetry/opamp-go/client/types"
	"github.com/open-telemetry/opamp-go/protobufs"
)

// agent is a test OpAMP client that applies remote configs and counts
// restart commands.
type agent struct {
	c        client.OpAMPClient
	uid      types.InstanceUid
	mu       sync.Mutex
	config   string
	restarts int
	stop     sync.Once
}

// close stops the client one time.
func (a *agent) close() { a.stop.Do(func() { _ = a.c.Stop(context.Background()) }) }

func strAttr(k, v string) *protobufs.KeyValue {
	return &protobufs.KeyValue{Key: k, Value: &protobufs.AnyValue{Value: &protobufs.AnyValue_StringValue{StringValue: v}}}
}

const allCaps = protobufs.AgentCapabilities_AgentCapabilities_ReportsStatus |
	protobufs.AgentCapabilities_AgentCapabilities_ReportsEffectiveConfig |
	protobufs.AgentCapabilities_AgentCapabilities_ReportsHealth |
	protobufs.AgentCapabilities_AgentCapabilities_ReportsRemoteConfig |
	protobufs.AgentCapabilities_AgentCapabilities_AcceptsRemoteConfig |
	protobufs.AgentCapabilities_AgentCapabilities_AcceptsRestartCommand

func startAgent(t *testing.T, url, token string, ws bool, caps protobufs.AgentCapabilities) *agent {
	t.Helper()
	a := &agent{config: "receivers: {}\n"}
	a.uid[0], a.uid[15] = 0xab, byte(time.Now().UnixNano())
	if ws {
		a.c = client.NewWebSocket(nil)
	} else {
		a.c = client.NewHTTP(nil)
	}
	desc := &protobufs.AgentDescription{
		IdentifyingAttributes: []*protobufs.KeyValue{
			strAttr("service.name", "otelcol"), strAttr("service.version", "0.140.0"),
		},
		NonIdentifyingAttributes: []*protobufs.KeyValue{
			strAttr("host.name", "node-1"), strAttr("os.type", "linux"),
			{Key: "cores", Value: &protobufs.AnyValue{Value: &protobufs.AnyValue_IntValue{IntValue: 4}}},
		},
	}
	if err := a.c.SetAgentDescription(desc); err != nil {
		t.Fatal(err)
	}
	if err := a.c.SetHealth(&protobufs.ComponentHealth{
		Healthy: true, Status: "StatusOK",
		StartTimeUnixNano: uint64(time.Now().UnixNano()),
		ComponentHealthMap: map[string]*protobufs.ComponentHealth{
			"pipeline:traces": {Healthy: true, Status: "StatusOK", ComponentHealthMap: map[string]*protobufs.ComponentHealth{
				"exporter:otlp": {Healthy: false, Status: "StatusRecoverableError", LastError: "connection refused"},
			}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	h := http.Header{}
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	poll := 50 * time.Millisecond
	if !ws { // before the start: the client keeps the timer that it started, 30 s by default
		a.c.(interface{ SetPollingInterval(time.Duration) }).SetPollingInterval(poll)
	}
	err := a.c.Start(context.Background(), types.StartSettings{
		OpAMPServerURL: url, Header: h, InstanceUid: a.uid, Capabilities: caps, HeartbeatInterval: &poll,
		Callbacks: types.Callbacks{
			GetEffectiveConfig: a.effective,
			OnMessage:          a.onMessage,
			OnCommand: func(context.Context, *protobufs.ServerToAgentCommand) error {
				a.mu.Lock()
				a.restarts++
				a.mu.Unlock()
				return nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.close)
	return a
}

func (a *agent) effective(context.Context) (*protobufs.EffectiveConfig, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return &protobufs.EffectiveConfig{ConfigMap: &protobufs.AgentConfigMap{
		ConfigMap: map[string]*protobufs.AgentConfigObject{"": {Body: []byte(a.config), ContentType: "text/yaml"}},
	}}, nil
}

func (a *agent) onMessage(ctx context.Context, m *types.MessageData) {
	rc := m.RemoteConfig
	if rc == nil {
		return
	}
	body := string(rc.GetConfig().GetConfigMap()[""].GetBody())
	st := &protobufs.RemoteConfigStatus{LastRemoteConfigHash: rc.GetConfigHash()}
	if body == "bad" {
		st.Status, st.ErrorMessage = protobufs.RemoteConfigStatuses_RemoteConfigStatuses_FAILED, "invalid config"
	} else {
		st.Status = protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLIED
		a.mu.Lock()
		a.config = body
		a.mu.Unlock()
	}
	_ = a.c.SetRemoteConfigStatus(st)
	_ = a.c.UpdateEffectiveConfig(ctx)
}

func (a *agent) restartCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.restarts
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout: %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func startServer(t *testing.T, set Settings) *Server {
	t.Helper()
	s := New(set)
	if err := s.Start("127.0.0.1:0", nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Stop(context.Background()) })
	return s
}

func TestServerManagesAgents(t *testing.T) {
	for _, ws := range []bool{true, false} {
		name := map[bool]string{true: "websocket", false: "http"}[ws]
		t.Run(name, func(t *testing.T) {
			s := startServer(t, Settings{Tokens: []string{"secret"}})
			scheme := map[bool]string{true: "ws", false: "http"}[ws]
			a := startAgent(t, scheme+"://"+s.Addr()+"/v1/opamp", "secret", ws, allCaps)
			id := formatUID(a.uid[:])
			eventually(t, "the agent reports its health", func() bool {
				got, err := s.Agent(id)
				return err == nil && got.Health != nil && len(got.EffectiveConfig) == 1
			})
			got, _ := s.Agent(id)
			if got.Name != "otelcol" || got.Version != "0.140.0" || got.Host != "node-1" || got.OS != "linux" ||
				got.Transport != name || !got.Connected || !got.AcceptsRemoteConfig || !got.AcceptsRestart {
				t.Errorf("agent: %+v", got)
			}
			if len(got.Components) != 2 || got.Components[1].Name != "pipeline:traces/exporter:otlp" ||
				got.Components[1].LastError != "connection refused" {
				t.Errorf("components: %+v", got.Components)
			}
			if len(s.Agents()) != 1 || s.Stats().Connected != 1 || s.Stats().Messages == 0 {
				t.Errorf("agents %+v, stats %+v", s.Agents(), s.Stats())
			}

			if _, err := s.SetRemoteConfig(id, "exporters: {}\n"); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the agent applies the config", func() bool {
				got, _ := s.Agent(id)
				st := got.RemoteConfigStatus
				return st != nil && st.Current && st.Status == "applied" &&
					got.EffectiveConfig[0].Body == "exporters: {}\n" && got.RemoteConfig == "exporters: {}\n"
			})
			if _, err := s.SetRemoteConfig(id, "bad"); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the agent fails the bad config", func() bool {
				got, _ := s.Agent(id)
				st := got.RemoteConfigStatus
				return st != nil && st.Current && st.Status == "failed" && st.Error == "invalid config"
			})

			if _, err := s.Restart(id); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the agent gets the restart", func() bool { return a.restartCount() == 1 })
			eventually(t, "no restart is pending", func() bool {
				got, _ := s.Agent(id)
				return !got.RestartPending
			})

			if ws {
				// A plain HTTP agent is disconnected when it stops to poll.
				a.close()
				eventually(t, "the agent disconnects", func() bool { return s.Stats().Disconnected == 1 })
			}
		})
	}
}

// On a loopback address, a request with another Host is refused (DNS
// rebinding): a web page cannot pose as an agent.
func TestServerRefusesRebinding(t *testing.T) {
	s := startServer(t, Settings{})
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, "http://"+s.Addr()+"/v1/opamp", http.NoBody)
	req.Host = "evil.example"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status %d", resp.StatusCode)
	}
}

func TestServerRefusesBadToken(t *testing.T) {
	s := startServer(t, Settings{Tokens: []string{"secret"}})
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, "http://"+s.Addr()+"/v1/opamp", http.NoBody)
	req.Header.Set("Content-Type", "application/x-protobuf")
	req.Header.Set("Authorization", "Bearer wrong")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status %d", resp.StatusCode)
	}
	if s.authorized("Basic x") || !New(Settings{}).authorized("") {
		t.Error("authorized")
	}
}

func TestCapabilitiesAreChecked(t *testing.T) {
	s := startServer(t, Settings{})
	a := startAgent(t, "ws://"+s.Addr()+"/v1/opamp", "", true,
		protobufs.AgentCapabilities_AgentCapabilities_ReportsStatus)
	id := formatUID(a.uid[:])
	eventually(t, "the agent connects", func() bool { _, err := s.Agent(id); return err == nil })
	if _, err := s.SetRemoteConfig(id, "x: 1"); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("remote config: %v", err)
	}
	if _, err := s.Restart(id); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("restart: %v", err)
	}
	if _, err := s.Restart("nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("restart unknown: %v", err)
	}
	if _, err := s.SetRemoteConfig("nope", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("config unknown: %v", err)
	}
	// The id without dashes works too.
	if _, err := s.Agent(hexUID(a.uid[:])); err != nil {
		t.Error(err)
	}
}

func hexUID(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, 2*len(b))
	for _, c := range b {
		out = append(out, digits[c>>4], digits[c&15])
	}
	return string(out)
}

// msg is a message from the agent with this uid byte and sequence number.
func msg(uid byte, seq uint64) *protobufs.AgentToServer {
	return &protobufs.AgentToServer{InstanceUid: []byte{uid}, SequenceNum: seq}
}

func TestRegistryIsBounded(t *testing.T) {
	now := time.Unix(1000, 0)
	s := New(Settings{MaxAgents: 2, ForgetAfter: time.Minute})
	s.now = func() time.Time { return now }
	httpConn := &conn{}
	for i := range 3 {
		now = now.Add(time.Second)
		resp := s.onMessage(httpConn, msg(byte(i), 0))
		// A new agent with no description must send its full state.
		if resp.GetFlags() == 0 {
			t.Error("no ReportFullState flag")
		}
	}
	if n := len(s.Agents()); n != 2 {
		t.Fatalf("%d agents, want 2", n)
	}
	if _, err := s.Agent("00"); !errors.Is(err, ErrNotFound) {
		t.Error("the oldest agent is still there")
	}
	// A gap in the sequence numbers asks for the full state again.
	if s.onMessage(httpConn, msg(2, 5)).GetFlags() == 0 {
		t.Error("no flag after a gap")
	}
	if s.onMessage(httpConn, msg(2, 6)).GetFlags() != 0 {
		t.Error("flag without a gap")
	}
	// Plain HTTP agents that do not poll are disconnected, then forgotten.
	now = now.Add(httpIdle + time.Second)
	if st := s.Stats(); st.Connected != 0 || st.Disconnected != 2 {
		t.Errorf("stats %+v", st)
	}
	now = now.Add(time.Minute)
	if n := len(s.Agents()); n != 0 {
		t.Errorf("%d agents after forget_after", n)
	}
	// An agent that says goodbye is disconnected at once.
	m := msg(9, 0)
	m.AgentDisconnect = &protobufs.AgentDisconnect{}
	s.onMessage(&conn{ws: true}, m)
	if s.Stats().Disconnected != 1 {
		t.Errorf("stats %+v", s.Stats())
	}
	var nilServer *Server
	if nilServer.Stats() != (Stats{}) {
		t.Error("nil stats")
	}
}

func TestPendingRestartForHTTP(t *testing.T) {
	s := New(Settings{})
	c := &conn{}
	m := msg(1, 0)
	m.Capabilities = uint64(allCaps)
	s.onMessage(c, m)
	got, err := s.Restart("01")
	if err != nil || !got.RestartPending {
		t.Fatalf("restart: %+v %v", got, err)
	}
	if _, err := s.SetRemoteConfig("01", "a: 1"); err != nil {
		t.Fatal(err)
	}
	resp := s.onMessage(c, msg(1, 1))
	if resp.GetCommand().GetType() != protobufs.CommandType_CommandType_Restart || resp.GetRemoteConfig() != nil {
		t.Errorf("first answer: %v", resp)
	}
	if s.onMessage(c, msg(1, 2)).GetRemoteConfig() == nil {
		t.Error("the remote config is not sent after the restart")
	}
	if err := s.Stop(context.Background()); err != nil {
		t.Error(err)
	}
}

func TestAttributeText(t *testing.T) {
	arr := &protobufs.AnyValue{Value: &protobufs.AnyValue_ArrayValue{ArrayValue: &protobufs.ArrayValue{
		Values: []*protobufs.AnyValue{
			{Value: &protobufs.AnyValue_BoolValue{BoolValue: true}},
			{Value: &protobufs.AnyValue_DoubleValue{DoubleValue: 1.5}},
			{Value: &protobufs.AnyValue_BytesValue{BytesValue: []byte{1}}},
		},
	}}}
	kv := &protobufs.AnyValue{Value: &protobufs.AnyValue_KvlistValue{KvlistValue: &protobufs.KeyValueList{
		Values: []*protobufs.KeyValue{strAttr("a", "b")},
	}}}
	if got := anyText(arr); got != "[true, 1.5, 01]" {
		t.Errorf("array: %q", got)
	}
	if got := anyText(kv); got != "{a=b}" {
		t.Errorf("kvlist: %q", got)
	}
	if anyText(nil) != "" || !nanoTime(0).IsZero() || formatUID([]byte{1, 2}) != "0102" {
		t.Error("empty values")
	}
	if got := capabilityNames(1<<40 | 1); len(got) != 2 || got[0] != "ReportsStatus" || got[1] != "0x10000000000" {
		t.Errorf("capabilities: %v", got)
	}
}

func TestAgentLimits(t *testing.T) {
	s := New(Settings{})
	c := &conn{}
	for _, uid := range [][]byte{nil, make([]byte, maxUID+1)} {
		resp := s.handle(c, &protobufs.AgentToServer{InstanceUid: uid})
		if resp.GetErrorResponse() == nil {
			t.Errorf("uid of %d bytes: no error", len(uid))
		}
	}
	if len(s.Agents()) != 0 {
		t.Fatal("a bad uid made an agent")
	}
	m := msg(1, 0)
	big := make([]byte, maxConfigBytes)
	m.EffectiveConfig = &protobufs.EffectiveConfig{ConfigMap: &protobufs.AgentConfigMap{
		ConfigMap: map[string]*protobufs.AgentConfigObject{"a": {Body: []byte("x: 1")}, "b": {Body: big}},
	}}
	health := &protobufs.ComponentHealth{ComponentHealthMap: map[string]*protobufs.ComponentHealth{}}
	for i := range maxComponents + 5 {
		health.ComponentHealthMap[strconv.Itoa(i)] = &protobufs.ComponentHealth{Healthy: true}
	}
	m.Health = health
	s.handle(c, m)
	a, err := s.Agent("01")
	if err != nil {
		t.Fatal(err)
	}
	if len(a.EffectiveConfig) != 2 || a.EffectiveConfig[0].Body != "x: 1" ||
		!strings.HasPrefix(a.EffectiveConfig[1].Body, "# not kept") {
		t.Errorf("effective config: %d files", len(a.EffectiveConfig))
	}
	if len(a.Components) != maxComponents {
		t.Errorf("%d components", len(a.Components))
	}
}

// TestHeaderLimits: a client that sends its headers slowly is closed.
func TestHeaderLimits(t *testing.T) {
	s := startServer(t, Settings{})
	if s.srv.ReadHeaderTimeout != headerTimeout || s.srv.MaxHeaderBytes != maxHeaderBytes || s.srv.IdleTimeout != httpIdle {
		t.Errorf("server limits: %v %d %v", s.srv.ReadHeaderTimeout, s.srv.MaxHeaderBytes, s.srv.IdleTimeout)
	}
}

// TestWebSocketOrigin refuses a WebSocket from a web page of another
// site (a browser sends its Origin).
func TestWebSocketOrigin(t *testing.T) {
	s := startServer(t, Settings{})
	h := http.Header{"Origin": {"https://evil.example"}}
	_, resp, err := websocket.DefaultDialer.DialContext(t.Context(), "ws://"+s.Addr()+"/v1/opamp", h)
	if err == nil {
		t.Fatal("a cross-origin WebSocket was accepted")
	}
	if resp != nil {
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("status %d", resp.StatusCode)
		}
	}
}

func TestHTTPAgentKeepsConnectedTime(t *testing.T) {
	s := New(Settings{})
	now := time.Unix(1_700_000_000, 0)
	s.now = func() time.Time { return now }
	s.onMessage(&conn{}, msg(1, 0))
	start := now
	for i := uint64(1); i <= 3; i++ {
		now = now.Add(30 * time.Second)
		s.onMessage(&conn{}, msg(1, i))
	}
	a := s.Agents()[0]
	if !a.ConnectedAt.Equal(start) || !a.LastSeen.Equal(now) {
		t.Fatalf("connected %v, last seen %v: want %v, %v", a.ConnectedAt, a.LastSeen, start, now)
	}
	// After a gap longer than httpIdle, the next poll starts a new connection.
	now = now.Add(httpIdle + time.Second)
	s.onMessage(&conn{}, msg(1, 4))
	if a := s.Agents()[0]; !a.ConnectedAt.Equal(now) {
		t.Fatalf("connected %v after a gap, want %v", a.ConnectedAt, now)
	}
	// A new WebSocket connection starts a new connected time.
	now = now.Add(time.Second)
	s.onMessage(&conn{ws: true}, msg(1, 5))
	if a := s.Agents()[0]; !a.ConnectedAt.Equal(now) {
		t.Fatalf("connected %v on a new WebSocket, want %v", a.ConnectedAt, now)
	}
}
