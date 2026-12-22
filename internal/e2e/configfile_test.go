package e2e

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/config"
)

type fileState struct {
	Path     string `json:"path"`
	Writable bool   `json:"writable"`
	Modified bool   `json:"modified"`
	Diff     []struct {
		Op   string `json:"op"`
		Text string `json:"text"`
	} `json:"diff"`
}

func TestSaveAndReloadConfigFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "osk.yaml")
	src := "# my proxy\nreceivers:\n  grpc: {listen: 127.0.0.1:0}\n  http: {listen: 127.0.0.1:0}\n" +
		"destinations:\n  - name: hole\n    type: blackhole\n"
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	n := start(t, cfg.ResponseMode, cfg.Destinations...)
	srv := httptest.NewServer((&api.Server{Core: &app.Core{
		P: n.p, Receivers: n.recv, Config: cfg, Composer: &compose.Sender{P: n.p},
		File: config.NewFile(path),
	}, ReloadEndpoint: &config.ReloadEndpoint{Path: "/-/reload", Method: http.MethodPut}}).Handler())
	t.Cleanup(srv.Close)
	base := srv.URL + "/api/v1"

	// Only a black hole can be added at runtime; endpoints come from the file.
	if code, _ := postJSON(t, base+"/destinations", httpDest("other", "http://127.0.0.1:1")); code != http.StatusForbidden {
		t.Errorf("runtime endpoint: %d, want 403", code)
	}
	var st fileState
	getJSON(t, base+"/config/file", &st)
	if st.Path != path || !st.Writable || st.Modified {
		t.Fatalf("file state %+v", st)
	}
	if code, out := postJSON(t, base+"/destinations", mirror); code != http.StatusOK {
		t.Fatalf("add destination: %d %s", code, out)
	}
	getJSON(t, base+"/config/file", &st)
	if !st.Modified || !hasLine(st, "+", "name: mirror") {
		t.Fatalf("diff does not show the new destination: %+v", st.Diff)
	}

	if code, out := postJSON(t, base+"/config/save", map[string]any{}); code != http.StatusOK {
		t.Fatalf("save: %d %s", code, out)
	}
	saved, _ := os.ReadFile(path)
	if !strings.Contains(string(saved), "# my proxy") || !strings.Contains(string(saved), "name: mirror") {
		t.Errorf("saved file:\n%s", saved)
	}

	// The file is edited by hand: saving is a conflict, reloading applies it.
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _ := postJSON(t, base+"/config/save", map[string]any{}); code != http.StatusConflict {
		t.Errorf("save over a changed file: %d, want 409", code)
	}
	if code, out := postJSON(t, base+"/config/reload", map[string]any{}); code != http.StatusOK {
		t.Fatalf("reload: %d %s", code, out)
	}
	if _, ok := n.p.Forward.Config("mirror"); ok {
		t.Error("reload kept the destination the file does not have")
	}
	if _, ok := n.p.Forward.Config("hole"); !ok {
		t.Error("reload lost the file's destination")
	}
	var logs struct {
		Events []struct{ Kind, Text string } `json:"events"`
	}
	getJSON(t, base+"/stats/logs", &logs)
	if len(logs.Events) != 1 || logs.Events[0].Kind != "reload" {
		t.Errorf("the chart does not mark the reload: %+v", logs.Events)
	}
	// The reload endpoint applies a new destination of the file.
	src = strings.Replace(src, "  - name: hole\n", "  - name: added\n    endpoint: http://127.0.0.1:1\n  - name: hole\n", 1)
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := sendJSON(t, http.MethodPut, srv.URL+"/-/reload", nil); code != http.StatusOK {
		t.Fatalf("reload endpoint: %d %s", code, out)
	}
	if c := n.p.Forward.Configs(); len(c) != 2 || c[0].Name != "added" {
		t.Errorf("the reload endpoint did not add the destination in the file order: %+v", c)
	}
	getJSON(t, base+"/config/file", &st)
	if st.Modified {
		t.Errorf("modified after a reload: %+v", st.Diff)
	}
	if code, _ := postJSON(t, srv.URL+"/-/reload", nil); code != http.StatusMethodNotAllowed {
		t.Errorf("reload with another method: %d", code)
	}
}

