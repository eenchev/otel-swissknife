// Package opampclient is the opt-in OpAMP client of this program: it shows
// the process, or the whole distributed setup, as one agent on an OpAMP
// server, and takes a part of its config from there (docs/opamp-client.md).
package opampclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/open-telemetry/opamp-go/client"
	"github.com/open-telemetry/opamp-go/client/types"
	"github.com/open-telemetry/opamp-go/protobufs"

	"github.com/eenchev/otel-swissknife/internal/config"
)

// ServiceName is the service.name of this program in OpAMP.
const ServiceName = "otel-swissknife"

// ConfigName is the name of the effective config file.
const ConfigName = "otel-swissknife.yaml"

// The states of the last remote config.
const (
	StatusUnset    = "unset"
	StatusApplying = "applying"
	StatusApplied  = "applied"
	StatusFailed   = "failed"
)

// ErrRetry marks an error of Apply that can go away without a new config,
// for example a storage error: the client tries the config again.
var ErrRetry = errors.New("the client tries again")

const (
	capabilities = protobufs.AgentCapabilities_AgentCapabilities_ReportsStatus |
		protobufs.AgentCapabilities_AgentCapabilities_AcceptsRemoteConfig |
		protobufs.AgentCapabilities_AgentCapabilities_ReportsRemoteConfig |
		protobufs.AgentCapabilities_AgentCapabilities_ReportsEffectiveConfig |
		protobufs.AgentCapabilities_AgentCapabilities_ReportsHealth |
		protobufs.AgentCapabilities_AgentCapabilities_ReportsHeartbeat
	// maxMessage limits the messages in both directions.
	maxMessage = 8 << 20
	// maxError is the longest error that the server gets.
	maxError = 4000
	// readTimeout limits one read of the effective config.
	readTimeout = 10 * time.Second
)

// Settings of the client.
type Settings struct {
	config.OpAMPClient
	Version string
	// Role and Instance are the role and the instance id of the process.
	Role, Instance string
	// Apply applies the settings of a remote config, all or nothing: on an
	// error, the previous settings stay.
	Apply func(context.Context, config.DesiredSettings) error
	// Effective is the config that runs now, without secrets.
	Effective func(context.Context) ([]byte, error)
	// Ready tells if the process works, and why it does not.
	Ready func() (bool, string)
	// Store keeps State.
	Store Store
	// State is the state that Store has. InSync tells that the process
	// runs State.Config: the server then does not send it again.
	State  State
	InSync bool
}

// Status is the state of the client.
type Status struct {
	Connected bool `json:"connected"`
	// Endpoint is the URL of the server, without its query.
	Endpoint    string `json:"endpoint"`
	InstanceUID string `json:"instance_uid"`
	// Error is the last connection error; empty when it is connected.
	Error string `json:"error,omitempty"`
	// Config is unset, applying, applied or failed, for the last config
	// that the server sent.
	Config      string    `json:"config_status"`
	ConfigError string    `json:"config_error,omitempty"`
	ConfigHash  string    `json:"config_hash,omitempty"`
	ConfigTime  time.Time `json:"config_time,omitzero"`
	// Applied and Failed count the configs since the start.
	Applied  uint64 `json:"applied"`
	Failed   uint64 `json:"failed"`
	Failures uint64 `json:"connection_failures"`
}

// Client is a running client.
type Client struct {
	set Settings
	c   client.OpAMPClient

	mu    sync.Mutex
	state State
	st    Status
	// next is the newest config that waits; wake tells the loop.
	next *protobufs.AgentRemoteConfig
	wake chan struct{}

	stop context.CancelFunc
	done chan struct{}
	// shown and health are what the server has. Only the loop uses them.
	shown  [sha256.Size]byte
	health string
}

