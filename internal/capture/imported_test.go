package capture

import (
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// An imported capture keeps its items and its origin through a save and
// a load; a record of another signal is refused.
func TestImportPersists(t *testing.T) {
	dir := t.TempDir()
	src := NewManager(10, "")
	info, _ := src.Create(Definition{Signal: model.Traces})
	offerTraces(src, flowReq(), spanNamed("a"), spanNamed("b"))
	s, _ := src.Session(info.ID)
	recs := s.Records()

	m := NewManager(10, dir)
	from := Imported{Bundled: time.Unix(1, 0).UTC(), From: "1.0.0", Redacted: true, Masked: 2}
	got, err := m.Import(Definition{Name: "x", Signal: model.Traces, Persist: true}, recs, Counts{Matched: 9}, from)
	if err != nil || got.Buffered != 2 || got.Matched != 9 || got.Persist || !got.Paused {
		t.Fatalf("import %+v %v", got, err)
	}
	spec := got.Definition
	spec.Persist = true
	if _, err := m.Update(got.ID, spec); err != nil {
		t.Fatal(err)
	}
	if err := m.Save(); err != nil {
		t.Fatal(err)
	}
	again := NewManager(10, dir)
	if err := again.Load(); err != nil {
		t.Fatal(err)
	}
	ls, err := again.Session(got.ID)
	if err != nil || ls.Info().Imported == nil || *ls.Info().Imported != from || ls.Info().Buffered != 2 {
		t.Errorf("loaded %+v %v", ls, err)
	}
	if _, err := m.Import(Definition{Signal: model.Logs}, recs, Counts{}, from); err == nil {
		t.Error("traces imported as logs")
	}
}
