package parity

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// edit changes the config file of a process.
func (p *process) edit(t *testing.T, old, replacement string) {
	t.Helper()
	file := p.args[2]
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), old) {
		t.Fatalf("%q is not in %s", old, b)
	}
	if err := os.WriteFile(file, []byte(strings.Replace(string(b), old, replacement, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Main shows the config of an ingestor and an analyzer, without secrets,
// and makes them read their config file again.
func TestInstanceConfigAndReload(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("runs the real binary: not with -short, and the race detector does not see it")
	}
	t.Parallel()
	d := newCluster(t)
	config := func(id string) string {
		_, b := d.call(http.MethodGet, "/config?instance="+id, nil)
		return string(b)
	}
	d.wait("the configs", func() bool {
		return strings.Contains(config("ing-1"), "name: backend") && strings.Contains(config("an-1"), "role: analyzer")
	})
	d.procs[partData].edit(t, "primary: true,", "primary: true, headers: {x-key: top-secret}, timeout: 7s,")
	d.procs[partAnalysis].edit(t, "200ms, poll_interval: 100ms}", "200ms, poll_interval: 100ms}\nservice_attributes: [app.name]")
	for _, id := range []string{"ing-1", "an-1"} {
		code, b := d.call(http.MethodPost, "/cluster/instances/"+id+"/reload", nil)
		if code != http.StatusOK || !strings.Contains(string(b), `"fingerprint":"`) {
			t.Fatalf("reload %s: %d %s", id, code, b)
		}
	}
	d.wait("the new configs", func() bool {
		return strings.Contains(config("ing-1"), "timeout: 7s") && strings.Contains(config("an-1"), "app.name")
	})
	if y := config("ing-1"); strings.Contains(y, "top-secret") || !strings.Contains(y, "x-key") {
		t.Errorf("the config is not redacted:\n%s", y)
	}
	// A bad file changes nothing and Main tells the error.
	d.procs[partData].edit(t, "timeout: 7s", "timeout: soon")
	if code, b := d.call(http.MethodPost, "/cluster/instances/ing-1/reload", nil); code != http.StatusBadRequest ||
		!strings.Contains(string(b), "soon") {
		t.Errorf("a bad file: %d %s", code, b)
	}
	for id, want := range map[string]int{"nope": http.StatusNotFound, "main-1": http.StatusBadRequest} {
		if code := d.code(http.MethodPost, "/cluster/instances/"+id+"/reload", nil); code != want {
			t.Errorf("reload of %s: %d, want %d", id, code, want)
		}
	}
	if code := d.code(http.MethodGet, "/config?instance=nope", nil); code != http.StatusNotFound {
		t.Errorf("config of an unknown instance: %d", code)
	}
}

// Main changes the own logs and metric groups of one process; the others
// keep theirs. After a restart, Main still has the service attributes.
func TestOwnSettingsOfInstances(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("runs the real binary: not with -short, and the race detector does not see it")
	}
	t.Parallel()
	d := newCluster(t)
	var tel struct {
		LogLevel  string `json:"log_level"`
		LogFormat string `json:"log_format"`
	}
	var groups struct {
		Groups []struct {
			Name    string `json:"name"`
			Enabled bool   `json:"enabled"`
		} `json:"groups"`
	}
	on := func(id, group string) bool {
		d.get("/self-metrics?instance="+id, &groups)
		for _, g := range groups.Groups {
			if g.Name == group {
				return g.Enabled
			}
		}
		return false
	}
	for id, group := range map[string]string{"ing-1": "ingest", "an-1": "analyzer"} {
		d.wait("the config of "+id, func() bool { return on(id, group) })
		// The second change keeps the first one.
		for _, b := range []m{{"log_level": "debug"}, {"log_format": "json"}} {
			if code, out := d.call(http.MethodPut, "/self-telemetry?instance="+id, b); code != http.StatusOK {
				t.Fatalf("%s: %d %s", id, code, out)
			}
		}
		if code := d.code(http.MethodPut, "/self-metrics?instance="+id, m{"groups": m{group: false}}); code != http.StatusOK {
			t.Fatalf("%s: groups %d", id, code)
		}
		d.wait("the new settings of "+id, func() bool {
			d.get("/self-telemetry?instance="+id, &tel)
			return tel.LogLevel == "debug" && tel.LogFormat == "json" && !on(id, group)
		})
	}
	d.get("/self-telemetry?instance=ing-2", &tel)
	if tel.LogLevel != "info" || !on("ing-2", "ingest") {
		t.Errorf("ing-2 changed: %+v", tel)
	}
	d.get("/self-telemetry", &tel)
	if tel.LogLevel != "info" {
		t.Errorf("Main changed: %+v", tel)
	}
	if code := d.code(http.MethodPut, "/self-telemetry?instance=ing-1", m{"log_level": "loud"}); code != http.StatusBadRequest {
		t.Errorf("a bad level: %d", code)
	}

	if code := d.code(http.MethodPut, "/settings", m{"service_attributes": []string{"app"}}); code != http.StatusOK {
		t.Fatalf("service attributes: %d", code)
	}
	d.restart(partAPI)
	d.wait("Main to use the attributes again", func() bool { return d.runs("", "service_attributes") })
}

// Main renews the lease of a replay without an end, also after a restart.
func TestReplayLease(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("runs the real binary: not with -short, and the race detector does not see it")
	}
	t.Parallel()
	d := newCluster(t)
	d.send(traces(1, "GET /again"))
	d.captured("GET /again")
	id, _ := d.startReplay()
	lease := filepath.Join(d.shared(), "store", "cmd", "v1", "default", "replay-lease.json")
	renewed := func() string {
		b, _ := os.ReadFile(lease) // not there before the first renewal
		return string(b)
	}
	d.wait("the lease", func() bool { return renewed() != "" })
	d.restart(partAPI)
	old := renewed()
	d.wait("a renewal by the new Main", func() bool { return renewed() != old })
	if r := d.replay(id); r.State != "running" {
		t.Errorf("after the restart of Main: %+v", r)
	}
	if code := d.code(http.MethodPost, "/replays/"+id+"/stop", nil); code != http.StatusOK {
		t.Errorf("stop: %d", code)
	}
}

