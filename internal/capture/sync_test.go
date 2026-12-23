package capture

import (
	"slices"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

func catalogDef(id string, version uint64) Definition {
	return Definition{
		ID: id, Name: id, Signal: model.Traces, Persist: true, Version: version,
		Match: []Rule{{Field: "name", Op: "prefix", Value: id}},
	}
}

func ids(m *Manager) []string {
	defs := m.Definitions()
	out := make([]string, 0, len(defs))
	for _, d := range defs {
		out = append(out, d.ID)
	}
	return out
}

func mustSync(tb testing.TB, m *Manager, defs ...Definition) int {
	tb.Helper()
	n, err := m.Sync(defs)
	if err != nil {
		tb.Fatal(err)
	}
	return n
}

func TestSyncCreatesUpdatesDeletes(t *testing.T) {
	m := NewManager(100, "")
	if n := mustSync(t, m, catalogDef("a", 1), catalogDef("b", 1)); n != 2 {
		t.Fatalf("changed = %d, want 2", n)
	}
	offerTraces(m, flowReq(), spanNamed("a1"))
	if n := mustSync(t, m, catalogDef("a", 1), catalogDef("b", 1)); n != 0 {
		t.Fatalf("the same catalog changed %d captures", n)
	}
	paused := catalogDef("a", 2)
	paused.Paused = true
	if n := mustSync(t, m, paused); n != 2 {
		t.Fatalf("changed = %d, want 2 (a applied, b deleted)", n)
	}
	if got := ids(m); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("captures = %v, want [a]", got)
	}
	d, _ := m.Definition("a")
	s, _ := m.Session("a")
	if !d.Paused || d.Version != 2 || len(s.Records()) != 1 {
		t.Errorf("a = %+v with %d items, want paused v2 with its item", d, len(s.Records()))
	}
	logs := catalogDef("a", 3)
	logs.Signal = model.Logs
	mustSync(t, m, logs)
	if s, _ := m.Session("a"); len(s.Records()) != 0 || s.def().Signal != model.Logs {
		t.Errorf("a new signal must start a new session")
	}
}

// A new definition with the version of the old one still applies: Main
// can count the versions again after a restart.
func TestSyncComparesContent(t *testing.T) {
	m := NewManager(100, "")
	mustSync(t, m, catalogDef("a", 2))
	d := catalogDef("a", 2)
	d.Name = "renamed"
	if n := mustSync(t, m, d); n != 1 {
		t.Fatalf("changed = %d, want 1", n)
	}
	if got, _ := m.Definition("a"); got.Name != "renamed" {
		t.Errorf("name = %q", got.Name)
	}
}

func TestSyncRefusesBadCatalog(t *testing.T) {
	m := NewManager(100, "")
	mustSync(t, m, catalogDef("a", 1))
	bad := catalogDef("b", 1)
	bad.Signal = "nope"
	for _, defs := range [][]Definition{{bad}, {{Name: "x", Signal: model.Traces}}, {catalogDef(TailID(model.Traces), 1)}} {
		if _, err := m.Sync(defs); err == nil {
			t.Errorf("Sync(%+v) accepted", defs)
		}
	}
	if got := ids(m); !slices.Equal(got, []string{"a"}) {
		t.Errorf("a bad catalog changed the captures: %v", got)
	}
}

func TestSyncDeleteRemovesStored(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(100, "")
	m.SetStore(storage.NewFile(dir, testID(t, "an-1")))
	mustSync(t, m, catalogDef("a", 1))
	offerTraces(m, flowReq(), spanNamed("a1"))
	mustSave(t, m)
	mustSync(t, m)
	if caps, _ := m.Store().Load(); len(caps) != 0 {
		t.Errorf("a capture that the catalog deleted is still stored: %d", len(caps))
	}
}

// Main shows the items that two analyzers saved, without duplicates at
// each refresh, and only for the captures of its catalog.
func TestRefresh(t *testing.T) {
	for name, open := range sharedStores(t) {
		t.Run(name, func(t *testing.T) {
			a, b := ingestor(t, open, "an-a"), ingestor(t, open, "an-b")
			fill(t, a, "c", "c-a1")
			fill(t, b, "c", "c-b1", "c-b2")
			fill(t, b, "other", "other1")
			mustSave(t, a)
			mustSave(t, b)

			main := NewManager(100, "")
			main.SetStore(open(testID(t, "main")))
			mustSync(t, main, catalogDef("c", 1))
			for range 2 {
				if err := main.Refresh(); err != nil {
					t.Fatal(err)
				}
			}
			s, _ := main.Session("c")
			if got := sortedNames(s.Records()); !slices.Equal(got, []string{"c-a1", "c-b1", "c-b2"}) {
				t.Errorf("items = %v", got)
			}
			// The analyzer saves again: Main reads the new manifest.
			offerTraces(a, flowReq(), spanNamed("c-a2"))
			mustSave(t, a)
			if err := main.Refresh(); err != nil {
				t.Fatal(err)
			}
			if got := sortedNames(s.Records()); !slices.Equal(got, []string{"c-a1", "c-a2", "c-b1", "c-b2"}) {
				t.Errorf("items after a new save = %v", got)
			}
			if got := ids(main); !slices.Equal(got, []string{"c"}) {
				t.Errorf("captures = %v, want only the catalog", got)
			}
		})
	}
}

func TestRefreshNoStore(t *testing.T) {
	if err := NewManager(10, "").Refresh(); err != nil {
		t.Fatal(err)
	}
}
