package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

// fakeIngestor publishes a status, answers the preflights with its check
// and applies the settings with the same check: like an ingestor whose
// code does not know the async answer mode (an older version).
type fakeIngestor struct {
	id  string
	pub *registry.Publisher
	val *cluster.Validator
	app *cluster.Applier

	mu     sync.Mutex
	refuse string // an answer mode that this ingestor refuses
	off    bool   // cluster.settings.enabled: false
}

func (f *fakeIngestor) check(c, _ config.DesiredSettings) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c.ResponseMode != nil && *c.ResponseMode == f.refuse {
		return "fp-" + f.refuse, errors.New("this version has no answer mode " + f.refuse)
	}
	return "fp", nil
}

func (f *fakeIngestor) setRefuse(m string) {
	f.mu.Lock()
	f.refuse = m
	f.mu.Unlock()
}

func newFakeIngestor(t *testing.T, sh *shared, ds *cluster.DesiredStore, pf *cluster.PreflightStore,
	id, refuse string,
) *fakeIngestor {
	t.Helper()
	f := &fakeIngestor{id: id, refuse: refuse}
	f.val = &cluster.Validator{Store: pf, Desired: ds, Instance: id, Boot: "b1", AppVersion: "1.0", Check: f.check}
	f.app = &cluster.Applier{Store: ds, Instance: id, Apply: func(c, o config.DesiredSettings) error {
		_, err := f.check(c, o)
		return err
	}}
	pub, err := registry.NewPublisher(sh.st, f.status(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pub.Close(context.Background()) })
	f.pub = pub
	return f
}

func (f *fakeIngestor) status() registry.Status {
	st := f.app.State()
	b, err := json.Marshal(cluster.Details{Ingestor: &cluster.IngestorDetails{Desired: &st, SettingsDisabled: f.off}})
	if err != nil {
		panic(err)
	}
	return registry.Status{
		Tenant: "default", Instance: f.id, Role: "ingestor", Boot: "b1", Started: time.Now().Add(-time.Hour),
		Live: true, Ready: true, State: registry.StateReady, Details: b,
	}
}

// run answers the preflights until the test ends.
func (f *fakeIngestor) run(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.val.Run(ctx, 20*time.Millisecond); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
}

