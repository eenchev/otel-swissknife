package capture

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

func mustRefresh(t *testing.T, m *Manager) {
	t.Helper()
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
}

func itemNames(s *Session) []string {
	recs := s.Records()
	out := make([]string, 0, len(recs))
	for _, r := range recs {
		out = append(out, r.Name)
	}
	return out
}

// Two analyzers count their items on their own: on Main, each item has its
// own seq, the newest items win, and the seqs stay at each refresh.
func TestRefreshSeqs(t *testing.T) {
	dir := t.TempDir()
	open := func(id storage.Identity) storage.Store { return storage.NewFile(dir, id) }
	a, b := ingestor(t, open, "an-a"), ingestor(t, open, "an-b")
	fill(t, a, "c", "c-a1", "c-a2", "c-a3", "c-a4")
	fill(t, b, "c", "c-b1", "c-b2") // newer, with lower seqs
	mustSave(t, a)
	mustSave(t, b)
	main := NewManager(100, "")
	main.SetStore(open(testID(t, "main")))
	d := catalogDef("c", 1)
	d.Limits.MaxItems = 5
	mustSync(t, main, d)
	mustRefresh(t, main)
	s, _ := main.Session("c")
	want := []string{"c-b2", "c-b1", "c-a4", "c-a3", "c-a2"}
	if got := itemNames(s); !slices.Equal(got, want) {
		t.Fatalf("items = %v, want %v", got, want)
	}
	seqs := map[string]uint64{}
	for _, r := range s.Records() {
		seqs[r.Name] = r.Seq
		if s.Get(r.Seq) != r {
			t.Errorf("%s: its seq gives another item", r.Name)
		}
	}
	if p := s.Find(Query{Limit: 2}); len(p.Items) != 2 || s.Find(Query{Limit: 9, Before: p.NextBefore}).Items[0].Name != "c-a4" {
		t.Errorf("the second page does not start after the first: %+v", p)
	}
	last := s.Records()[0].Seq
	offerTraces(a, flowReq(), spanNamed("c-a5"))
	mustSave(t, a)
	mustRefresh(t, main)
	if p := s.Find(Query{After: last}); len(p.Items) != 1 || p.Items[0].Name != "c-a5" {
		t.Errorf("new items = %+v, want c-a5 only", p.Items)
	}
	for _, r := range s.Records() {
		if old, ok := seqs[r.Name]; ok && old != r.Seq {
			t.Errorf("%s: seq %d, before %d", r.Name, r.Seq, old)
		}
	}
	js, err := s.Records()[0].MarshalJSON()
	if err != nil || !strings.Contains(string(js), `"instance_id":"an-a"`) || !strings.Contains(string(js), `"seq":5}`) {
		t.Errorf("stored_by lacks the seq of the store: %v %s", err, js)
	}
	if got := main.FindTrace(s.Records()[0].TraceID, 100); len(got) != 5 {
		t.Errorf("the trace has %d items, want 5", len(got))
	}
}

// An imported bundle is only in the memory of Main: the empty partitions
// of the analyzers do not remove its items.
func TestRefreshKeepsImported(t *testing.T) {
	dir := t.TempDir()
	open := func(id storage.Identity) storage.Store { return storage.NewFile(dir, id) }
	src := NewManager(100, "")
	fill(t, src, "x", "x1")
	from, _ := src.Session("x")
	main := NewManager(100, "")
	main.SetStore(open(testID(t, "main")))
	info, err := main.Import(from.Definition(), from.Records(), Counts{Stored: 1}, Imported{From: "test"})
	if err != nil {
		t.Fatal(err)
	}
	an := ingestor(t, open, "an-a")
	an.SetPersistAll(true)
	mustSync(t, an, main.Definitions()...)
	mustSave(t, an)
	mustRefresh(t, main)
	if s, _ := main.Session(info.ID); !slices.Equal(itemNames(s), []string{"x1"}) {
		t.Errorf("items after the refresh: %v", itemNames(s))
	}
}

