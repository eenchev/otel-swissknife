package capture

import (
	"path/filepath"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/storage"
)

type countingStore struct {
	storage.Store
	saves int
}

func (c *countingStore) Save(x storage.Capture) error {
	c.saves++
	return c.Store.Save(x)
}

// With SQLite, captures come back after a restart, and saves that change
// nothing are skipped.
func TestSQLiteStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.db")
	db, err := storage.OpenSQLite(path, testID(t, "a"))
	if err != nil {
		t.Fatal(err)
	}
	st := &countingStore{Store: db}
	m := NewManager(10, "")
	m.SetStore(st)
	fill(t, m, "s", "s1", "s2")
	for range 3 {
		if err := m.Save(); err != nil {
			t.Fatal(err)
		}
	}
	if st.saves != 1 {
		t.Errorf("%d saves, want 1", st.saves)
	}
	offerTraces(m, flowReq(), spanNamed("s3"))
	_ = m.Save()
	if st.saves != 2 {
		t.Errorf("%d saves after a new item, want 2", st.saves)
	}
	_ = db.Close()

	db, _ = storage.OpenSQLite(path, testID(t, "a")) // a restart: a new boot
	defer db.Close()
	m2 := NewManager(10, "")
	m2.SetStore(db)
	if err := m2.Load(); err != nil {
		t.Fatal(err)
	}
	s, err := m2.Session("s")
	if err != nil {
		t.Fatal(err)
	}
	if items := s.Find(Query{}).Items; len(items) != 3 || items[0].Name != "s3" || s.Info().Stored != 3 {
		t.Errorf("restored %d items, info %+v", len(items), s.Info())
	}
	if err := m2.Delete("s"); err != nil {
		t.Fatal(err)
	}
	if caps, _ := db.Load(); len(caps) != 0 {
		t.Errorf("deleted capture still stored: %v", caps)
	}
}

// testID is a new identity (a new boot) of instance.
func testID(tb testing.TB, instance string) storage.Identity {
	tb.Helper()
	id, err := storage.NewIdentity(instance, "")
	if err != nil {
		tb.Fatal(err)
	}
	return id
}