// Each ingestor numbers its own runs: Main stops the one that the user
// names, and does not guess between two.
func TestRunsWithTheSameID(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("runs the real binary: not with -short, and the race detector does not see it")
	}
	t.Parallel()
	d := newCluster(t)
	load := m{
		"signal": "traces", "otlp": `{"resourceSpans": []}`, "route": "direct",
		"target": m{"destination": "backend"}, "rate": 1, "duration_s": 60,
	}
	states := func() map[string]string {
		var l struct {
			Loads []struct{ Ingestor, State string } `json:"loads"`
		}
		d.get("/loads", &l)
		out := map[string]string{}
		for _, r := range l.Loads {
			out[r.Ingestor] = r.State
		}
		return out
	}
	for _, id := range []string{"ing-1", "ing-2"} {
		if code, b := d.call(http.MethodPost, "/loads?instance="+id, load); code != http.StatusOK {
			t.Fatalf("start on %s: %d %s", id, code, b)
		}
	}
	d.wait("both loads", func() bool { return len(states()) == 2 })
	if code := d.code(http.MethodPost, "/loads/1/stop", nil); code != http.StatusConflict {
		t.Errorf("stop without an instance: %d, want 409", code)
	}
	if code, b := d.call(http.MethodPost, "/loads/1/stop?instance=ing-2", nil); code != http.StatusOK {
		t.Errorf("stop on ing-2: %d %s", code, b)
	}
	d.wait("the stop", func() bool { return states()["ing-2"] == "stopped" })
	if st := states()["ing-1"]; st != "running" {
		t.Errorf("the load of ing-1 is %s, want running", st)
	}
}