// A clear on Main goes to the analyzers with the catalog, and the items
// do not come back at a refresh or after a restart.
func TestClearOnMain(t *testing.T) {
	dir := t.TempDir()
	open := func(id storage.Identity) storage.Store { return storage.NewFile(dir, id) }
	main := NewManager(100, "")
	main.SetStore(open(testID(t, "main")))
	mustSync(t, main, catalogDef("c", 1))
	an := ingestor(t, open, "an-a")
	mustSync(t, an, main.Definitions()...)
	offerTraces(an, flowReq(), spanNamed("c-old"))
	mustSave(t, an)
	mustRefresh(t, main)
	time.Sleep(time.Millisecond)
	if err := main.Clear("c"); err != nil {
		t.Fatal(err)
	}
	mustRefresh(t, main) // the analyzer does not know of the clear yet
	s, _ := main.Session("c")
	if n := itemNames(s); len(n) != 0 {
		t.Errorf("cleared items came back: %v", n)
	}
	mustSync(t, an, main.Definitions()...)
	if as, _ := an.Session("c"); len(as.Records()) != 0 {
		t.Error("the analyzer keeps the cleared items")
	}
	offerTraces(an, flowReq(), spanNamed("c-new"))
	mustSave(t, an)
	mustRefresh(t, main)
	if n := itemNames(s); !slices.Equal(n, []string{"c-new"}) {
		t.Errorf("items after the clear: %v", n)
	}
}

// The items of a capture that the retention removed also leave Main.
func TestRefreshRemovesGone(t *testing.T) {
	dir := t.TempDir()
	open := func(id storage.Identity) storage.Store { return storage.NewFile(dir, id) }
	an := ingestor(t, open, "an-a")
	fill(t, an, "c", "c1")
	mustSave(t, an)
	main := NewManager(100, "")
	main.SetStore(open(testID(t, "main")))
	mustSync(t, main, catalogDef("c", 1))
	mustRefresh(t, main)
	if err := main.Store().Delete("c"); err != nil {
		t.Fatal(err)
	}
	mustRefresh(t, main)
	if s, _ := main.Session("c"); len(s.Records()) != 0 {
		t.Error("the items stay without a partition")
	}
}

// After a restart, a cleared capture stays empty, and a capture with a new
// signal does not show the items of the old one.
func TestRestartAfterClearAndNewSignal(t *testing.T) {
	dir := t.TempDir()
	open := func(id storage.Identity) storage.Store { return storage.NewFile(dir, id) }
	m := ingestor(t, open, "one")
	fill(t, m, "a", "a1")
	fill(t, m, "b", "b1")
	mustSave(t, m)
	m = ingestor(t, open, "one") // the items are now in the partition of an older boot
	time.Sleep(time.Millisecond)
	if err := m.Clear("a"); err != nil {
		t.Fatal(err)
	}
	if err := m.Clear("none"); err == nil {
		t.Error("an unknown capture was cleared")
	}
	if _, err := m.Update("b", Definition{Signal: model.Logs, Persist: true}); err != nil {
		t.Fatal(err)
	}
	d, err := m.Update("a", Definition{Signal: model.Traces, Persist: true})
	if err != nil || d.Cleared.IsZero() {
		t.Errorf("an update lost the time of the clear: %v %+v", err, d)
	}
	mustSave(t, m)
	m = ingestor(t, open, "one")
	for _, id := range []string{"a", "b"} {
		if s, _ := m.Session(id); len(s.Records()) != 0 {
			t.Errorf("%s has %v after the restart", id, itemNames(s))
		}
	}
}

// gate stops the first Save until open closes.
type gate struct {
	storage.Store
	saving, open chan struct{}
}

func (g gate) Save(c storage.Capture) error {
	close(g.saving)
	<-g.open
	return g.Store.Save(c)
}

// A delete during a save removes the stored copy also.
func TestDeleteDuringSave(t *testing.T) {
	st := storage.NewFile(t.TempDir(), testID(t, "one"))
	g := gate{st, make(chan struct{}), make(chan struct{})}
	m := NewManager(100, "")
	m.SetStore(g)
	fill(t, m, "a", "a1")
	saved, deleted := make(chan error), make(chan error)
	go func() { saved <- m.Save() }()
	<-g.saving
	go func() { deleted <- m.Delete("a") }()
	for {
		if _, err := m.Definition("a"); err != nil {
			break
		}
	}
	close(g.open)
	if err := <-saved; err != nil {
		t.Fatal(err)
	}
	if err := <-deleted; err != nil {
		t.Fatal(err)
	}
	if caps, _ := st.Load(); len(caps) != 0 {
		t.Error("the deleted capture is stored")
	}
}