// applyNow applies the published settings and publishes the status.
func (f *fakeIngestor) applyNow(t *testing.T) {
	t.Helper()
	if err := f.app.Step(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	f.pub.Update(f.status())
}

type preflightAnswer struct {
	Error     string            `json:"error"`
	Preflight cluster.Preflight `json:"preflight"`
}

func preflightMain(t *testing.T, sh *shared, timeout time.Duration) (string, *cluster.DesiredStore, *cluster.PreflightStore) {
	t.Helper()
	ds, err := cluster.NewDesiredStore(sh.st, "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	pf, err := cluster.NewPreflightStore(sh.st, "default", "ingestor")
	if err != nil {
		t.Fatal(err)
	}
	ts := mainAPI(t, sh, func(s *api.Server) {
		s.Desired, s.Preflight = ds, pf
		s.Config.Cluster.Settings = config.ClusterSettings{Editors: []string{"anonymous"}, PreflightTimeout: config.Duration(timeout)}
	})
	return ts.URL + "/api/v1/cluster/settings", ds, pf
}

func waitMembers(t *testing.T, url string, n int) {
	t.Helper()
	eventually(t, "the ingestors in the registry", func() bool {
		var a settingsAnswer
		return getStatus(t, url, &a) == http.StatusOK && len(a.Instances) == n
	})
}

// One ingestor rejects the candidate: Main publishes nothing and names
// it; publish anyway is audited and the convergence stays truthful.
func TestPreflightRejectAndPublishAnyway(t *testing.T) {
	sh := newShared(t)
	url, ds, pf := preflightMain(t, sh, 5*time.Second)
	a := newFakeIngestor(t, sh, ds, pf, "ing-a", "")
	b := newFakeIngestor(t, sh, ds, pf, "ing-b", "async")
	a.run(t)
	b.run(t)
	waitMembers(t, url, 2)

	body := map[string]any{"version": 0, "settings": map[string]any{"response_mode": "async"}}
	code, out := putJSON(t, url, body)
	var ans preflightAnswer
	if err := json.Unmarshal(out, &ans); err != nil {
		t.Fatal(err)
	}
	if code != http.StatusUnprocessableEntity || ans.Preflight.Passed || len(ans.Preflight.Members) != 2 {
		t.Fatalf("one rejects: %d %s", code, out)
	}
	for _, m := range ans.Preflight.Members {
		want := map[string]string{"ing-a": cluster.PreflightOK, "ing-b": cluster.PreflightRejected}[m.Instance]
		if m.State != want || m.AppVersion != "1.0" || m.Fingerprint == "" {
			t.Errorf("member %+v", m)
		}
	}
	if cur, _, _ := ds.Read(t.Context(), ""); cur.Version != 0 {
		t.Fatalf("published after a failed preflight: %+v", cur)
	}

	// Publish anyway: audited with the failing ingestor.
	body["force"], body["preflight"] = true, ans.Preflight.ID
	if code, out := putJSON(t, url, body); code != http.StatusOK {
		t.Fatalf("publish anyway: %d %s", code, out)
	}
	ch, err := ds.Changes(t.Context(), 10, time.Now())
	if err != nil || len(ch) != 1 || !ch[0].Forced || ch[0].Preflight != ans.Preflight.ID ||
		len(ch[0].Failing) != 1 || !strings.HasPrefix(ch[0].Failing[0], "ing-b") {
		t.Fatalf("audit %+v %v", ch, err)
	}
	a.applyNow(t)
	b.applyNow(t)
	c := waitStateOf(t, url, "ing-b", cluster.ConvRejected)
	if !strings.Contains(c.Error, "no answer mode async") {
		t.Errorf("ing-b %+v", c)
	}
	waitStateOf(t, url, "ing-a", cluster.ConvApplied)
}

// waitStateOf waits until Main shows the state of one ingestor.
func waitStateOf(t *testing.T, url, id, state string) cluster.Convergence {
	t.Helper()
	var got cluster.Convergence
	eventually(t, id+" "+state, func() bool {
		var a settingsAnswer
		if getStatus(t, url, &a) != http.StatusOK {
			return false
		}
		for _, c := range a.Instances {
			if c.Instance == id && c.State == state {
				got = c
				return true
			}
		}
		return false
	})
	return got
}

// An ingestor that does not answer times out: nothing is published.
func TestPreflightTimeout(t *testing.T) {
	sh := newShared(t)
	url, ds, pf := preflightMain(t, sh, 300*time.Millisecond)
	a := newFakeIngestor(t, sh, ds, pf, "ing-a", "")
	newFakeIngestor(t, sh, ds, pf, "ing-slow", "") // registered, never answers
	a.run(t)
	waitMembers(t, url, 2)
	code, out := putJSON(t, url, map[string]any{"version": 0, "settings": map[string]any{"response_mode": "async"}})
	var ans preflightAnswer
	_ = json.Unmarshal(out, &ans)
	if code != http.StatusUnprocessableEntity || !strings.Contains(ans.Error, "ing-slow (timed_out)") {
		t.Fatalf("timeout: %d %s", code, out)
	}
	if code, out := putJSON(t, url, map[string]any{"version": 0, "settings": map[string]any{}}); code !=
		http.StatusUnprocessableEntity {
		t.Fatalf("still a member that does not answer: %d %s", code, out)
	}
}

// The ingestors say ok; one changes its local config before it applies:
// it rejects the version when it applies it, and Main shows that.
func TestPreflightLocalChangeBeforeApply(t *testing.T) {
	sh := newShared(t)
	url, ds, pf := preflightMain(t, sh, 5*time.Second)
	a := newFakeIngestor(t, sh, ds, pf, "ing-a", "")
	a.run(t)
	waitMembers(t, url, 1)
	if code, out := putJSON(t, url, map[string]any{"version": 0, "settings": map[string]any{"response_mode": "async"}}); code != http.StatusOK {
		t.Fatalf("publish: %d %s", code, out)
	}
	ch, _ := ds.Changes(t.Context(), 1, time.Now())
	if len(ch) != 1 || ch[0].Preflight == "" || ch[0].Forced {
		t.Fatalf("audit %+v", ch)
	}
	a.setRefuse("async") // the local config changed after the preflight
	a.applyNow(t)
	waitStateOf(t, url, "ing-a", cluster.ConvRejected)
}

// Shared storage fails while Main reads the answers: an error, never a
// pass, and nothing is published.
func TestPreflightStorageDown(t *testing.T) {
	sh := newShared(t)
	url, ds, pf := preflightMain(t, sh, 2*time.Second)
	a := newFakeIngestor(t, sh, ds, pf, "ing-a", "")
	waitMembers(t, url, 1)
	sh.st.SetFail(func(op, key string) error {
		if op == "list" && strings.Contains(key, "/preflight/") {
			return errors.New("storage down")
		}
		return nil
	})
	code, out := putJSON(t, url, map[string]any{"version": 0, "settings": map[string]any{"response_mode": "async"}})
	if code != http.StatusInternalServerError {
		t.Fatalf("storage down: %d %s", code, out)
	}
	sh.st.SetFail(nil)
	if cur, _, _ := ds.Read(t.Context(), ""); cur.Version != 0 {
		t.Fatalf("published while the storage was down: %+v", cur)
	}
	a.run(t) // the storage is back: the preflight passes
	if code, out := putJSON(t, url, map[string]any{"version": 0, "settings": map[string]any{"response_mode": "async"}}); code != http.StatusOK {
		t.Fatalf("after the storage is back: %d %s", code, out)
	}
}

// A publish anyway accepts the result of one preflight: without its id,
// or with other settings or an other version, nothing is published.
func TestForceNeedsItsPreflight(t *testing.T) {
	sh := newShared(t)
	url, ds, pf := preflightMain(t, sh, 5*time.Second)
	a := newFakeIngestor(t, sh, ds, pf, "ing-a", "async")
	a.run(t)
	waitMembers(t, url, 1)
	async, primary := map[string]any{"response_mode": "async"}, map[string]any{"response_mode": "primary"}
	code, out := putJSON(t, url, map[string]any{"version": 0, "settings": async})
	var ans preflightAnswer
	if err := json.Unmarshal(out, &ans); err != nil || code != http.StatusUnprocessableEntity {
		t.Fatalf("%d %s", code, out)
	}
	id := ans.Preflight.ID
	for name, body := range map[string]map[string]any{
		"no preflight":      {"version": 0, "settings": async, "force": true},
		"unknown preflight": {"version": 0, "settings": async, "force": true, "preflight": "x"},
		"other settings":    {"version": 0, "settings": primary, "force": true, "preflight": id},
		"other version":     {"version": 1, "settings": async, "force": true, "preflight": id},
	} {
		if code, out := putJSON(t, url, body); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, code, out)
		}
	}
	if cur, _, err := ds.Read(t.Context(), ""); err != nil || cur.Version != 0 {
		t.Fatalf("published %+v %v", cur, err)
	}
	if code, out := putJSON(t, url, map[string]any{
		"version": 0, "settings": async, "force": true, "preflight": id,
	}); code != http.StatusOK {
		t.Fatalf("publish anyway: %d %s", code, out)
	}
}

