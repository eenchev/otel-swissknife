package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

// desiredIngestor is an ingestor that applies the desired settings and
// publishes what it applied.
type desiredIngestor struct {
	srv *api.Server
	n   *node
	app *cluster.Applier
	pub *registry.Publisher
}

func newDesiredIngestor(t *testing.T, sh *shared, ds *cluster.DesiredStore) *desiredIngestor {
	t.Helper()
	dests := []config.Destination{{Name: "sink", Type: config.TypeBlackhole}, {Name: "sink2", Type: config.TypeBlackhole}}
	cfg := config.Default()
	cfg.Receivers.GRPC.Listen, cfg.Receivers.HTTP.Listen = "127.0.0.1:0", "127.0.0.1:0"
	cfg.Destinations = dests
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	d := &desiredIngestor{}
	d.n = startWith(t, "primary", func(s *api.Server) { s.Config, d.srv = cfg, s }, cfg.Destinations...)
	d.app = &cluster.Applier{Store: ds, Instance: "ing-a", Apply: d.srv.ApplyDesired}
	pub, err := registry.NewPublisher(sh.st, d.status(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pub.Close(context.Background()) })
	d.pub = pub
	return d
}

func (d *desiredIngestor) status() registry.Status {
	st := d.app.State()
	det := &cluster.IngestorDetails{
		Receivers:    []cluster.Receiver{{Kind: "grpc", Running: true}, {Kind: "http", Running: true}},
		Destinations: []cluster.Destination{{Name: "sink"}, {Name: "sink2"}},
		Desired:      &st,
	}
	b, err := json.Marshal(cluster.Details{Ingestor: det})
	if err != nil {
		panic(err)
	}
	return registry.Status{
		Tenant: "default", Instance: "ing-a", Role: "ingestor", Boot: "b1", Started: time.Now().Add(-time.Hour),
		Live: true, Ready: true, State: registry.StateReady, Details: b,
	}
}