// Start connects in the background: a server that does not answer does
// not stop the process.
func Start(set Settings) (*Client, error) {
	uid, err := parseUID(set.State.UID)
	if err != nil {
		return nil, fmt.Errorf("opamp.client: instance uid: %w", err)
	}
	c := &Client{
		set: set, state: set.State, wake: make(chan struct{}, 1), done: make(chan struct{}),
		st: Status{Endpoint: shownURL(set.Endpoint), InstanceUID: set.State.UID, Config: StatusUnset},
	}
	start, err := c.startSettings(uid)
	if err != nil {
		return nil, fmt.Errorf("opamp.client: %w", err)
	}
	if strings.HasPrefix(set.Endpoint, "http") {
		c.c = client.NewHTTP(logger{})
	} else {
		c.c = client.NewWebSocket(logger{})
	}
	caps, health := capabilities, c.healthNow()
	c.health = health.GetLastError()
	if err := errors.Join(c.c.SetAgentDescription(c.description()), c.c.SetCapabilities(&caps),
		c.c.SetHealth(health)); err != nil {
		return nil, fmt.Errorf("opamp.client: %w", err)
	}
	if b, err := c.effective(context.Background()); err == nil {
		c.shown = sha256.Sum256(b)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := c.c.Start(context.Background(), start); err != nil {
		cancel()
		return nil, fmt.Errorf("opamp.client: %w", err)
	}
	c.stop = cancel
	go c.run(ctx)
	slog.Info("opamp client started", "endpoint", c.st.Endpoint, "instance_uid", c.st.InstanceUID)
	return c, nil
}

func (c *Client) startSettings(uid types.InstanceUid) (types.StartSettings, error) {
	poll := c.set.PollInterval.D()
	st := types.StartSettings{
		OpAMPServerURL: c.set.Endpoint, Header: http.Header{}, InstanceUid: uid, EnableCompression: true,
		MaxMessageSize: maxMessage, HeartbeatInterval: &poll,
		Callbacks: types.Callbacks{
			OnConnect:       func(context.Context) { c.connected(nil) },
			OnConnectFailed: func(_ context.Context, err error) { c.connected(err) },
			OnMessage:       c.onMessage,
			GetEffectiveConfig: func(ctx context.Context) (*protobufs.EffectiveConfig, error) {
				b, err := c.effective(ctx)
				return effectiveConfig(b), err
			},
			// The headers have credentials: they go only to the endpoint of
			// the config file.
			CheckRedirect: func(*http.Request, []*http.Request, []*http.Response) error {
				return errors.New("the server sent a redirect: set the final URL in opamp.client.endpoint")
			},
		},
	}
	for k, v := range c.set.Headers {
		st.Header.Set(k, v)
	}
	if strings.HasPrefix(c.set.Endpoint, "wss:") || strings.HasPrefix(c.set.Endpoint, "https:") {
		tc, err := c.set.TLS.ClientConfig()
		if err != nil {
			return st, fmt.Errorf("tls: %w", err)
		}
		st.TLSConfig = tc
	}
	if h, err := hex.DecodeString(c.state.Hash); c.set.InSync && err == nil && len(h) > 0 {
		c.st.Config, c.st.ConfigHash = StatusApplied, c.state.Hash
		st.RemoteConfigStatus = &protobufs.RemoteConfigStatus{
			LastRemoteConfigHash: h, Status: protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLIED,
		}
	}
	return st, nil
}

// Stop ends the connection: the server shows the agent as offline. Call
// it once.
func (c *Client) Stop(ctx context.Context) {
	if c == nil {
		return
	}
	c.stop()
	select {
	case <-c.done:
	case <-ctx.Done():
	}
	if err := c.c.Stop(ctx); err != nil {
		slog.WarnContext(ctx, "opamp client: stop", "err", err)
	}
}

// Status is the state now; empty before the start (nil).
func (c *Client) Status() Status {
	if c == nil {
		return Status{Config: StatusUnset}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.st
}

func (c *Client) connected(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.st.Connected, c.st.Error = err == nil, ""
	if err != nil {
		c.st.Error = err.Error()
		c.st.Failures++
	}
}

// onMessage takes a remote config for the loop: the callback must return
// quickly. A newer config replaces one that waits.
func (c *Client) onMessage(ctx context.Context, m *types.MessageData) {
	if id := m.AgentIdentification.GetNewInstanceUid(); len(id) == len(types.InstanceUid{}) {
		c.mu.Lock()
		c.state.UID = formatUID(id)
		c.st.InstanceUID = c.state.UID
		st := c.state
		c.mu.Unlock()
		c.save(ctx, st)
	}
	if m.RemoteConfig == nil {
		return
	}
	c.mu.Lock()
	c.next = m.RemoteConfig
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// run applies the configs one at a time, and reports the changes of the
// health and of the effective config.
func (c *Client) run(ctx context.Context) {
	defer close(c.done)
	t := time.NewTicker(c.set.PollInterval.D())
	defer t.Stop()
	var again *protobufs.AgentRemoteConfig
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.wake:
		case <-t.C:
			c.report(ctx)
		}
		c.mu.Lock()
		rc := c.next
		c.next = nil
		c.mu.Unlock()
		if rc == nil {
			rc = again
		}
		if rc == nil {
			continue
		}
		again = nil
		if err := c.take(ctx, rc); errors.Is(err, ErrRetry) {
			again = rc
		}
	}
}

// take applies one remote config and reports the result.
func (c *Client) take(ctx context.Context, rc *protobufs.AgentRemoteConfig) error {
	hash := rc.GetConfigHash()
	text, err := configText(rc.GetConfig())
	c.mu.Lock()
	same := err == nil && c.st.Config == StatusApplied &&
		c.state.Hash == hex.EncodeToString(hash) && c.state.Config == text
	c.mu.Unlock()
	if same { // the server sent the config that runs again
		c.result(ctx, hash, StatusApplied, nil)
		return nil
	}
	c.result(ctx, hash, StatusApplying, nil)
	var set config.DesiredSettings
	if err == nil {
		set, err = config.ParseRemote([]byte(text))
	}
	if err == nil {
		err = c.set.Apply(ctx, set)
	}
	if ctx.Err() != nil {
		return ctx.Err() // the process stops: the next one gets the config again
	}
	if err != nil {
		slog.WarnContext(ctx, "opamp client: the remote config is not applied; the previous settings stay", "err", err)
		c.result(ctx, hash, StatusFailed, err)
		return err
	}
	c.mu.Lock()
	c.state.Hash, c.state.Config = hex.EncodeToString(hash), text
	st := c.state
	c.mu.Unlock()
	c.save(ctx, st)
	slog.InfoContext(ctx, "opamp client: remote config applied", "sections", set.Sections())
	c.result(ctx, hash, StatusApplied, nil)
	c.report(ctx)
	return nil
}

func (c *Client) save(ctx context.Context, st State) {
	if err := c.set.Store.Save(ctx, st); err != nil {
		slog.WarnContext(ctx, "opamp client: save the state; after a restart, the server must send the config again",
			"err", err)
	}
}

var statuses = map[string]protobufs.RemoteConfigStatuses{
	StatusApplying: protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLYING,
	StatusApplied:  protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLIED,
	StatusFailed:   protobufs.RemoteConfigStatuses_RemoteConfigStatuses_FAILED,
}

// result keeps the status of a config and tells it to the server.
func (c *Client) result(ctx context.Context, hash []byte, status string, err error) {
	text := ""
	if err != nil {
		text = strings.ToValidUTF8(err.Error(), "?")
		text = strings.ToValidUTF8(text[:min(len(text), maxError)], "")
	}
	c.mu.Lock()
	changed := c.st.Config != status
	c.st.Config, c.st.ConfigError = status, text
	c.st.ConfigHash, c.st.ConfigTime = hex.EncodeToString(hash), time.Now().UTC()
	switch {
	case !changed:
	case status == StatusApplied:
		c.st.Applied++
	case status == StatusFailed:
		c.st.Failed++
	}
	c.mu.Unlock()
	if err := c.c.SetRemoteConfigStatus(&protobufs.RemoteConfigStatus{
		LastRemoteConfigHash: append([]byte{}, hash...), Status: statuses[status], ErrorMessage: text,
	}); err != nil {
		slog.WarnContext(ctx, "opamp client: report the status", "err", err)
	}
}

// report tells the server the health and the effective config, when they
// changed.
func (c *Client) report(ctx context.Context) {
	if h := c.healthNow(); h.GetLastError() != c.health {
		c.health = h.GetLastError()
		if err := c.c.SetHealth(h); err != nil {
			slog.WarnContext(ctx, "opamp client: report the health", "err", err)
		}
	}
	b, err := c.effective(ctx)
	if err != nil {
		slog.WarnContext(ctx, "opamp client: read the effective config", "err", err)
		return
	}
	if sum := sha256.Sum256(b); sum != c.shown {
		if err := c.c.UpdateEffectiveConfig(ctx); err != nil {
			slog.WarnContext(ctx, "opamp client: report the effective config", "err", err)
			return
		}
		c.shown = sum
	}
}

func (c *Client) effective(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	return c.set.Effective(ctx)
}

var processStart = time.Now()

func (c *Client) healthNow() *protobufs.ComponentHealth {
	ok, reason := c.set.Ready()
	h := &protobufs.ComponentHealth{
		Healthy: ok, Status: "ready", LastError: reason,
		StartTimeUnixNano: nanos(processStart), StatusTimeUnixNano: nanos(time.Now()),
	}
	if !ok {
		h.Status = "not ready"
	}
	return h
}

func nanos(t time.Time) uint64 { return uint64(max(t.UnixNano(), 0)) }

func (c *Client) description() *protobufs.AgentDescription {
	kv := func(k, v string) *protobufs.KeyValue {
		return &protobufs.KeyValue{Key: k, Value: &protobufs.AnyValue{Value: &protobufs.AnyValue_StringValue{StringValue: v}}}
	}
	host, _ := os.Hostname()
	return &protobufs.AgentDescription{
		IdentifyingAttributes: []*protobufs.KeyValue{
			kv("service.name", ServiceName), kv("service.version", c.set.Version), kv("service.instance.id", c.state.UID),
		},
		NonIdentifyingAttributes: []*protobufs.KeyValue{
			kv("host.name", host), kv("os.type", runtime.GOOS), kv("host.arch", runtime.GOARCH),
			kv("otel_swissknife.role", c.set.Role), kv("otel_swissknife.instance", c.set.Instance),
		},
	}
}

// configText is the text of the only file of a remote config. The name of
// the file has no meaning. No file, or an empty one, is an empty config.
func configText(m *protobufs.AgentConfigMap) (string, error) {
	var out []byte
	n := 0
	for _, f := range m.GetConfigMap() {
		if len(bytes.TrimSpace(f.GetBody())) > 0 {
			out = f.GetBody()
			n++
		}
	}
	if n > 1 {
		return "", fmt.Errorf("the remote config has %d files: send one file", n)
	}
	return string(out), nil
}

func effectiveConfig(b []byte) *protobufs.EffectiveConfig {
	return &protobufs.EffectiveConfig{ConfigMap: &protobufs.AgentConfigMap{
		ConfigMap: map[string]*protobufs.AgentConfigObject{ConfigName: {Body: b, ContentType: "text/yaml"}},
	}}
}

// shownURL is the endpoint without its query, which can have a secret.
func shownURL(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	u.RawQuery, u.Fragment = "", ""
	return u.String()
}

// logger sends the logs of opamp-go to slog.
type logger struct{}

func (logger) Debugf(ctx context.Context, format string, v ...any) {
	slog.DebugContext(ctx, "opamp client: "+fmt.Sprintf(format, v...))
}

func (logger) Errorf(ctx context.Context, format string, v ...any) {
	slog.WarnContext(ctx, "opamp client: "+fmt.Sprintf(format, v...))
}
