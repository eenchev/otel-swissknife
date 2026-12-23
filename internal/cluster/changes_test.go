package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

var errTimeout = errors.New("timeout")

func faultyDesired(t *testing.T) (*objstoretest.Faulty, *DesiredStore) {
	t.Helper()
	st := &objstoretest.Faulty{Store: store(t)}
	ds, err := NewDesiredStore(st, "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	return st, ds
}

// on matches a call of one of ops on a key with part in it.
func on(part, ops string, err error) func(op, key string) error {
	return func(op, key string) error {
		if strings.Contains(ops, op) && strings.Contains(key, part) {
			return err
		}
		return nil
	}
}

func versionsOf(t *testing.T, ds *DesiredStore) []uint64 {
	t.Helper()
	chs, err := ds.Changes(t.Context(), 10, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	out := make([]uint64, 0, len(chs))
	for _, c := range chs {
		out = append(out, c.Version)
	}
	return out
}

// The storage takes the settings but not the audit record: the version is
// published, its audit shows at once, and the record comes later. Until
// then no other version replaces it.
func TestAuditSurvivesAFailedRecord(t *testing.T) {
	st, ds := faultyDesired(t)
	write := func(base uint64) error {
		_, err := ds.Write(t.Context(), "", base, mode("async"), "ann", []string{"ing-a"}, time.Now())
		return err
	}
	st.SetFail(on("/changes/", "create head", errTimeout))
	if err := write(0); err != nil {
		t.Fatalf("the publish is done, only its record is late: %v", err)
	}
	if v := versionsOf(t, ds); len(v) != 1 || v[0] != 1 {
		t.Fatalf("the audit of a publish without a record: %v", v)
	}
	if err := write(1); !errors.Is(err, errTimeout) || !strings.Contains(err.Error(), "nothing is published") {
		t.Fatalf("a publish over a version without a record: %v", err)
	}
	if cur, _, err := ds.Read(t.Context(), ""); err != nil || cur.Version != 1 {
		t.Fatalf("published %+v %v", cur, err)
	}

	st.SetFail(nil)
	if err := write(1); err != nil { // it writes the record of version 1 first
		t.Fatal(err)
	}
	objs, err := objstore.ListAll(t.Context(), st, "desired/v1/default/changes/")
	if err != nil || len(objs) != 2 {
		t.Fatalf("records %v %v", objs, err)
	}
	if v := versionsOf(t, ds); len(v) != 2 || v[0] != 2 || v[1] != 1 {
		t.Fatalf("changes, each one time and newest first: %v", v)
	}
}

// Main stops between the publish and the audit record: a read of the
// changes, also through the store of the other role, writes the record.
func TestChangesRepairTheRecord(t *testing.T) {
	st, ds := faultyDesired(t)
	st.SetFail(on("/changes/", "create head", errTimeout))
	own := config.DesiredSettings{Receivers: map[string]config.ReceiverTuning{"http": {Disabled: new(config.Disabled(true))}}}
	if _, err := ds.Write(t.Context(), "ing-a", 0, own, "ann", []string{"ing-a"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	st.SetFail(nil)
	other, err := NewDesiredStore(st, "default", registry.RoleAnalyzer)
	if err != nil {
		t.Fatal(err)
	}
	if v := versionsOf(t, other); len(v) != 1 {
		t.Fatalf("changes %v", v)
	}
	objs, err := objstore.ListAll(t.Context(), st, "desired/v1/default/changes/")
	if err != nil || len(objs) != 1 {
		t.Fatalf("records %v %v", objs, err)
	}
}

// ctxStore refuses each call whose context ended.
type ctxStore struct{ objstore.Store }

func (s ctxStore) Create(ctx context.Context, key string, b []byte) (objstore.Object, error) {
	if err := ctx.Err(); err != nil {
		return objstore.Object{}, err
	}
	return s.Store.Create(ctx, key, b)
}

// The caller goes away just after the publish: the record is written.
func TestAuditWithoutTheCaller(t *testing.T) {
	st, _ := faultyDesired(t)
	ds, err := NewDesiredStore(ctxStore{st}, "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	st.SetLose(func(string, string) error { cancel(); return nil })
	if _, err := ds.Write(ctx, "", 0, mode("async"), "ann", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	objs, err := objstore.ListAll(t.Context(), st, "desired/v1/default/changes/")
	if err != nil || len(objs) != 1 {
		t.Fatalf("records %v %v", objs, err)
	}
}

// The storage did the publish, but the answer was lost: a timeout, or a
// conflict with the repeated write of the client. It is a publish, not an
// error and not a change of somebody else.
func TestPublishWithLostAnswer(t *testing.T) {
	for _, lost := range []error{errTimeout, objstore.ErrConflict, objstore.ErrExists} {
		t.Run(lost.Error(), func(t *testing.T) {
			st, ds := faultyDesired(t)
			st.SetLose(on("", "create replace", lost)) // the records too
			for base := range uint64(2) {
				d, err := ds.Write(t.Context(), "", base, mode("async"), "ann", nil, time.Now())
				if err != nil || d.Version != base+1 {
					t.Fatalf("version %d: %+v %v", base+1, d, err)
				}
			}
			if v := versionsOf(t, ds); len(v) != 2 {
				t.Errorf("changes %v", v)
			}
		})
	}
}

// Before the writer can look for its version, another writer replaced it:
// the audit record tells that it was published.
func TestLostAnswerAndNextVersion(t *testing.T) {
	st, ds := faultyDesired(t)
	other, err := NewDesiredStore(st.Store, "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	st.SetLose(func(_, key string) error {
		if !strings.HasSuffix(key, "/cluster.json") {
			return nil
		}
		if _, err := other.Write(t.Context(), "", 1, mode("primary"), "bob", nil, time.Now()); err != nil {
			t.Error(err)
		}
		return errTimeout
	})
	if d, err := ds.Write(t.Context(), "", 0, mode("async"), "ann", nil, time.Now()); err != nil || d.Version != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	if v := versionsOf(t, ds); len(v) != 2 {
		t.Errorf("changes %v", v)
	}
}

// Another writer wins the race: stale, and only its change is in the
// audit.
func TestLostRace(t *testing.T) {
	st, ds := faultyDesired(t)
	other, err := NewDesiredStore(st.Store, "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	st.SetFail(func(op, _ string) error {
		if op == "create" {
			st.SetFail(nil)
			if _, err := other.Write(t.Context(), "", 0, mode("primary"), "bob", nil, time.Now()); err != nil {
				t.Error(err)
			}
		}
		return nil
	})
	if _, err := ds.Write(t.Context(), "", 0, mode("async"), "ann", nil, time.Now()); !errors.Is(err, ErrStale) {
		t.Fatalf("lost race: %v", err)
	}
	if chs, err := ds.Changes(t.Context(), 10, time.Now()); err != nil || len(chs) != 1 || chs[0].Actor != "bob" {
		t.Errorf("changes %+v %v", chs, err)
	}
}

// An error tells what is known: not published, or not known. In both
// cases the audit agrees with the settings.
func TestPublishErrors(t *testing.T) {
	st, ds := faultyDesired(t)
	st.SetFail(on("/cluster.json", "create", errTimeout))
	_, err := ds.Write(t.Context(), "", 0, mode("async"), "ann", nil, time.Now())
	if !errors.Is(err, errTimeout) || !strings.Contains(err.Error(), "is not published") {
		t.Fatalf("failed write: %v", err)
	}
	if v := versionsOf(t, ds); len(v) != 0 {
		t.Fatalf("changes %v", v)
	}

	st.SetFail(nil)
	st.SetLose(func(_, key string) error {
		st.SetFail(on(key, "get", errors.New("storage down")))
		return errTimeout
	})
	_, err = ds.Write(t.Context(), "", 0, mode("async"), "ann", nil, time.Now())
	if err == nil || !strings.Contains(err.Error(), "not known") {
		t.Fatalf("lost answer, storage down: %v", err)
	}
	if _, err := ds.Changes(t.Context(), 10, time.Now()); err == nil {
		t.Fatal("a list of changes with a gap must be an error")
	}
	st.SetFail(nil)
	st.SetLose(nil)
	if v := versionsOf(t, ds); len(v) != 1 {
		t.Fatalf("changes after the storage is back: %v", v)
	}

	st.SetFail(on("/changes/", "get", errTimeout))
	if _, err := ds.Changes(t.Context(), 10, time.Now()); !errors.Is(err, errTimeout) {
		t.Fatalf("an unreadable record: %v", err)
	}
}

// The document has the audit, but never values in it, and a reader sees
// only the settings.
func TestStoredDocument(t *testing.T) {
	st, ds := faultyDesired(t)
	if _, err := ds.Write(t.Context(), "", 0, mode("async"), "ann", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	b, _, err := st.Get(t.Context(), "desired/v1/default/cluster.json", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Desired
		Change json.RawMessage `json:"change"`
	}
	if err := json.Unmarshal(b, &doc); err != nil { // as an older release reads it
		t.Fatal(err)
	}
	if doc.Version != 1 || *doc.Settings.ResponseMode != "async" || len(doc.Change) == 0 ||
		strings.Contains(string(doc.Change), "async") {
		t.Errorf("document %s", b)
	}
}

// A document of an older release has no audit: the next publish works.
func TestDocumentWithoutChange(t *testing.T) {
	st, ds := faultyDesired(t)
	if _, err := st.Create(t.Context(), "desired/v1/default/cluster.json",
		[]byte(`{"version":4,"scope":"cluster","settings":{"response_mode":"async"}}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := ds.Write(t.Context(), "", 4, mode("primary"), "ann", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if v := versionsOf(t, ds); len(v) != 1 || v[0] != 5 {
		t.Errorf("changes %v", v)
	}
}

// Settings with a field of a newer version: the instance rejects them and
// keeps its settings. To ignore the field would show as applied.
func TestApplierRejectsUnknownSettings(t *testing.T) {
	st, ds := faultyDesired(t)
	applied := 0
	a := &Applier{Store: ds, Instance: "ing-a", Apply: func(_, _ config.DesiredSettings) error { applied++; return nil }}
	step := func() DesiredState {
		t.Helper()
		if err := a.Step(t.Context(), time.Now()); err != nil {
			t.Fatal(err)
		}
		return a.State()
	}
	if _, err := ds.Write(t.Context(), "", 0, mode("async"), "ann", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	step()
	if _, err := st.Put(t.Context(), "desired/v1/default/cluster.json",
		[]byte(`{"version":2,"scope":"cluster","settings":{"response_mode":"async","shiny":true}}`)); err != nil {
		t.Fatal(err)
	}
	s := step()
	if s.Cluster != 1 || s.Rejected == nil || s.Rejected.Cluster != 2 || !strings.Contains(s.Rejected.Error, "shiny") {
		t.Fatalf("state %+v", s)
	}
	if _, err := ds.Write(t.Context(), "", 2, mode("primary"), "ann", nil, time.Now()); !errors.Is(err, errSettings) {
		t.Fatalf("an older Main must not drop the field: %v", err)
	}
	step()
	if applied != 1 {
		t.Errorf("applied %d times", applied)
	}
}

// The config file is reloaded while the settings apply: the next step
// applies them again on the new file.
func TestReloadDuringApply(t *testing.T) {
	_, ds := faultyDesired(t)
	applied := 0
	a := &Applier{Store: ds, Instance: "ing-a"}
	a.Apply = func(_, _ config.DesiredSettings) error {
		applied++
		if applied == 1 {
			a.Again()
			return nil
		}
		return errors.New("does not fit the new file")
	}
	if _, err := ds.Write(t.Context(), "", 0, mode("async"), "ann", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := a.Step(t.Context(), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if s := a.State(); applied != 2 || s.Rejected == nil {
		t.Errorf("applied %d times, %+v", applied, s)
	}
}