var mirror = config.Destination{Name: "mirror", Type: config.TypeBlackhole}

func hasLine(st fileState, op, text string) bool {
	for _, l := range st.Diff {
		if l.Op == op && strings.Contains(l.Text, text) {
			return true
		}
	}
	return false
}

func TestAutosave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "osk.yaml")
	src := "receivers:\n  grpc: {listen: 127.0.0.1:0}\n  http: {listen: 127.0.0.1:0}\n" +
		"destinations:\n  - name: hole\n    type: blackhole\n"
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	n := start(t, cfg.ResponseMode, cfg.Destinations...)
	srv := httptest.NewServer((&api.Server{Core: &app.Core{
		P: n.p, Receivers: n.recv, Config: cfg, Composer: &compose.Sender{P: n.p},
		File: config.NewFile(path),
	}}).Handler())
	t.Cleanup(srv.Close)
	base := srv.URL + "/api/v1"
	read := func() string {
		b, _ := os.ReadFile(path)
		return string(b)
	}

	// Off by default: an edit stays unsaved.
	if code, out := postJSON(t, base+"/destinations", mirror); code != http.StatusOK {
		t.Fatalf("add destination: %d %s", code, out)
	}
	if strings.Contains(read(), "mirror") {
		t.Fatal("saved without autosave")
	}
	// Turning it on saves at once, the setting included.
	if code, out := putJSON(t, base+"/config/autosave", map[string]bool{"enabled": true}); code != http.StatusOK {
		t.Fatalf("autosave on: %d %s", code, out)
	}
	if f := read(); !strings.Contains(f, "name: mirror") || !strings.Contains(f, "autosave: true") {
		t.Fatalf("after turning autosave on:\n%s", f)
	}
	// From now on every edit is written.
	if code, out := deleteReq(t, base+"/destinations/mirror"); code != http.StatusOK {
		t.Fatalf("remove destination: %d %s", code, out)
	}
	if strings.Contains(read(), "mirror") {
		t.Errorf("removal not autosaved:\n%s", read())
	}
	var st fileState
	getJSON(t, base+"/config/file", &st)
	if st.Modified {
		t.Errorf("still modified after autosave: %+v", st.Diff)
	}
}

func TestDownloadConfigFileRedactsSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "osk.yaml")
	src := "# my proxy\nreceivers:\n  grpc: {listen: 127.0.0.1:0}\n  http: {listen: 127.0.0.1:0}\n" +
		"destinations:\n  - name: hole\n    type: blackhole\n" +
		"  - name: main\n    endpoint: http://127.0.0.1:1\n    protocol: http/protobuf\n" +
		"    headers: {authorization: Bearer top-secret}\n"
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	n := start(t, cfg.ResponseMode, cfg.Destinations...)
	srv := httptest.NewServer((&api.Server{Core: &app.Core{
		P: n.p, Receivers: n.recv, Config: cfg, Composer: &compose.Sender{P: n.p},
		File: config.NewFile(path),
	}}).Handler())
	t.Cleanup(srv.Close)
	base := srv.URL + "/api/v1"
	if code, out := postJSON(t, base+"/destinations", mirror); code != http.StatusOK {
		t.Fatalf("add destination: %d %s", code, out)
	}

	resp, err := http.Get(base + "/config/file/download")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Disposition") != `attachment; filename="osk.yaml"` {
		t.Fatalf("download: %d %q", resp.StatusCode, resp.Header.Get("Content-Disposition"))
	}
	got := string(body)
	if strings.Contains(got, "top-secret") || !strings.Contains(got, "authorization: <redacted>") ||
		!strings.Contains(got, "# my proxy") || !strings.Contains(got, "name: mirror") {
		t.Errorf("download:\n%s", got)
	}
	var st fileState
	getJSON(t, base+"/config/file", &st)
	for _, l := range st.Diff {
		if strings.Contains(l.Text, "top-secret") {
			t.Errorf("diff shows a secret: %q", l.Text)
		}
	}
	saved, _ := os.ReadFile(path)
	if !strings.Contains(string(saved), "top-secret") {
		t.Error("the file on disk must keep the secret")
	}
}
