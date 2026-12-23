package opamp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/open-telemetry/opamp-go/protobufs"
	"github.com/open-telemetry/opamp-go/server"
	"github.com/open-telemetry/opamp-go/server/types"

	"github.com/eenchev/otel-swissknife/internal/hostguard"
)

// Errors of the management calls.
var (
	ErrNotFound = errors.New("no such agent")
	// ErrNotAllowed is the error for an agent that does not have the
	// capability for the call.
	ErrNotAllowed = errors.New("the agent does not accept this")
)

// Transports of an agent.
const (
	TransportWebSocket = "websocket"
	TransportHTTP      = "http"
)

// httpIdle: a plain HTTP agent that sends nothing for this long is
// disconnected (the default poll interval of the clients is 30s).
const httpIdle = 90 * time.Second

// sendTimeout limits a push to a WebSocket agent.
const sendTimeout = 5 * time.Second

// maxMessageSize limits the OpAMP messages in both directions.
const maxMessageSize = 8 << 20

// The limits of what the registry keeps for one agent: with 1000 agents,
// the registry stays at about 1 GiB at most.
const (
	// maxUID is the longest instance uid (a UUID has 16 bytes).
	maxUID = 32
	// maxConfigBytes is the most bytes of effective config.
	maxConfigBytes = 1 << 20
	// maxComponents is the most component health entries.
	maxComponents = 1000
)

// headerTimeout and maxHeaderBytes limit the HTTP request headers.
const (
	headerTimeout  = 10 * time.Second
	maxHeaderBytes = 64 << 10
)

// Settings of the server.
type Settings struct {
	// Tokens, when set, are the bearer tokens that the agents must send.
	Tokens []string
	// MaxAgents is the most agents the registry keeps (default 1000).
	MaxAgents int
	// ForgetAfter removes agents that are disconnected for this long
	// (default 1h).
	ForgetAfter time.Duration
}

// Server is the OpAMP server and its agent registry.
type Server struct {
	set Settings
	now func() time.Time

	mu       sync.Mutex
	agents   map[string]*entry
	messages uint64
	srv      *http.Server
	addr     string
}

// entry is an agent and the state that is not in the answer.
type entry struct {
	Agent
	caps    uint64
	seq     uint64
	conn    *conn
	remote  *protobufs.AgentRemoteConfig
	restart bool
}

// conn is one connection. A plain HTTP agent makes a new one for each
// request.
type conn struct {
	c      types.Connection
	ws     bool
	remote string
}

// New makes a server with an empty registry; Start opens the listener.
func New(set Settings) *Server {
	if set.MaxAgents <= 0 {
		set.MaxAgents = 1000
	}
	if set.ForgetAfter <= 0 {
		set.ForgetAfter = time.Hour
	}
	return &Server{set: set, now: time.Now, agents: map[string]*entry{}}
}

// Start listens on addr; tc enables TLS when it is not nil. The HTTP
// server has a header timeout, thus slow clients cannot keep many
// connections open without a request.
func (s *Server) Start(addr string, tc *tls.Config) error {
	handler, connCtx, err := server.New(logger{}).Attach(server.Settings{
		Callbacks:      types.Callbacks{OnConnecting: s.onConnecting},
		MaxMessageSize: maxMessageSize, EnableCompression: true,
	})
	if err != nil {
		return fmt.Errorf("opamp: %w", err)
	}
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", addr)
	if err != nil {
		return fmt.Errorf("opamp: %w", err)
	}
	if len(s.set.Tokens) == 0 && !hostguard.Loopback(ln.Addr().String()) {
		slog.Warn("opamp: no opamp.server.tokens: each client that can connect can show as an agent " +
			"and get its remote config")
	}
	if tc != nil {
		ln = tls.NewListener(ln, tc)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/opamp", handler)
	hs := &http.Server{
		Handler: hostguard.Wrap(mux, nil), ConnContext: connCtx,
		ReadHeaderTimeout: headerTimeout, IdleTimeout: httpIdle, MaxHeaderBytes: maxHeaderBytes,
	}
	go func() {
		if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Warn("opamp server", "err", err)
		}
	}()
	s.mu.Lock()
	s.srv, s.addr = hs, ln.Addr().String()
	s.mu.Unlock()
	return nil
}

