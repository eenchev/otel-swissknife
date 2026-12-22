package parity

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/opamp"
)

// remoteAgent waits until the OpAMP server d has one connected agent that
// is good, and returns it.
func (d *deployment) remoteAgent(what string, good func(opamp.Agent) bool) opamp.Agent {
	d.t.Helper()
	var one opamp.Agent
	d.wait(what, func() bool {
		var list struct {
			Agents []opamp.Agent `json:"agents"`
		}
		d.get("/opamp/agents", &list)
		if len(list.Agents) != 1 || !list.Agents[0].Connected {
			return false
		}
		one = opamp.Agent{}
		d.get("/opamp/agents/"+list.Agents[0].ID, &one)
		return good(one)
	})
	return one
}

func remoteIs(status string) func(opamp.Agent) bool {
	return func(a opamp.Agent) bool {
		return a.RemoteConfigStatus != nil && a.RemoteConfigStatus.Current && a.RemoteConfigStatus.Status == status
	}
}

func clientConfig(server *deployment) string {
	return fmt.Sprintf("\nopamp: {client: {enabled: true, endpoint: 'ws://%s/v1/opamp', poll_interval: 1s}}\n", server.opamp)
}

const (
	goodRemote = "response_mode: async\nlimits: {max_attributes: 7}\n"
	badRemote  = "response_mode: primary\nprocessors: [{name: x, type: transform, signal: traces, statements: ['set((']}]\n"
)

// A standalone process takes its settings from an OpAMP server: another
// otel-swissknife. A restart keeps them, also without the server.
func TestOpAMPClientStandalone(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("runs the real binary: not with -short, and the race detector does not see it")
	}
	t.Parallel()
	server := newStandalone(t)
	d := &deployment{t: t}
	ui := freeAddr(t)
	d.api = "http://" + ui
	p := d.run("agent", d.api, fmt.Sprintf(`
ui: {listen: %q}
receivers: {grpc: {disabled: true}, http: {disabled: true}}
storage: {type: file, data_dir: %q}
limits: {max_attributes: 3}
`, ui, t.TempDir())+clientConfig(server))
	a := server.remoteAgent("the agent", func(a opamp.Agent) bool { return len(a.EffectiveConfig) == 1 })
	if a.Name != "otel-swissknife" || !a.AcceptsRemoteConfig {
		t.Errorf("agent %+v", a)
	}
	put := func(text string) int {
		return server.code(http.MethodPut, "/opamp/agents/"+a.ID+"/config", m{"config": text})
	}
	if code := put("exporters: {debug: {}}"); code != http.StatusUnprocessableEntity {
		t.Errorf("a Collector config: %d", code)
	}
	if code := put(goodRemote); code != http.StatusOK {
		t.Fatalf("send: %d", code)
	}
	server.remoteAgent("the applied config", func(a opamp.Agent) bool {
		return remoteIs("applied")(a) && strings.Contains(a.EffectiveConfig[0].Body, "max_attributes: 7")
	})
	put(badRemote)
	bad := server.remoteAgent("the failed config", remoteIs("failed"))
	if !strings.Contains(bad.RemoteConfigStatus.Error, "OTTL") {
		t.Errorf("error %q", bad.RemoteConfigStatus.Error)
	}

	server.procs[partAPI].stop()
	p.stop()
	d.start(p)
	var limits struct {
		Max int `json:"max_attributes"`
	}
	d.get("/limits", &limits)
	if limits.Max != 7 {
		t.Errorf("limits after a restart without the server: %+v", limits)
	}
	if code := d.code(http.MethodPut, "/limits", m{"max_attributes": 1}); code != http.StatusForbidden {
		t.Errorf("a managed section after a restart: %d", code)
	}
	if code := d.code(http.MethodPut, "/duplicates/settings", m{"window": "1m"}); code != http.StatusOK {
		t.Errorf("another section: %d", code)
	}
}

// Only the Main that leads connects: the server sees one agent for the
// whole setup. After a change of the leader, it is the same agent with the
// same config, and the settings of the ingestors stay.
func TestOpAMPClientFailover(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("runs the real binary: not with -short, and the race detector does not see it")
	}
	t.Parallel()
	server := newStandalone(t)
	d := &deployment{t: t}
	store := filepath.Join(d.shared(), "store")
	a := d.replicaWith("main-a", store, clientConfig(server))
	d.wait("main-a to lead", func() bool { return d.leads(a) })
	b := d.replicaWith("main-b", store, clientConfig(server))
	d.api = a.url
	ops := freeAddr(t)
	d.run("ingestor", "http://"+ops, fmt.Sprintf(`
runtime: {role: ingestor}
shared_storage: {type: file, dir: %q, partitions: 2, status_interval: 1s}
receivers: {grpc: {disabled: true}, http: {listen: %q}}
storage: {data_dir: %q, instance_id: ing-1}
telemetry: {metrics: {prometheus: {listen: %q}}}
`, store, freeAddr(t), t.TempDir(), ops))
	mode := func() string {
		var set struct {
			Cluster struct {
				Settings struct {
					Mode string `json:"response_mode"`
				} `json:"settings"`
			} `json:"cluster"`
			Instances []struct {
				State string `json:"state"`
			} `json:"instances"`
		}
		d.get("/cluster/settings", &set)
		if len(set.Instances) != 1 {
			return ""
		}
		return set.Cluster.Settings.Mode + " " + set.Instances[0].State
	}
	d.wait("the ingestor", func() bool { return mode() != "" })

	first := server.remoteAgent("Main as an agent", func(opamp.Agent) bool { return true })
	put := func(text string) {
		t.Helper()
		if code := server.code(http.MethodPut, "/opamp/agents/"+first.ID+"/config", m{"config": text}); code != http.StatusOK {
			t.Fatalf("send: %d", code)
		}
	}
	put(goodRemote)
	server.remoteAgent("the applied config", func(a opamp.Agent) bool {
		return remoteIs("applied")(a) && strings.Contains(a.EffectiveConfig[0].Body, "max_attributes: 7")
	})
	d.wait("the ingestor to apply it", func() bool { return mode() == "async applied" })
	put(badRemote)
	server.remoteAgent("the failed config", remoteIs("failed"))
	put(goodRemote)
	server.remoteAgent("the applied config again", remoteIs("applied"))

	a.stop()
	d.wait("main-b to lead", func() bool { return d.leads(b) })
	d.api = b.url
	next := server.remoteAgent("the same agent", func(x opamp.Agent) bool {
		for _, kv := range x.NonIdentifying {
			if kv.Key == "otel_swissknife.instance" && kv.Value == "main-b" {
				return remoteIs("applied")(x)
			}
		}
		return false
	})
	if next.ID != first.ID {
		t.Errorf("the agent has another id: %s, before %s", next.ID, first.ID)
	}
	d.wait("the settings on main-b", func() bool { return mode() == "async applied" })
	if code := d.code(http.MethodPut, "/limits", m{"max_attributes": 1}); code != http.StatusForbidden {
		t.Errorf("a managed section on the next leader: %d", code)
	}
	if _, body := d.call(http.MethodGet, "/cluster/settings/changes", nil); !strings.Contains(string(body), `"actor":"opamp"`) {
		t.Errorf("the audit: %s", body)
	}
}
