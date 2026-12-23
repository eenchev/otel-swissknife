package e2e

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/semconv"
)

// fileProxy is a proxy with the config file src.
func fileProxy(t *testing.T, src string) (n *node, srv *api.Server, path, base string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "osk.yaml")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	n = start(t, cfg.ResponseMode, cfg.Destinations...)
	srv = &api.Server{Core: &app.Core{
		P: n.p, Receivers: n.recv, Config: cfg, File: config.NewFile(path), Registry: &semconv.Store{},
	}}
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(hs.Close)
	return n, srv, path, hs.URL + "/api/v1"
}

const holeSrc = "receivers:\n  grpc: {listen: 127.0.0.1:0}\n  http: {listen: 127.0.0.1:0}\n" +
	"destinations:\n  - name: hole\n    type: blackhole\n"

// A reload that fails part-way puts the settings back that it changed
// before the failure (docs/config-reload.md).
func TestFailedReloadChangesNothing(t *testing.T) {
	n, srv, path, base := fileProxy(t, holeSrc)
	bad := holeSrc + "  - name: added\n    type: blackhole\nresponse_mode: async\nconfig_file: {autosave: true}\n" +
		"contracts: {registries: [" + filepath.Join(t.TempDir(), "missing") + "]}\n"
	if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := srv.Reload(); err == nil {
		t.Fatal("the reload of a missing registry worked")
	}
	if n.p.Forward.Mode() != config.ModePrimary || len(n.p.Forward.Configs()) != 1 {
		t.Errorf("after a failed reload: mode %s, destinations %+v", n.p.Forward.Mode(), n.p.Forward.Configs())
	}
	// The file on disk stays as the user wrote it.
	if code, _ := postJSON(t, base+"/config/save", map[string]any{}); code != http.StatusConflict {
		t.Errorf("save after a failed reload: %d, want 409", code)
	}
	if b, _ := os.ReadFile(path); string(b) != bad {
		t.Errorf("the file changed:\n%s", b)
	}
}

// Changes at the same time are saved in the order they apply: the file
// has the live config at the end.
func TestConcurrentChangesAutosave(t *testing.T) {
	_, srv, path, base := fileProxy(t, "config_file: {autosave: true}\n"+holeSrc)
	if err := srv.Reload(); err != nil { // turns autosave on
		t.Fatal(err)
	}
	const changes = 12
	var wg sync.WaitGroup
	for i := range changes {
		wg.Go(func() {
			d := config.Destination{Name: fmt.Sprintf("hole-%d", i), Type: config.TypeBlackhole}
			if code, out := postJSON(t, base+"/destinations", d); code != http.StatusOK {
				t.Errorf("add %s: %d %s", d.Name, code, out)
			}
		})
	}
	wg.Wait()
	saved, _ := os.ReadFile(path)
	if n := strings.Count(string(saved), "name: hole-"); n != changes {
		t.Errorf("the file has %d of %d new destinations", n, changes)
	}
	var st fileState
	getJSON(t, base+"/config/file", &st)
	if st.Modified {
		t.Errorf("the file is not the live config: %+v", st.Diff)
	}
}

// The metrics listener and the commands of Main make a handler while the
// UI serves: the start time and the settings must stay.
func TestSecondHandlerKeepsState(t *testing.T) {
	_, srv, _, base := fileProxy(t, holeSrc)
	started := func() string {
		var o struct {
			Started string `json:"started"`
		}
		getJSON(t, base+"/stats/overview", &o)
		return o.Started
	}
	before := started()
	srv.OpsHandler("/metrics")
	if after := started(); after != before || before == "" {
		t.Errorf("started %q, then %q", before, after)
	}
}
