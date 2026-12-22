package parity

import (
	"net/http"
	"os"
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
	d.procs[partAnalysis].edit(t, "poll_interval: 100ms}", "poll_interval: 100ms}\nservice_attributes: [app.name]")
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