// Addr is the listen address; empty before Start.
func (s *Server) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addr
}

// Stop closes the listener and the WebSocket connections.
func (s *Server) Stop(ctx context.Context) error {
	s.mu.Lock()
	srv := s.srv
	s.srv = nil
	var open []*conn
	for _, e := range s.agents {
		if e.conn != nil {
			open = append(open, e.conn)
		}
	}
	s.mu.Unlock()
	for _, c := range open {
		_ = c.c.Disconnect()
	}
	if srv == nil {
		return nil
	}
	return srv.Shutdown(ctx)
}

// onConnecting checks the bearer token and gives each connection its
// callbacks.
func (s *Server) onConnecting(r *http.Request) types.ConnectionResponse {
	if !s.authorized(r.Header.Get("Authorization")) {
		return types.ConnectionResponse{
			HTTPStatusCode:     http.StatusUnauthorized,
			HTTPResponseHeader: map[string]string{"WWW-Authenticate": "Bearer"},
		}
	}
	c := &conn{ws: r.Header.Get("Content-Type") != "application/x-protobuf", remote: r.RemoteAddr}
	return types.ConnectionResponse{Accept: true, ConnectionCallbacks: types.ConnectionCallbacks{
		OnConnected: func(_ context.Context, tc types.Connection) { c.c = tc },
		OnMessage: func(_ context.Context, _ types.Connection, m *protobufs.AgentToServer) *protobufs.ServerToAgent {
			return s.handle(c, m)
		},
		OnConnectionClose: func(types.Connection) { s.closed(c) },
	}}
}

func (s *Server) authorized(header string) bool {
	if len(s.set.Tokens) == 0 {
		return true
	}
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok {
		return false
	}
	for _, t := range s.set.Tokens {
		if subtle.ConstantTimeCompare([]byte(token), []byte(t)) == 1 {
			return true
		}
	}
	return false
}

