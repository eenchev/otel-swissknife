package cluster

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

func mode(m string) config.DesiredSettings { return config.DesiredSettings{ResponseMode: &m} }

func TestDesiredStoreVersions(t *testing.T) {
	st := store(t)
	ds, err := NewDesiredStore(st, "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if d, _, err := ds.Read(t.Context(), ""); err != nil || d.Version != 0 || d.Scope != config.ScopeCluster {
		t.Fatalf("empty: %+v %v", d, err)
	}
	d, err := ds.Write(t.Context(), "", 0, mode("async"), "basic:ann", []string{"ing-a"}, now)
	if err != nil || d.Version != 1 {
		t.Fatalf("first write: %+v %v", d, err)
	}
	if _, err := ds.Write(t.Context(), "", 0, mode("primary"), "basic:bob", nil, now); !errors.Is(err, ErrStale) {
		t.Fatalf("stale base: %v", err)
	}
	if _, err := ds.Write(t.Context(), "", 1, config.DesiredSettings{Receivers: map[string]config.ReceiverTuning{
		"http": {},
	}}, "basic:ann", nil, now); err == nil {
		t.Fatal("receivers are not cluster-wide")
	}
	// Two writers on the same version: one wins, the other is stale.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() {
			_, errs[i] = ds.Write(t.Context(), "", 1, mode("primary"), "basic:ann", nil, now.Add(time.Second))
		})
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("concurrent writes: %v", errs)
	}
	own := config.DesiredSettings{Receivers: map[string]config.ReceiverTuning{"http": {Disabled: new(config.Disabled(true))}}}
	if _, err := ds.Write(t.Context(), "ing-a", 0, own, "basic:ann", []string{"ing-a"}, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	ids, err := ds.Overrides(t.Context())
	if err != nil || len(ids) != 1 || ids[0] != "ing-a" {
		t.Fatalf("overrides %v %v", ids, err)
	}
	if _, _, err := ds.Read(t.Context(), "../x"); err == nil {
		t.Fatal("bad instance id")
	}

	chs, err := ds.Changes(t.Context(), 10, now.Add(3*time.Second))
	if err != nil || len(chs) != 3 {
		t.Fatalf("changes %+v %v", chs, err)
	}
	if chs[0].Instance != "ing-a" || chs[0].Fields[0] != "receivers.http" || chs[2].Version != 1 ||
		chs[2].Fields[0] != "response_mode" || chs[2].Affected[0] != "ing-a" || chs[2].Actor != "basic:ann" {
		t.Errorf("changes, newest first: %+v", chs)
	}
	// The audit is kept for ChangeKeep.
	if chs, err := ds.Changes(t.Context(), 10, now.Add(ChangeKeep+time.Hour)); err != nil || len(chs) != 0 {
		t.Fatalf("pruned changes %+v %v", chs, err)
	}
}