// step applies the settings and publishes the result.
func (d *desiredIngestor) step(t *testing.T) {
	t.Helper()
	if err := d.app.Step(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	d.pub.Update(d.status())
}

type settingsAnswer struct {
	Cluster   cluster.Desired       `json:"cluster"`
	Instances []cluster.Convergence `json:"instances"`
	Editor    bool                  `json:"editor"`
	Traffic   bool                  `json:"traffic_editor"`
}

// waitState waits until Main shows the state of ing-a.
func waitState(t *testing.T, url, state string) cluster.Convergence {
	t.Helper()
	var c cluster.Convergence
	eventually(t, "ing-a "+state, func() bool {
		var a settingsAnswer
		if getStatus(t, url, &a) != http.StatusOK || len(a.Instances) != 1 {
			return false
		}
		c = a.Instances[0]
		return c.State == state
	})
	return c
}

// Main publishes desired settings; the ingestor applies them all or
// nothing, and Main shows applied, pending and rejected.
func TestDesiredSettings(t *testing.T) {
	sh := newShared(t)
	ds, err := cluster.NewDesiredStore(sh.st, "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	ing := newDesiredIngestor(t, sh, ds)
	var mainSrv *api.Server
	ts := mainAPI(t, sh, func(s *api.Server) {
		mainSrv, s.Desired = s, ds
		s.Config.SharedStorage = &config.SharedStorage{SettingsEditors: []string{"anonymous"}}
	})
	base := ts.URL + "/api/v1/cluster/settings"

	// Cluster-wide: the response mode. A bad processor is refused on Main.
	code, out := putJSON(t, base, map[string]any{"version": 0, "settings": map[string]any{"processors": []map[string]any{
		{"name": "p", "type": "transform", "signal": "traces", "statements": []string{"set(("}},
	}}})
	if code != http.StatusBadRequest {
		t.Fatalf("bad processor: %d %s", code, out)
	}
	code, out = putJSON(t, base, map[string]any{"version": 0, "settings": map[string]any{"response_mode": "async"}})
	if code != http.StatusOK {
		t.Fatalf("publish: %d %s", code, out)
	}
	if c := waitState(t, base, cluster.ConvPending); c.WantCluster != 1 || c.Applied.Revision != cluster.RevisionNone {
		t.Fatalf("pending: %+v", c)
	}
	ing.step(t)
	var pub cluster.Desired
	if err := json.Unmarshal(out, &pub); err != nil {
		t.Fatal(err)
	}
	if c := waitState(t, base, cluster.ConvApplied); c.Applied.Revision != pub.Revision || c.WantRevision != pub.Revision {
		t.Fatalf("applied: %+v, published %s", c, pub.Revision)
	}
	if m := ing.srv.P.Forward.Mode(); m != config.ModeAsync {
		t.Fatalf("mode %s", m)
	}
	if code, _ := putJSON(t, base, map[string]any{"version": 0, "settings": map[string]any{}}); code != http.StatusConflict {
		t.Fatalf("stale version: %d", code)
	}

	// Overrides of one ingestor: switches need a traffic editor.
	off := map[string]any{"version": 0, "settings": map[string]any{
		"receivers":    map[string]any{"http": map[string]any{"disabled": true}},
		"destinations": map[string]any{"sink2": map[string]any{"disabled": true, "timeout": "3s"}},
	}}
	if code, _ := putJSON(t, base+"/ing-a", off); code != http.StatusForbidden {
		t.Fatalf("not a traffic editor: %d", code)
	}
	mainSrv.Config.SharedStorage.TrafficEditors = []string{"anonymous"}
	unknown := map[string]any{"version": 0, "settings": map[string]any{
		"destinations": map[string]any{"nope": map[string]any{"timeout": "3s"}},
	}}
	if code, _ := putJSON(t, base+"/ing-a", unknown); code != http.StatusBadRequest {
		t.Fatalf("unknown destination: %d", code)
	}
	if code, out := putJSON(t, base+"/ing-a", off); code != http.StatusOK {
		t.Fatalf("overrides: %d %s", code, out)
	}
	ing.step(t)
	var own cluster.Desired
	if code := getStatus(t, base+"/ing-a", &own); code != http.StatusOK {
		t.Fatalf("get the overrides: %d", code)
	}
	if c := waitState(t, base, cluster.ConvApplied); own.Revision == pub.Revision || c.Applied.Revision != own.Revision {
		t.Fatalf("applied overrides: %+v, want %s", c, own.Revision)
	}
	if !ing.srv.Receivers.Config(receiver.HTTP).Disabled {
		t.Error("the http receiver must be off")
	}
	i := slices.IndexFunc(ing.srv.P.Forward.Configs(), func(d config.Destination) bool { return d.Name == "sink2" })
	if d := ing.srv.P.Forward.Configs()[i]; !d.Disabled || d.Timeout.D() != 3*time.Second {
		t.Errorf("sink2: %+v", d)
	}

	// A version that the ingestor cannot apply (written past the checks of
	// Main) is rejected: the previous settings stay, and Main shows it.
	bad := config.DesiredSettings{Processors: &[]config.Processor{{
		Name: "p", Type: "transform", Signal: "traces",
		Statements: []string{"set(("},
	}}}
	if _, err := ds.Write(t.Context(), "", 1, bad, "test", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	ing.step(t)
	c := waitState(t, base, cluster.ConvRejected)
	if c.Error == "" || ing.srv.P.Forward.Mode() != config.ModeAsync || !ing.srv.Receivers.Config(receiver.HTTP).Disabled {
		t.Fatalf("rejected: %+v, mode %s", c, ing.srv.P.Forward.Mode())
	}

	var chs []cluster.Change
	if code := getStatus(t, base+"/changes", &chs); code != http.StatusOK || len(chs) != 3 {
		t.Fatalf("changes %d %+v", code, chs)
	}
	if chs[1].Actor != "anonymous" || chs[1].Instance != "ing-a" || !strings.HasPrefix(chs[1].Fields[0], "destinations.") {
		t.Errorf("change of the overrides: %+v", chs[1])
	}
}

// On Main, a redact of a PII finding publishes the chain of the ingestors
// with the step: it never removes a step of their config files.
func TestMainRedactsPII(t *testing.T) {
	sh := newShared(t)
	ds, err := cluster.NewDesiredStore(sh.st, "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	ls, err := cluster.NewLiveStore(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	ing := newDesiredIngestor(t, sh, ds)
	mainWith := func(editors ...string) string {
		return mainAPI(t, sh, func(s *api.Server) {
			s.Desired, s.Live = ds, cluster.NewLiveView(ls, time.Millisecond, time.Minute)
			s.Config.SharedStorage = &config.SharedStorage{SettingsEditors: editors}
		}).URL + "/api/v1/pii/redact"
	}
	url := mainWith("anonymous")
	target := map[string]any{"signal": "traces", "where": "span", "key": "user.email", "kind": "email"}
	redact := func(url string, want int) redactResult {
		t.Helper()
		var got redactResult
		code, out := postJSON(t, url, target)
		if code != want {
			t.Fatalf("redact: %d %s, want %d", code, out, want)
		}
		_ = json.Unmarshal(out, &got)
		return got
	}

	redact(url, http.StatusConflict) // no ingestor shows its transforms

	own := []config.Processor{{
		Name: "own", Type: "transform", Signal: "traces",
		Statements: []string{`set(attributes["x"], "1")`},
	}}
	if err := ing.n.p.SetProcessors(own); err != nil {
		t.Fatal(err)
	}
	publish := func(id string, parts map[string]json.RawMessage) {
		t.Helper()
		if err := ls.Publish(t.Context(), &cluster.Live{Instance: id, Boot: "b1", Updated: time.Now(), Pipeline: parts}); err != nil {
			t.Fatal(err)
		}
	}
	publish("ing-a", ing.srv.PipelineParts())
	publish("ing-b", map[string]json.RawMessage{"processors": json.RawMessage(`{"processors":[]}`)})
	time.Sleep(5 * time.Millisecond) // the view of Main keeps the records for 1 ms
	redact(url, http.StatusConflict) // the ingestors differ
	publish("ing-b", ing.srv.PipelineParts())
	time.Sleep(5 * time.Millisecond)

	redact(mainWith(), http.StatusForbidden)
	if got := redact(url, http.StatusOK); !got.Added || got.Revision == "" || len(got.Processors) != 2 {
		t.Fatalf("redact: %+v", got)
	}
	ing.step(t)
	rev := ing.app.State().Revision
	if got := ing.n.p.Processors().Config(); len(got) != 2 || got[0].Name != "own" || got[1].Name != "redact email in span user.email" {
		t.Fatalf("the ingestor has %+v", got)
	}
	if got := redact(url, http.StatusOK); got.Added || got.Revision != rev {
		t.Errorf("a second redact: %+v", got)
	}
	target["kind"] = "x"
	redact(url, http.StatusBadRequest)
}

// On Main, the receiver and destination routes change the overrides of one
// ingestor.
func TestMainEditsIngestor(t *testing.T) {
	sh := newShared(t)
	ds, err := cluster.NewDesiredStore(sh.st, "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	ls, err := cluster.NewLiveStore(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	ing := newDesiredIngestor(t, sh, ds)
	mainWith := func(ss *config.SharedStorage) string {
		return mainAPI(t, sh, func(s *api.Server) {
			s.Desired, s.Live = ds, cluster.NewLiveView(ls, time.Millisecond, time.Minute)
			s.Config.SharedStorage = ss
		}).URL + "/api/v1"
	}
	url := mainWith(&config.SharedStorage{TrafficEditors: []string{"anonymous"}})
	do := func(want, code int, out []byte) {
		t.Helper()
		if code != want {
			t.Fatalf("%d %s, want %d", code, out, want)
		}
	}
	post := func(want int, path string, body any) {
		t.Helper()
		code, out := postJSON(t, url+path, body)
		do(want, code, out)
	}
	put := func(want int, path string, body any) {
		t.Helper()
		code, out := putJSON(t, url+path, body)
		do(want, code, out)
	}
	del := func(want int, path string) {
		t.Helper()
		code, out := deleteReq(t, url+path)
		do(want, code, out)
	}
	publish := func(id string) {
		t.Helper()
		if err := ls.Publish(t.Context(), &cluster.Live{
			Instance: id, Boot: "b1", Updated: time.Now(), Pipeline: ing.srv.PipelineParts(),
		}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond) // the view of Main keeps the records for 1 ms
	}
	step := func() { t.Helper(); ing.step(t); publish("ing-a") }
	dest := func(name string) config.Destination {
		t.Helper()
		d, ok := ing.srv.P.Forward.Config(name)
		if !ok {
			t.Fatalf("no destination %s", name)
		}
		return d
	}

	post(http.StatusNotFound, "/destinations/sink/disable", nil) // no ingestor runs
	publish("ing-a")
	readOnly := mainWith(&config.SharedStorage{SettingsEditors: []string{"anonymous"}})
	if code, _ := postJSON(t, readOnly+"/destinations/sink/disable", nil); code != http.StatusForbidden {
		t.Fatalf("a settings editor switches a destination: %d", code)
	}

	eventually(t, "Main to read the status of ing-a", func() bool {
		var page struct {
			Instances []cluster.Instance `json:"instances"`
		}
		getJSON(t, url+"/cluster/instances?instance=ing-a", &page)
		return len(page.Instances) > 0 && page.Instances[0].Details != nil && page.Instances[0].Details.Ingestor != nil
	})
	post(http.StatusOK, "/destinations/sink2/disable", nil)
	put(http.StatusOK, "/destinations/sink2", map[string]any{"type": "blackhole", "disabled": true, "primary": true, "timeout": "2s"})
	post(http.StatusForbidden, "/destinations", map[string]any{"name": "x", "endpoint": "http://x:1"})
	post(http.StatusOK, "/destinations", map[string]any{"name": "hole", "type": "blackhole"})
	post(http.StatusBadRequest, "/destinations", map[string]any{"name": "hole", "type": "blackhole"})
	// Changes one after the other, before the ingestor applies the first.
	put(http.StatusOK, "/destinations/hole", map[string]any{"type": "blackhole", "faults": map[string]any{"error_percent": 5}})
	put(http.StatusOK, "/destinations/hole", map[string]any{"type": "blackhole"})
	post(http.StatusBadRequest, "/destinations", map[string]any{"name": "sink", "type": "blackhole"})
	put(http.StatusForbidden, "/destinations/sink", map[string]any{"endpoint": "http://x:1"})
	put(http.StatusBadRequest, "/destinations/sink", map[string]any{"type": "blackhole", "signals": []string{"smells"}})
	post(http.StatusNotFound, "/destinations/none/disable", nil)
	post(http.StatusNotFound, "/destinations/sink/explode", nil)
	step()
	if d := dest("sink2"); !d.Disabled || !d.Primary || d.Timeout.D() != 2*time.Second || dest("sink").Primary {
		t.Fatalf("sink2 %+v, sink %+v", d, dest("sink"))
	}
	if f := dest("hole").Faults; f != nil && f.ErrorPercent != 0 {
		t.Fatalf("the faults are still there: %+v", f)
	}
	// A primary black hole takes over from the other override.
	put(http.StatusOK, "/destinations/hole", map[string]any{"type": "blackhole", "primary": true})
	step()
	if !dest("hole").Primary || dest("sink2").Primary {
		t.Fatal("the primary did not move")
	}
	del(http.StatusBadRequest, "/destinations/sink")
	del(http.StatusOK, "/destinations/hole")
	// The ingestor still shows it: a change must not come back as an
	// override of a destination that is not there.
	post(http.StatusNotFound, "/destinations/hole/disable", nil)
	put(http.StatusNotFound, "/destinations/hole", map[string]any{"type": "blackhole", "timeout": "3s"})
	step()
	if _, ok := ing.srv.P.Forward.Config("hole"); ok {
		t.Fatal("the black hole is still there")
	}

	put(http.StatusOK, "/receivers/http", map[string]any{"max_request_mib": 9})
	put(http.StatusOK, "/receivers/http", map[string]any{"max_request_mib": 3, "cors": map[string]any{"allowed_origins": []string{"*"}}})
	post(http.StatusOK, "/receivers/grpc/disable", nil)
	put(http.StatusForbidden, "/receivers/http", map[string]any{"listen": "127.0.0.1:1"})
	post(http.StatusNotFound, "/receivers/kafka/disable", nil)
	post(http.StatusNotFound, "/receivers/smoke/disable", nil)
	post(http.StatusNotFound, "/receivers/http/explode", nil)
	step()
	if l := ing.srv.Receivers.Config(receiver.HTTP); l.MaxRequestMiB != 3 || l.CORS == nil || l.Disabled {
		t.Fatalf("http receiver %+v", l)
	}
	if !ing.srv.Receivers.Config(receiver.GRPC).Disabled {
		t.Fatal("the gRPC receiver is on")
	}

	// With two ingestors, the change must name one.
	publish("ing-b")
	post(http.StatusBadRequest, "/destinations/sink/disable", nil)
	post(http.StatusOK, "/destinations/sink/disable?instance=ing-a", nil)
}

type redactResult struct {
	Added      bool               `json:"added"`
	Processors []config.Processor `json:"processors"`
	Revision   string
}

// Without editors, the settings are read-only.
func TestDesiredSettingsReadOnly(t *testing.T) {
	sh := newShared(t)
	ds, err := cluster.NewDesiredStore(sh.st, "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	ts := mainAPI(t, sh, func(s *api.Server) { s.Desired = ds })
	var a settingsAnswer
	if code := getStatus(t, ts.URL+"/api/v1/cluster/settings", &a); code != http.StatusOK || a.Editor || a.Traffic {
		t.Fatalf("view %d %+v", code, a)
	}
	code, _ := putJSON(t, ts.URL+"/api/v1/cluster/settings", map[string]any{"version": 0, "settings": map[string]any{}})
	if code != http.StatusForbidden {
		t.Fatalf("no editor: %d", code)
	}
	// A standalone process has no desired settings.
	n := start(t, "primary")
	if code := getStatus(t, n.api.URL+"/api/v1/cluster/settings", &a); code != http.StatusNotFound {
		t.Fatalf("standalone: %d", code)
	}
}

// On Main, the Transforms, Sampling and answer-mode pages publish the
// cluster-wide desired settings: the ingestors apply them.
func TestMainPagesPublishSettings(t *testing.T) {
	sh := newShared(t)
	ds, err := cluster.NewDesiredStore(sh.st, "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	ls, err := cluster.NewLiveStore(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	ing := newDesiredIngestor(t, sh, ds)
	editors := []string{}
	ts := mainAPI(t, sh, func(s *api.Server) {
		s.Desired, s.Live = ds, cluster.NewLiveView(ls, time.Millisecond, time.Minute)
		s.Config.SharedStorage = &config.SharedStorage{SettingsEditors: editors}
	})
	procs := map[string]any{"processors": []map[string]any{
		{"name": "p", "type": "transform", "signal": "traces", "statements": []string{`set(attributes["x"], "1")`}},
	}}
	if code, out := putJSON(t, ts.URL+"/api/v1/processors", procs); code != http.StatusForbidden {
		t.Fatalf("not an editor: %d %s", code, out)
	}
	ts = mainAPI(t, sh, func(s *api.Server) {
		s.Desired, s.Live = ds, cluster.NewLiveView(ls, time.Millisecond, time.Minute)
		s.Config.SharedStorage = &config.SharedStorage{SettingsEditors: []string{"anonymous"}}
	})
	bad := map[string]any{"processors": []map[string]any{
		{"name": "p", "type": "transform", "signal": "traces", "statements": []string{"set(("}},
	}}
	if code, _ := putJSON(t, ts.URL+"/api/v1/processors", bad); code != http.StatusBadRequest {
		t.Fatalf("bad processor: %d", code)
	}
	if code, out := putJSON(t, ts.URL+"/api/v1/processors", procs); code != http.StatusOK ||
		!strings.Contains(string(out), `"name":"p"`) {
		t.Fatalf("processors on Main: %d %s", code, out)
	}
	smp := map[string]any{"head": map[string]any{"sampling_percentage": 50}}
	if code, out := putJSON(t, ts.URL+"/api/v1/sampling", smp); code != http.StatusOK {
		t.Fatalf("sampling on Main: %d %s", code, out)
	}
	if code, out := putJSON(t, ts.URL+"/api/v1/settings", map[string]any{"response_mode": "async"}); code != http.StatusOK {
		t.Fatalf("answer mode on Main: %d %s", code, out)
	}
	// Three versions, each keeps the fields of the one before.
	cur, _, err := ds.Read(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if cur.Version != 3 || cur.Settings.Processors == nil || len(*cur.Settings.Processors) != 1 ||
		cur.Settings.Sampling == nil || cur.Settings.ResponseMode == nil || *cur.Settings.ResponseMode != "async" {
		t.Fatalf("desired %+v", cur)
	}
	ing.step(t)
	if got := ing.n.p.Forward.Mode(); got != "async" {
		t.Errorf("the ingestor answer mode is %q", got)
	}
	if got := ing.n.p.Processors().Config(); len(got) != 1 || got[0].Name != "p" {
		t.Errorf("the ingestor processors %+v", got)
	}
	if ing.n.p.Sampler() == nil {
		t.Error("the ingestor has no sampling")
	}
	changes, err := ds.Changes(t.Context(), 10, time.Now())
	if err != nil || len(changes) != 3 || changes[0].Actor != "anonymous" {
		t.Fatalf("audit %+v %v", changes, err)
	}
}
