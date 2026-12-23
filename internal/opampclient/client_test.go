package opampclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/open-telemetry/opamp-go/client/types"
	"github.com/open-telemetry/opamp-go/protobufs"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/opamp"
)

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out: %s", what)
}

func startServer(t *testing.T) *opamp.Server {
	t.Helper()
	srv := opamp.New(opamp.Settings{Tokens: []string{"secret"}, MaxAgents: 10})
	if err := srv.Start("127.0.0.1:0", nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Stop(context.Background()) })
	return srv
}

// process is the part of the program that the client calls.
type process struct {
	mu     sync.Mutex
	set    config.DesiredSettings
	calls  int
	fail   error
	sick   string
	config string
}

func (p *process) apply(_ context.Context, d config.DesiredSettings) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if p.fail != nil {
		return p.fail
	}
	p.set, p.config = d, "sections: "+strings.Join(d.Sections(), ",")
	return nil
}

func (p *process) effective(context.Context) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return []byte(p.config), nil
}

func (p *process) ready() (ok bool, reason string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sick == "", p.sick
}

func (p *process) do(fn func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fn()
}

func (p *process) applies() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *process) settings(t *testing.T, endpoint string, store Store) Settings {
	t.Helper()
	st, err := Load(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	return Settings{
		OpAMPClient: config.OpAMPClient{
			Enabled: true, Endpoint: endpoint, Headers: map[string]string{"authorization": "Bearer secret"},
			PollInterval: config.Duration(50 * time.Millisecond),
		},
		Version: "1.2.3", Role: "standalone", Instance: "sk-1",
		Apply: p.apply, Effective: p.effective, Ready: p.ready, Store: store, State: st, InSync: true,
	}
}

func run(t *testing.T, set Settings) *Client {
	t.Helper()
	c, err := Start(set)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(c) })
	return c
}

var stopped sync.Map

// stop stops a client, only one time.
func stop(c *Client) {
	if _, done := stopped.LoadOrStore(c, true); done {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c.Stop(ctx)
}

func agent(srv *opamp.Server, id string) opamp.Agent {
	a, _ := srv.Agent(id)
	return a
}

// remote is the status of the last remote config on the server.
func remote(srv *opamp.Server, id string) opamp.RemoteConfigStatus {
	if st := agent(srv, id).RemoteConfigStatus; st != nil {
		return *st
	}
	return opamp.RemoteConfigStatus{}
}

// The client shows the process on the server, applies a config and
// reports applied or failed. A bad config changes nothing. The next start
// is the same agent and does not get the config again.
func TestClient(t *testing.T) {
	for _, scheme := range []string{"ws", "http"} {
		t.Run(scheme, func(t *testing.T) {
			t.Parallel()
			srv := startServer(t)
			p := &process{config: "from the file"}
			store := NewFileStore(t.TempDir())
			set := p.settings(t, scheme+"://"+srv.Addr()+"/v1/opamp?token=hidden", store)
			c := run(t, set)
			id := set.State.UID
			eventually(t, "the agent with its config", func() bool {
				a := agent(srv, id)
				return a.Connected && len(a.EffectiveConfig) == 1 && a.EffectiveConfig[0].Body == "from the file"
			})
			a := agent(srv, id)
			if a.Name != ServiceName || a.Version != "1.2.3" || !a.AcceptsRemoteConfig || a.AcceptsRestart || !a.Health.Healthy {
				t.Errorf("agent %+v", a)
			}
			eventually(t, "connected", func() bool { return c.Status().Connected })
			if st := c.Status(); strings.Contains(st.Endpoint, "hidden") || st.Config != StatusUnset {
				t.Errorf("status %+v", st)
			}

			send := func(text string) {
				t.Helper()
				if _, err := srv.SetRemoteConfig(id, text); err != nil {
					t.Fatal(err)
				}
			}
			send("response_mode: async\n")
			eventually(t, "applied", func() bool {
				a := agent(srv, id)
				return remote(srv, id).Status == "applied" && remote(srv, id).Current &&
					a.EffectiveConfig[0].Body == "sections: response_mode"
			})
			send("exporters: {debug: {}}\n")
			eventually(t, "failed", func() bool { return remote(srv, id).Status == "failed" })
			if e := remote(srv, id).Error; !strings.Contains(e, "OpenTelemetry Collector") {
				t.Errorf("error %q", e)
			}
			if st := c.Status(); st.Applied != 1 || st.Failed != 1 || st.ConfigError == "" || p.applies() != 1 {
				t.Errorf("status %+v, %d applies", st, p.applies())
			}
			p.do(func() { p.sick = "no destination" })
			eventually(t, "the health", func() bool {
				h := agent(srv, id).Health
				return h != nil && !h.Healthy && h.LastError == "no destination"
			})

			// The server still has the bad config: the kept one stays.
			stop(c)
			eventually(t, "offline", func() bool { return scheme == "http" || !agent(srv, id).Connected })
			next := p.settings(t, set.Endpoint, store)
			if next.State.UID != id || next.State.Config != "response_mode: async\n" {
				t.Errorf("kept state %+v", next.State)
			}
			c = run(t, next)
			eventually(t, "refused again", func() bool { return c.Status().Config == StatusFailed })
			if p.applies() != 1 {
				t.Errorf("%d applies after a restart", p.applies())
			}
			send("response_mode: async\n")
			eventually(t, "applied again", func() bool {
				return remote(srv, id).Status == "applied" && remote(srv, id).Current
			})
		})
	}
}

// An error that can go away: the client tries the same config again.
func TestRetry(t *testing.T) {
	srv := startServer(t)
	p := &process{fail: errors.Join(errors.New("the storage is away"), ErrRetry)}
	set := p.settings(t, "ws://"+srv.Addr()+"/v1/opamp", NewFileStore(""))
	run(t, set)
	id := set.State.UID
	eventually(t, "the agent", func() bool { return agent(srv, id).Connected })
	if _, err := srv.SetRemoteConfig(id, "response_mode: async\n"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "two tries", func() bool { return p.applies() > 1 && remote(srv, id).Status == "failed" })
	p.do(func() { p.fail = nil })
	eventually(t, "applied", func() bool { return remote(srv, id).Status == "applied" })

	n := p.applies()
	p.do(func() { p.fail = errors.New("no") })
	if _, err := srv.SetRemoteConfig(id, "response_mode: primary\n"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "failed", func() bool { return remote(srv, id).Status == "failed" })
	time.Sleep(200 * time.Millisecond)
	// The server can send the config twice, when a message of the agent
	// crosses it. A client that tries again does so each 50 ms.
	if got := p.applies(); got > n+2 {
		t.Errorf("%d tries of a bad config, want 1", got-n)
	}
}

// The headers go only to the server of the config file, and a server that
// is away does not stop the start or the stop.
func TestNotConnected(t *testing.T) {
	leaked := make(chan string, 100)
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		leaked <- r.Header.Get("Authorization")
	}))
	defer other.Close()
	first := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer first.Close()
	for _, url := range []string{
		"ws" + strings.TrimPrefix(first.URL, "http"), first.URL, "ws://127.0.0.1:1", "http://127.0.0.1:1",
	} {
		p := &process{}
		c := run(t, p.settings(t, url, NewFileStore("")))
		eventually(t, url+" fails", func() bool { return c.Status().Failures > 0 })
		if st := c.Status(); st.Connected || st.Error == "" {
			t.Errorf("%s: %+v", url, st)
		}
		start := time.Now()
		stop(c)
		if d := time.Since(start); d > 10*time.Second {
			t.Errorf("%s: the stop took %s", url, d)
		}
	}
	if len(leaked) > 0 {
		t.Errorf("the client followed a redirect with the header %q", <-leaked)
	}
}

