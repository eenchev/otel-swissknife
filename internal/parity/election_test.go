package parity

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// quick are short times for the election: a takeover after 2.1 s.
const quick = "check_interval: 500ms, check_timeout: 200ms, failure_threshold: 3"

// replica starts one replica of Main with leader election. store is its own
// path to the shared storage.
func (d *deployment) replica(id, store string) *process {
	d.t.Helper()
	return d.replicaWith(id, store, "")
}

// replicaWith is replica with more config.
func (d *deployment) replicaWith(id, store, more string) *process {
	d.t.Helper()
	ui := freeAddr(d.t)
	return d.run(id, "http://"+ui, fmt.Sprintf(`
runtime: {role: main}
shared_storage: {type: file, dir: %q, partitions: 2, status_interval: 1s, settings_editors: [anonymous]}
leader_election: {enabled: true, %s, standby: {status: 418, page: "wait for %s", content_type: text/plain}}
ui: {listen: %q}
storage: {instance_id: %s}
captures:
  - {id: all, name: all, signal: traces, persist: true, limits: {max_items: 5000}}
`, store, quick, id, ui, id)+more)
}

// status is the HTTP code and the body of a path of p.
func (d *deployment) status(p *process, path string) (code int, body string) {
	d.t.Helper()
	c, b := request(d.t, http.MethodGet, p.url+path, nil)
	return c, string(b)
}

func (d *deployment) leads(p *process) bool {
	code, _ := d.status(p, "/leaderz")
	return code == http.StatusOK
}

// Two replicas of Main: one serves the UI and the API, the other one only a
// page and its health. The standby leads after a normal stop and after a
// crash of the leader, with the captures of the old leader.
func TestMainFailover(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("runs the real binary: not with -short, and the race detector does not see it")
	}
	t.Parallel()
	d := &deployment{t: t}
	store := filepath.Join(d.shared(), "store")
	a := d.replica("main-a", store)
	d.wait("main-a to lead", func() bool { return d.leads(a) })
	b := d.replica("main-b", store)

	for path, want := range map[string]struct {
		code int
		body string
	}{
		"/":                {http.StatusTeapot, "wait for main-b"},
		"/index.html":      {http.StatusTeapot, "wait for main-b"},
		"/api/v1/captures": {http.StatusTeapot, "standby"},
		"/leaderz":         {http.StatusServiceUnavailable, "standby"},
		"/livez":           {http.StatusOK, "ok"},
		"/readyz":          {http.StatusOK, `"standby":true`},
	} {
		if code, body := d.status(b, path); code != want.code || !strings.Contains(body, want.body) {
			t.Errorf("standby %s: %d %q", path, code, body)
		}
	}
	metrics := func(p *process) string {
		_, body := d.status(p, "/metrics")
		return body
	}
	if m := metrics(b); !strings.Contains(m, "otel_swissknife_leader_leading 0") ||
		!strings.Contains(m, "otel_swissknife_leader_epoch 1") || !strings.Contains(m, "otel_swissknife_build_info") ||
		strings.Contains(m, "otel_swissknife_cluster_") || strings.Contains(m, "otel_swissknife_received_") {
		t.Errorf("metrics of the standby:\n%s", m)
	}
	if m := metrics(a); !strings.Contains(m, "otel_swissknife_leader_leading 1") ||
		!strings.Contains(m, "otel_swissknife_cluster_") {
		t.Errorf("metrics of the leader:\n%s", m)
	}

	// The leader shows both replicas.
	d.api = a.url
	mains := func() map[string]string {
		var in struct {
			Instances []struct {
				Instance string `json:"instance_id"`
				Health   string `json:"health"`
				Details  struct {
					Main struct {
						Standby bool   `json:"standby"`
						Epoch   uint64 `json:"leader_epoch"`
					} `json:"main"`
				} `json:"details"`
			} `json:"instances"`
		}
		d.get("/cluster/instances?role=main&current=true", &in)
		out := map[string]string{}
		for _, i := range in.Instances {
			out[i.Instance] = fmt.Sprintf("%s %t %d", i.Health, i.Details.Main.Standby, i.Details.Main.Epoch)
		}
		return out
	}
	d.wait("both replicas in the registry", func() bool {
		m := mains()
		return m["main-a"] == "up false 1" && m["main-b"] == "up true 0"
	})

	// A capture that is made just before a normal stop is not lost.
	if code, body := d.call(http.MethodPost, "/captures", m{"name": "made", "signal": "logs"}); code >= 300 {
		t.Fatalf("create: %d %s", code, body)
	}
	a.stop()
	start := time.Now()
	d.wait("main-b to lead", func() bool { return d.leads(b) })
	t.Logf("handover after a normal stop: %s", time.Since(start))
	if took := time.Since(start); took > 4*time.Second {
		t.Errorf("the handover took %s", took)
	}
	d.api = b.url
	if _, body := d.call(http.MethodGet, "/captures", nil); !strings.Contains(string(body), `"made"`) {
		t.Errorf("the capture is lost: %s", body)
	}

	// A crash: the lease must expire first.
	d.start(a)
	if d.leads(a) {
		t.Fatal("two leaders")
	}
	if err := b.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	d.wait("main-a to lead again", func() bool { return d.leads(a) })
	t.Logf("takeover after a crash: %s", time.Since(start))
	d.api = a.url
	if _, body := d.call(http.MethodGet, "/captures", nil); !strings.Contains(string(body), `"made"`) {
		t.Errorf("the capture is lost: %s", body)
	}
	d.wait("the epoch of the new leader", func() bool { return mains()["main-a"] == "up false 3" })
}

// breakStore puts a file in place of the folder of the store until the
// returned function runs.
func breakStore(t *testing.T, dir string) (restore func()) {
	t.Helper()
	if err := os.Rename(dir, dir+".away"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := errors.Join(os.Remove(dir), os.Rename(dir+".away", dir)); err != nil {
			t.Fatal(err)
		}
	}
}

// A single Main without leader_election does not elect: it leads at once,
// keeps its UI while the storage fails, and shows nothing about a leader.
func TestSingleMainHasNoElection(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("runs the real binary: not with -short, and the race detector does not see it")
	}
	t.Parallel()
	d := &deployment{t: t}
	store := filepath.Join(d.shared(), "store")
	ui := freeAddr(t)
	a := d.run("main", "http://"+ui, fmt.Sprintf(`
runtime: {role: main}
shared_storage: {type: file, dir: %q, partitions: 2, status_interval: 1s}
ui: {listen: %q}
`, store, ui))
	if !d.leads(a) {
		t.Error("the only Main does not lead when it is ready")
	}
	d.wait("main in the registry", func() bool {
		_, body := d.status(a, "/api/v1/cluster/instances")
		return strings.Contains(body, `"definitions_revision"`)
	})
	for _, path := range []string{"/metrics", "/api/v1/cluster/instances", "/api/v1/self-metrics"} {
		code, body := d.status(a, path)
		if code != http.StatusOK || strings.Contains(body, "leader") || strings.Contains(body, "standby") {
			t.Errorf("%s: %d, with a leader or a standby:\n%s", path, code, body)
		}
	}
	if _, err := os.Stat(filepath.Join(store, "leader")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the storage has a lease: %v", err)
	}
	restore := breakStore(t, store)
	defer restore()
	for end := time.Now().Add(12 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if code, _ := d.status(a, "/"); code == http.StatusServiceUnavailable || !d.leads(a) {
			t.Fatalf("the UI is away while the storage fails: %d", code)
		}
	}
}