// The view of the cluster is some seconds old: an ingestor that started
// since then must answer, and a registry that Main cannot read stops the
// publish.
func TestPreflightReadsTheMembersNow(t *testing.T) {
	sh := newShared(t)
	reg, err := registry.NewRegistry(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	ds, err := cluster.NewDesiredStore(sh.st, "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	pf, err := cluster.NewPreflightStore(sh.st, "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	view := cluster.NewView(reg, sh.ar, nil, time.Hour)
	url := mainAPI(t, sh, func(s *api.Server) {
		s.Desired, s.Preflight, s.Cluster = ds, pf, view
		s.Config.Cluster.Settings = config.ClusterSettings{Editors: []string{"anonymous"}, PreflightTimeout: config.Duration(5 * time.Second)}
	}).URL + "/api/v1/cluster/settings"
	waitMembers(t, url, 0) // the view keeps this for an hour

	newFakeIngestor(t, sh, ds, pf, "ing-new", "async").run(t)
	eventually(t, "the status of ing-new", func() bool {
		s, err := view.Fresh(t.Context(), time.Now())
		return err == nil && len(s.Instances) == 1
	})
	body := map[string]any{"version": 0, "settings": map[string]any{"response_mode": "async"}}
	if code, out := putJSON(t, url, body); code != http.StatusUnprocessableEntity ||
		!strings.Contains(string(out), "ing-new (rejected)") {
		t.Fatalf("a new ingestor: %d %s", code, out)
	}
	sh.st.SetFail(func(op, key string) error {
		if op == "list" && strings.HasPrefix(key, "status/") {
			return errors.New("storage down")
		}
		return nil
	})
	if code, out := putJSON(t, url, body); code != http.StatusInternalServerError {
		t.Fatalf("the registry fails: %d %s", code, out)
	}
	if cur, _, err := ds.Read(t.Context(), ""); err != nil || cur.Version != 0 {
		t.Fatalf("published %+v %v", cur, err)
	}
}

// An ingestor says ok and restarts at once: the answer of its old boot
// does not count, also when Main has an older view of the cluster.
func TestPreflightAnswerOfAnOldBoot(t *testing.T) {
	sh := newShared(t)
	reg, err := registry.NewRegistry(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	view := cluster.NewView(reg, sh.ar, nil, time.Hour)
	ds, err := cluster.NewDesiredStore(sh.st, "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	pf, err := cluster.NewPreflightStore(sh.st, "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	url := mainAPI(t, sh, func(s *api.Server) {
		s.Desired, s.Preflight, s.Cluster = ds, pf, view
		s.Config.Cluster.Settings = config.ClusterSettings{Editors: []string{"anonymous"}, PreflightTimeout: config.Duration(time.Second)}
	}).URL + "/api/v1/cluster/settings"
	a := newFakeIngestor(t, sh, ds, pf, "ing-a", "")
	eventually(t, "the status of ing-a", func() bool {
		s, err := view.Fresh(t.Context(), time.Now())
		return err == nil && len(s.Instances) == 1
	})
	waitMembers(t, url, 1) // the view keeps the old boot for an hour
	a.val.Check = func(_, _ config.DesiredSettings) (string, error) {
		st := a.status()
		st.Boot, st.Started = "b2", time.Now()
		pub, err := registry.NewPublisher(sh.st, st, time.Hour)
		if err != nil {
			return "", err
		}
		t.Cleanup(func() { _ = pub.Close(context.Background()) })
		for {
			if s, err := view.Fresh(t.Context(), time.Now()); err != nil || len(s.Instances) == 2 {
				return "fp", err
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	a.run(t)
	code, out := putJSON(t, url, map[string]any{"version": 0, "settings": map[string]any{"response_mode": "async"}})
	if code != http.StatusUnprocessableEntity || !strings.Contains(string(out), "ing-a (timed_out)") {
		t.Fatalf("the answer of the old boot: %d %s", code, out)
	}
}

// An ingestor with cluster.settings.enabled: false never answers: the publish does not
// wait for it, and Main does not show it as pending.
func TestPreflightWithoutDisabledInstances(t *testing.T) {
	sh := newShared(t)
	url, ds, pf := preflightMain(t, sh, 5*time.Second)
	newFakeIngestor(t, sh, ds, pf, "ing-a", "async").run(t)
	off := newFakeIngestor(t, sh, ds, pf, "ing-off", "")
	off.off = true
	off.pub.Update(off.status())
	waitStateOf(t, url, "ing-off", cluster.ConvDisabled)
	waitMembers(t, url, 2)

	code, out := putJSON(t, url, map[string]any{"version": 0, "settings": map[string]any{"response_mode": "async"}})
	var ans preflightAnswer
	if err := json.Unmarshal(out, &ans); err != nil {
		t.Fatal(err)
	}
	if p := ans.Preflight; code != http.StatusUnprocessableEntity || len(p.Members) != 1 || p.Members[0].Instance != "ing-a" ||
		len(p.Disabled) != 1 || p.Disabled[0] != "ing-off" {
		t.Fatalf("one rejects, one is disabled: %d %s", code, out)
	}
	if code, out := putJSON(t, url, map[string]any{"version": 0, "settings": map[string]any{}}); code != http.StatusOK {
		t.Fatalf("publish: %d %s", code, out)
	}
	ch, err := ds.Changes(t.Context(), 1, time.Now())
	if err != nil || len(ch) != 1 || ch[0].Forced || len(ch[0].Affected) != 1 || ch[0].Affected[0] != "ing-a" {
		t.Fatalf("audit %+v %v", ch, err)
	}
	waitStateOf(t, url, "ing-off", cluster.ConvDisabled)
}