// The settings of the analyzers have their own keys and scopes.
func TestAnalyzerDesiredStore(t *testing.T) {
	st := store(t)
	ds, err := NewDesiredStore(st, "default", registry.RoleAnalyzer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewDesiredStore(st, "default", registry.RoleMain); err == nil {
		t.Fatal("main has no desired settings")
	}
	lim := config.DesiredSettings{Limits: &config.Limits{MaxAttributes: 5}}
	if _, err := ds.Write(t.Context(), "", 0, mode("async"), "a", nil, time.Now()); err == nil {
		t.Fatal("the analyzers take no answer mode")
	}
	d, err := ds.Write(t.Context(), "", 0, lim, "a", nil, time.Now())
	if err != nil || d.Scope != config.ScopeAnalyzerCluster {
		t.Fatalf("write %+v %v", d, err)
	}
	if _, err := ds.Write(t.Context(), "an-1", 0, lim, "a", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"desired/v1/default/analyzer-cluster.json", "desired/v1/default/analyzer/an-1.json"} {
		if _, err := st.Head(t.Context(), k); err != nil {
			t.Errorf("%s: %v", k, err)
		}
	}
	ids, err := ds.Overrides(t.Context())
	if err != nil || len(ids) != 1 || ids[0] != "an-1" {
		t.Fatalf("overrides %v %v", ids, err)
	}
	ch, err := ds.Changes(t.Context(), 10, time.Now())
	if err != nil || len(ch) != 2 || ch[1].Fields[0] != "limits" {
		t.Fatalf("changes %+v %v", ch, err)
	}
	// The ingestor settings stay apart.
	ing, err := NewDesiredStore(st, "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	if c, _, err := ing.Read(t.Context(), ""); err != nil || c.Version != 0 {
		t.Fatalf("ingestor settings %+v %v", c, err)
	}
}

func TestApplier(t *testing.T) {
	st := store(t)
	ds, err := NewDesiredStore(st, "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	var applied []string
	fail := false
	a := &Applier{Store: ds, Instance: "ing-a", Apply: func(cl, _ config.DesiredSettings) error {
		if fail {
			return errors.New("no")
		}
		if cl.ResponseMode != nil {
			applied = append(applied, *cl.ResponseMode)
		}
		return nil
	}}
	now := time.Now()
	step := func() {
		t.Helper()
		if err := a.Step(t.Context(), now); err != nil {
			t.Fatal(err)
		}
	}
	step() // nothing published: nothing applied
	if s := a.State(); s.Cluster != 0 || s.Revision != RevisionNone || len(applied) != 0 {
		t.Fatalf("empty: %+v", s)
	}
	if _, err := ds.Write(t.Context(), "", 0, mode("async"), "x", nil, now); err != nil {
		t.Fatal(err)
	}
	step()
	step() // the same version again: no second apply
	if s := a.State(); s.Cluster != 1 || len(applied) != 1 {
		t.Fatalf("applied: %+v %v", s, applied)
	}
	// A rejected version keeps the previous settings, and is tried once.
	fail = true
	if _, err := ds.Write(t.Context(), "", 1, mode("primary"), "x", nil, now); err != nil {
		t.Fatal(err)
	}
	step()
	fail = false
	step()
	if s := a.State(); s.Cluster != 1 || s.Rejected == nil || s.Rejected.Cluster != 2 || len(applied) != 1 {
		t.Fatalf("rejected: %+v %v", s, applied)
	}
	// After a reload of the config file, it tries again.
	a.Again()
	step()
	if s := a.State(); s.Cluster != 2 || s.Rejected != nil || len(applied) != 2 {
		t.Fatalf("again: %+v %v", s, applied)
	}
	// The same settings in a new version: the revision stays, no apply.
	rev := a.State().Revision
	if _, err := ds.Write(t.Context(), "", 2, mode("primary"), "x", nil, now); err != nil {
		t.Fatal(err)
	}
	step()
	if s := a.State(); s.Cluster != 3 || s.Revision != rev || len(applied) != 2 {
		t.Fatalf("same settings: %+v %v", s, applied)
	}
	// A stored version older than the applied one is never applied.
	a.state.Cluster = 9
	if err := a.Step(t.Context(), now); err == nil {
		t.Fatal("an older stored version must be an error")
	}
}

func TestConverge(t *testing.T) {
	ing := func(id string, h registry.Health, st *DesiredState) Instance {
		return Instance{
			Entry:   registry.Entry{Status: registry.Status{Instance: id, Role: registry.RoleIngestor}, Health: h},
			Details: &Details{Ingestor: &IngestorDetails{Desired: st}},
		}
	}
	off := func(id string, h registry.Health) Instance {
		in := ing(id, h, nil)
		in.Details.Ingestor.SettingsDisabled = true
		return in
	}
	clusterWide, own := Desired{Version: 3, raw: []byte(`{"a":1}`)}, Desired{Version: 1, raw: []byte(`{"b":1}`)}
	rev := Revision(clusterWide, Desired{})
	snap := &Snapshot{Instances: []Instance{
		ing("same", registry.HealthUp, &DesiredState{Revision: rev, Cluster: 1}),
		ing("other", registry.HealthUp, &DesiredState{Revision: RevisionNone, Cluster: 3}),
		ing("refused", registry.HealthUp, &DesiredState{Revision: RevisionNone, Rejected: &Rejection{Revision: rev}}),
		ing("ok", registry.HealthUp, &DesiredState{Cluster: 3, Instance: 1}),
		ing("old", registry.HealthUp, &DesiredState{Cluster: 2}),
		ing("bad", registry.HealthStale, &DesiredState{Cluster: 2, Rejected: &Rejection{Cluster: 3, Error: "boom"}}),
		ing("gone", registry.HealthOffline, &DesiredState{Cluster: 3}),
		ing("none", registry.HealthUp, nil),
		off("off", registry.HealthUp), off("off-gone", registry.HealthOffline),
		{
			Entry:   registry.Entry{Status: registry.Status{Instance: "an", Role: registry.RoleAnalyzer}, Health: registry.HealthUp},
			Details: &Details{Analyzer: &AnalyzerDetails{Desired: &DesiredState{Cluster: 3}}},
		},
	}}
	if an := Converge(snap, registry.RoleAnalyzer, clusterWide, nil); len(an) != 1 || an[0].State != ConvApplied {
		t.Errorf("analyzers %+v", an)
	}
	got := map[string]Convergence{}
	for _, c := range Converge(snap, registry.RoleIngestor, clusterWide, map[string]Desired{"ok": own}) {
		got[c.Instance] = c
	}
	want := map[string]string{
		"ok": ConvApplied, "old": ConvPending, "bad": ConvRejected, "gone": ConvOffline, "none": ConvPending,
		"same": ConvApplied, "other": ConvPending, "refused": ConvRejected,
		"off": ConvDisabled, "off-gone": ConvOffline,
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for id, s := range want {
		if got[id].State != s {
			t.Errorf("%s: %s, want %s", id, got[id].State, s)
		}
	}
	if got["bad"].Error != "boom" {
		t.Errorf("the rejection must show: %+v", got["bad"])
	}
}

// The revision comes from the settings alone. The stored document, the
// answer of the publish, the audit and the ingestor all have the same one.
func TestRevision(t *testing.T) {
	st := store(t)
	ds, err := NewDesiredStore(st, "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	write := func(instance string, base uint64, s config.DesiredSettings) Desired {
		t.Helper()
		d, err := ds.Write(t.Context(), instance, base, s, "x", nil, now)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	if d, _, err := ds.Read(t.Context(), ""); err != nil || d.Revision != RevisionNone {
		t.Fatalf("nothing published: %+v %v", d, err)
	}
	c := write("", 0, mode("async"))
	if len(c.Revision) != 32 {
		t.Fatalf("revision %q", c.Revision)
	}
	if d, _, err := ds.Read(t.Context(), ""); err != nil || d.Revision != c.Revision {
		t.Fatalf("read %+v %v, want %s", d, err, c.Revision)
	}
	own := config.DesiredSettings{Receivers: map[string]config.ReceiverTuning{"http": {Disabled: new(config.Disabled(true))}}}
	in := write("ing-a", 0, own)
	if in.Revision == c.Revision {
		t.Fatal("the overrides must change the revision")
	}
	a := &Applier{Store: ds, Instance: "ing-a", Apply: func(_, _ config.DesiredSettings) error { return nil }}
	if err := a.Step(t.Context(), now); err != nil || a.State().Revision != in.Revision {
		t.Fatalf("applied %+v %v, want %s", a.State(), err, in.Revision)
	}
	// Overrides without a field are no overrides.
	if d := write("ing-a", 1, config.DesiredSettings{}); d.Revision != c.Revision {
		t.Errorf("cleared overrides: %s, want %s", d.Revision, c.Revision)
	}
	if d := write("", 1, mode("primary")); d.Revision == c.Revision {
		t.Error("other settings must have another revision")
	}
	if d := write("", 2, mode("async")); d.Revision != c.Revision {
		t.Error("the same settings must have the same revision")
	}
	if d := write("", 3, config.DesiredSettings{}); d.Revision != RevisionNone {
		t.Errorf("no settings: %s", d.Revision)
	}
	chs, err := ds.Changes(t.Context(), 10, now)
	if err != nil || len(chs) != 6 {
		t.Fatalf("changes %+v %v", chs, err)
	}
	for _, ch := range chs {
		if ch.Revision == "" {
			t.Errorf("no revision in the audit: %+v", ch)
		}
	}
}

// The versions can be the same with other settings, for example after a
// wipe of the storage: the revision tells it.
func TestApplierSameVersionOtherSettings(t *testing.T) {
	ds, err := NewDesiredStore(store(t), "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	applied := 0
	a := &Applier{Store: ds, Instance: "ing-a", Apply: func(_, _ config.DesiredSettings) error { applied++; return nil }}
	for _, m := range []string{"async", "primary"} {
		_ = ds.st.Delete(t.Context(), ds.key(""))
		if _, err := ds.Write(t.Context(), "", 0, mode(m), "x", nil, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := a.Step(t.Context(), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if applied != 2 {
		t.Errorf("applied %d times, want 2", applied)
	}
}
