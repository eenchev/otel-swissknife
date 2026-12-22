package capture

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// localStores open the stores of a standalone proxy. Each call is a new
// boot; without a data folder, SQLite also gets a new instance id.
func localStores(t *testing.T) map[string]func() storage.Store {
	t.Helper()
	dir := t.TempDir()
	return map[string]func() storage.Store{
		"file": func() storage.Store { return storage.NewFile(dir, testID(t, "a")) },
		"sqlite": func() storage.Store {
			st, err := storage.OpenSQLite(filepath.Join(dir, "c.db"), testID(t, ""))
			if err != nil {
				t.Fatal(err)
			}
			return st
		},
	}
}

// boot starts a manager on a new store; stop closes the store.
func boot(t *testing.T, open func() storage.Store) (m *Manager, stop func()) {
	t.Helper()
	m = NewManager(100, "")
	st := open()
	m.SetStore(st)
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	return m, func() { _ = st.Close() }
}

// An answer of a destination that comes after the save of the item is
// there after a restart. Without an answer, the state is unknown.
func TestAnswerAfterSave(t *testing.T) {
	for name, open := range localStores(t) {
		t.Run(name, func(t *testing.T) {
			m, stop := boot(t, open)
			fill(t, m, "c")
			reqs := map[string]*flow.Request{}
			for _, n := range []string{"c-late", "c-never", "c-early"} {
				reqs[n] = flowReq()
				reqs[n].Set("main", flow.Result{State: flow.StatePending})
				offerTraces(m, reqs[n], spanNamed(n))
			}
			reqs["c-early"].Set("main", flow.Result{State: flow.StateOK})
			mustSave(t, m)
			reqs["c-late"].Set("main", flow.Result{State: flow.StateError, Code: "Internal"})
			mustSave(t, m)
			stop()
			m, stop = boot(t, open)
			defer stop()
			s, _ := m.Session("c")
			got := statuses(s)
			if len(got) != 3 || got["c-late"] != "error" || got["c-early"] != "ok" || got["c-never"] != "unknown" {
				t.Errorf("after the restart: %v", got)
			}
		})
	}
}

// A capture whose persist was switched off does not come back, and its
// stored copy goes.
func TestPersistOff(t *testing.T) {
	for name, open := range localStores(t) {
		t.Run(name, func(t *testing.T) {
			m, stop := boot(t, open)
			fill(t, m, "c", "c1")
			mustSave(t, m)
			stop()
			m, stop = boot(t, open)
			d, _ := m.Definition("c")
			d.Persist = false
			if _, err := m.Update("c", d); err != nil {
				t.Fatal(err)
			}
			mustSave(t, m)
			if ps, err := m.Store().Partitions("c"); err != nil || len(ps) != 0 {
				t.Errorf("stored after persist off: %+v %v", ps, err)
			}
			if s, _ := m.Session("c"); s.Info().Buffered != 1 {
				t.Error("persist off removed the items in memory")
			}
			stop()
			m, stop = boot(t, open)
			defer stop()
			if _, err := m.Session("c"); err == nil {
				t.Error("the capture came back")
			}
		})
	}
}

// The retention removes the items of older boots, also when SQLite has no
// fixed instance id, and also for a capture that is not persisted now.
func TestRetentionOfOlderBoots(t *testing.T) {
	for name, open := range localStores(t) {
		t.Run(name, func(t *testing.T) {
			m, stop := boot(t, open)
			fill(t, m, "c", "c1")
			fill(t, m, "d", "d1")
			age(t, m, "c", time.Hour)
			age(t, m, "d", time.Hour)
			mustSave(t, m)
			stop()

			m = NewManager(100, "")
			st := open()
			defer st.Close()
			m.SetStore(st)
			m.SetRetention(time.Minute, 0)
			fill(t, m, "c")
			if _, err := m.Create(Definition{ID: "d", Signal: "traces"}); err != nil { // now without persist
				t.Fatal(err)
			}
			if err := m.Load(); err != nil {
				t.Fatal(err)
			}
			mustSave(t, m)
			for id, want := range map[string]int{"c": 1, "d": 0} { // c: the new partition
				if ps, err := st.Partitions(id); err != nil || len(ps) != want {
					t.Errorf("%s: %d partitions, want %d: %+v %v", id, len(ps), want, ps, err)
				}
			}
		})
	}
}

// A partition without items keeps its counters until its age is over.
func TestCountersOfClearedCapture(t *testing.T) {
	for name, open := range localStores(t) {
		t.Run(name, func(t *testing.T) {
			m, stop := boot(t, open)
			fill(t, m, "c", "c1", "c2")
			if err := m.Clear("c"); err != nil {
				t.Fatal(err)
			}
			mustSave(t, m)
			stop()
			for range 2 {
				m, stop = boot(t, open)
				m.SetRetention(time.Hour, 0)
				mustSave(t, m)
				if s, _ := m.Session("c"); s.Info().Matched != 2 {
					t.Errorf("matched %d, want 2", s.Info().Matched)
				}
				stop()
			}
		})
	}
}