// A process that is not ready at the start tells the server when it is.
func TestHealthAfterStart(t *testing.T) {
	t.Parallel()
	srv := startServer(t)
	p := &process{sick: "grpc receiver is not listening"}
	set := p.settings(t, "ws://"+srv.Addr()+"/v1/opamp", NewFileStore(""))
	run(t, set)
	health := func(healthy bool) func() bool {
		return func() bool {
			h := agent(srv, set.State.UID).Health
			return h != nil && h.Healthy == healthy
		}
	}
	eventually(t, "not healthy", health(false))
	p.do(func() { p.sick = "" })
	eventually(t, "healthy", health(true))
}

func TestStartRefuses(t *testing.T) {
	p := &process{}
	set := p.settings(t, "wss://127.0.0.1:1", NewFileStore(""))
	set.TLS.CAFile = "/nope/ca.pem"
	if _, err := Start(set); err == nil || !strings.Contains(err.Error(), "ca.pem") {
		t.Errorf("no CA file: %v", err)
	}
	for _, uid := range []string{"xyz", "0102"} {
		set.State.UID = uid
		if _, err := Start(set); err == nil || !strings.Contains(err.Error(), "instance uid") {
			t.Errorf("uid %q: %v", uid, err)
		}
	}
	var c *Client
	c.Stop(t.Context())
	if st := c.Status(); st.Connected || st.Config != StatusUnset {
		t.Errorf("status before the start: %+v", st)
	}
}

func TestConfigText(t *testing.T) {
	file := func(s string) *protobufs.AgentConfigObject { return &protobufs.AgentConfigObject{Body: []byte(s)} }
	m := &protobufs.AgentConfigMap{ConfigMap: map[string]*protobufs.AgentConfigObject{"a": file("x: 1"), "b": file(" \n")}}
	if s, err := configText(m); s != "x: 1" || err != nil {
		t.Errorf("one file: %q %v", s, err)
	}
	m.ConfigMap["b"] = file("y: 2")
	if _, err := configText(m); err == nil || !strings.Contains(err.Error(), "2 files") {
		t.Errorf("two files: %v", err)
	}
	if s, err := configText(nil); s != "" || err != nil {
		t.Errorf("no file: %q %v", s, err)
	}
}

// The server can give the agent a new identity: the state keeps it.
func TestNewIdentity(t *testing.T) {
	p := &process{}
	store := NewFileStore("")
	c := run(t, p.settings(t, "ws://127.0.0.1:1", store))
	id := make([]byte, 16)
	id[15] = 7
	c.onMessage(t.Context(), &types.MessageData{AgentIdentification: &protobufs.AgentIdentification{NewInstanceUid: id}})
	st, err := store.Load(t.Context())
	if err != nil || st.UID != "00000000-0000-0000-0000-000000000007" || c.Status().InstanceUID != st.UID {
		t.Errorf("state %+v %v", st, err)
	}
}