// closed marks the agent of a WebSocket connection as disconnected.
func (s *Server) closed(c *conn) {
	if !c.ws {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.agents {
		if e.conn == c {
			e.conn, e.Connected = nil, false
		}
	}
}

// handle refuses a message with a bad instance uid, else gives it to
// onMessage.
func (s *Server) handle(c *conn, m *protobufs.AgentToServer) *protobufs.ServerToAgent {
	if n := len(m.GetInstanceUid()); n == 0 || n > maxUID {
		return &protobufs.ServerToAgent{ErrorResponse: &protobufs.ServerErrorResponse{
			Type:         protobufs.ServerErrorResponseType_ServerErrorResponseType_BadRequest,
			ErrorMessage: fmt.Sprintf("instance_uid must have 1 to %d bytes", maxUID),
		}}
	}
	return s.onMessage(c, m)
}

// onMessage updates the registry and answers with what waits for the
// agent: a restart command, else a remote config that the agent does not
// have yet.
func (s *Server) onMessage(c *conn, m *protobufs.AgentToServer) *protobufs.ServerToAgent {
	id := formatUID(m.GetInstanceUid())
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages++
	e, known := s.agents[id]
	if !known {
		s.makeRoom(now)
		e = &entry{Agent: Agent{ID: id}}
		s.agents[id] = e
	}
	// A new connection starts the connected time. A plain HTTP agent makes
	// a new request for each poll: its connection goes on while it polls.
	if !e.connected(now) || (c.ws && e.conn != c) {
		e.ConnectedAt = now
	}
	e.Connected, e.LastSeen, e.RemoteAddress = true, now, c.remote
	e.Messages++
	e.Transport, e.conn = TransportHTTP, nil
	if c.ws {
		e.Transport, e.conn = TransportWebSocket, c
	}
	resp := &protobufs.ServerToAgent{InstanceUid: m.GetInstanceUid()}
	// A new agent, or a gap in the sequence numbers: ask for everything.
	if (!known && m.GetAgentDescription() == nil) || (known && m.GetSequenceNum() != e.seq+1) {
		resp.Flags = uint64(protobufs.ServerToAgentFlags_ServerToAgentFlags_ReportFullState)
	}
	e.seq = m.GetSequenceNum()
	e.update(m)
	if m.GetAgentDisconnect() != nil {
		e.Connected, e.conn = false, nil
		return resp
	}
	if e.restart {
		e.restart, e.RestartPending = false, false
		resp.Command = &protobufs.ServerToAgentCommand{Type: protobufs.CommandType_CommandType_Restart}
		return resp
	}
	if e.remote != nil && (e.RemoteConfigStatus == nil || !e.RemoteConfigStatus.Current) {
		resp.RemoteConfig = e.remote
	}
	return resp
}

// update copies the fields that the message has.
func (e *entry) update(m *protobufs.AgentToServer) {
	if d := m.GetAgentDescription(); d != nil {
		e.setDescription(d)
	}
	if c := m.GetCapabilities(); c != 0 {
		e.caps = c
		e.Capabilities = capabilityNames(c)
		e.AcceptsRemoteConfig = c&capRemoteConfig != 0
		e.AcceptsRestart = c&capRestart != 0
	}
	if h := m.GetHealth(); h != nil {
		hh := health(h)
		e.Health, e.Components = &hh, components("", h, nil)
		if len(e.Components) > maxComponents {
			e.Components = e.Components[:maxComponents]
		}
	}
	if ec := m.GetEffectiveConfig(); ec != nil {
		e.EffectiveConfig = limitFiles(configFiles(ec.GetConfigMap()))
	}
	if st := m.GetRemoteConfigStatus(); st != nil {
		e.RemoteConfigStatus = &RemoteConfigStatus{
			Status: remoteStatusNames[st.GetStatus()], Error: st.GetErrorMessage(),
			Current: e.remote != nil && bytes.Equal(st.GetLastRemoteConfigHash(), e.remote.GetConfigHash()),
		}
	}
}

// makeRoom forgets the agents that are disconnected for long, and the
// oldest agent when the registry is full. The caller holds s.mu.
func (s *Server) makeRoom(now time.Time) {
	s.forget(now)
	for len(s.agents) >= s.set.MaxAgents {
		var oldest *entry
		for _, e := range s.agents {
			if oldest == nil || e.LastSeen.Before(oldest.LastSeen) {
				oldest = e
			}
		}
		delete(s.agents, oldest.ID)
	}
}

// forget removes the agents that are disconnected for longer than
// ForgetAfter. The caller holds s.mu.
func (s *Server) forget(now time.Time) {
	for id, e := range s.agents {
		if !e.connected(now) && now.Sub(e.LastSeen) > s.set.ForgetAfter {
			delete(s.agents, id)
		}
	}
}

func (e *entry) connected(now time.Time) bool {
	if e.Transport == TransportHTTP {
		return e.Connected && now.Sub(e.LastSeen) < httpIdle
	}
	return e.Connected
}

// snapshot copies the agent; full adds the configs.
func (e *entry) snapshot(now time.Time, full bool) Agent {
	a := e.Agent
	a.Connected = e.connected(now)
	if a.Health != nil {
		h := *a.Health
		a.Health = &h
	}
	if a.RemoteConfigStatus != nil {
		st := *a.RemoteConfigStatus
		a.RemoteConfigStatus = &st
	}
	a.EffectiveConfig, a.RemoteConfig = nil, ""
	if full {
		a.EffectiveConfig = e.EffectiveConfig
		if f := e.remote.GetConfig().GetConfigMap()[""]; f != nil {
			a.RemoteConfig = string(f.GetBody())
		}
	}
	return a
}

// Agents lists the agents, connected first, then by name.
func (s *Server) Agents() []Agent {
	now := s.now()
	s.mu.Lock()
	s.forget(now)
	out := make([]Agent, 0, len(s.agents))
	for _, e := range s.agents {
		out = append(out, e.snapshot(now, false))
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Connected != b.Connected {
			return a.Connected
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ID < b.ID
	})
	return out
}

// Agent returns one agent with its effective and remote config.
func (s *Server) Agent(id string) (Agent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, err := s.find(id)
	if err != nil {
		return Agent{}, err
	}
	return e.snapshot(s.now(), true), nil
}

// find accepts the id with or without dashes. The caller holds s.mu.
func (s *Server) find(id string) (*entry, error) {
	if e, ok := s.agents[id]; ok {
		return e, nil
	}
	if b, err := parseUID(id); err == nil {
		if e, ok := s.agents[formatUID(b)]; ok {
			return e, nil
		}
	}
	return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
}

// SetRemoteConfig sends a YAML config to an agent that accepts remote
// configs. A WebSocket agent gets it at once; a plain HTTP agent with its
// next poll.
func (s *Server) SetRemoteConfig(id, yaml string) (Agent, error) {
	body := []byte(yaml)
	hash := sha256.Sum256(body)
	rc := &protobufs.AgentRemoteConfig{
		Config: &protobufs.AgentConfigMap{ConfigMap: map[string]*protobufs.AgentConfigObject{
			"": {Body: body, ContentType: "text/yaml"},
		}},
		ConfigHash: hash[:],
	}
	s.mu.Lock()
	e, err := s.find(id)
	if err == nil && !e.AcceptsRemoteConfig {
		err = fmt.Errorf("%w: %s does not have the AcceptsRemoteConfig capability", ErrNotAllowed, e.ID)
	}
	if err != nil {
		s.mu.Unlock()
		return Agent{}, err
	}
	e.remote = rc
	if e.RemoteConfigStatus != nil {
		e.RemoteConfigStatus.Current = false
	}
	c, uid := e.conn, e.ID
	s.mu.Unlock()
	push(c, uid, &protobufs.ServerToAgent{RemoteConfig: rc})
	return s.Agent(uid)
}

// Restart asks an agent that accepts restart commands to restart.
func (s *Server) Restart(id string) (Agent, error) {
	s.mu.Lock()
	e, err := s.find(id)
	if err == nil && !e.AcceptsRestart {
		err = fmt.Errorf("%w: %s does not have the AcceptsRestartCommand capability", ErrNotAllowed, e.ID)
	}
	if err != nil {
		s.mu.Unlock()
		return Agent{}, err
	}
	c, uid := e.conn, e.ID
	if c == nil {
		e.restart, e.RestartPending = true, true
	}
	s.mu.Unlock()
	if c != nil && !push(c, uid, &protobufs.ServerToAgent{
		Command: &protobufs.ServerToAgentCommand{Type: protobufs.CommandType_CommandType_Restart},
	}) {
		s.mu.Lock()
		if e, ok := s.agents[uid]; ok {
			e.restart, e.RestartPending = true, true
		}
		s.mu.Unlock()
	}
	return s.Agent(uid)
}

// push sends m to a WebSocket agent; false when there is no connection or
// the send fails.
func push(c *conn, id string, m *protobufs.ServerToAgent) bool {
	if c == nil || c.c == nil {
		return false
	}
	b, err := parseUID(id)
	if err != nil {
		return false
	}
	m.InstanceUid = b
	ctx, cancel := context.WithTimeout(context.Background(), sendTimeout)
	defer cancel()
	if err := c.c.Send(ctx, m); err != nil {
		slog.Warn("opamp: send to agent", "agent", id, "err", err)
		return false
	}
	return true
}

// Stats are the numbers for the self-metrics.
type Stats struct {
	Connected    int
	Disconnected int
	Messages     uint64
}

// Stats counts the agents and the messages.
func (s *Server) Stats() Stats {
	if s == nil {
		return Stats{}
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Stats{Messages: s.messages}
	for _, e := range s.agents {
		if e.connected(now) {
			st.Connected++
		} else {
			st.Disconnected++
		}
	}
	return st
}

// logger sends the logs of opamp-go to slog.
type logger struct{}

func (logger) Debugf(ctx context.Context, format string, v ...any) {
	slog.DebugContext(ctx, "opamp: "+fmt.Sprintf(format, v...))
}

func (logger) Errorf(ctx context.Context, format string, v ...any) {
	slog.WarnContext(ctx, "opamp: "+fmt.Sprintf(format, v...))
}
