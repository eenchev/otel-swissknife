package e2e

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/analyzer"
	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// Main owns the captures: it publishes the catalog, the analyzer applies
// it and saves the items to the shared capture store, Main shows them. A
// capture that Main deletes goes away on the analyzer too.
func TestCaptureCatalogSync(t *testing.T) {
	ctx := t.Context()
	sh := newShared(t)
	capDir := t.TempDir()
	id := func(instance string) storage.Identity {
		return storage.Identity{Tenant: storage.DefaultTenant, Part: storage.Part{Ingestor: instance, Boot: "boot-1"}}
	}

	main := capture.NewManager(100, "")
	main.SetStore(storage.NewFile(capDir, id("main")))
	def := capture.Definition{
		ID: "pay", Name: "pay", Signal: model.Traces, Persist: true,
		Match: []capture.Rule{{Field: "name", Op: "prefix", Value: "GET"}},
	}
	if _, err := main.Create(def); err != nil {
		t.Fatal(err)
	}
	mainCats, _ := cluster.NewCatalogs(sh.st, storage.DefaultTenant)
	if rev, err := mainCats.Publish(ctx, main.Definitions(), time.Now()); err != nil || rev != 1 {
		t.Fatalf("publish: %d %v", rev, err)
	}

	in := startIngestor(t, sh)
	rd := startReader(t, sh)
	rd.p.Captures.SetStore(storage.NewFile(capDir, id("an-1")))
	anCats, _ := cluster.NewCatalogs(sh.st, storage.DefaultTenant)
	applyCatalog(t, anCats, rd.p.Captures)
	an := analyzer.New(sh.ar, archive.Instance{ID: "an-1", Boot: "boot-1"}, pipeHandler{p: rd.p},
		analyzer.Config{Poll: 10 * time.Millisecond, CommitEvery: 10 * time.Millisecond})
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { an.Run(runCtx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	if _, err := exportTraces(t, in.addr[receiver.GRPC], sampleTraces()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the analyzer saved the event", func() bool { return checkpointEvents(t, sh.ar) == 1 })

	if err := main.Refresh(); err != nil {
		t.Fatal(err)
	}
	s, _ := main.Session("pay")
	if recs := s.Records(); len(recs) != 1 || recs[0].Name != "GET /pay" {
		t.Fatalf("Main shows %d items, want the span of the analyzer", len(recs))
	}

	if err := main.Delete("pay"); err != nil {
		t.Fatal(err)
	}
	if rev, _ := mainCats.Publish(ctx, main.Definitions(), time.Now()); rev != 2 {
		t.Fatalf("revision %d, want 2", rev)
	}
	applyCatalog(t, anCats, rd.p.Captures)
	if got := rd.p.Captures.Definitions(); len(got) != 0 {
		t.Errorf("the analyzer kept %v", got)
	}
}

func applyCatalog(t *testing.T, cats *cluster.Catalogs, m *capture.Manager) {
	t.Helper()
	cat, changed, err := cats.Read(t.Context())
	if err != nil || !changed {
		t.Fatalf("read: changed %v, %v", changed, err)
	}
	if _, err := m.Sync(cat.Definitions); err != nil {
		t.Fatal(err)
	}
	if !slices.EqualFunc(m.Definitions(), cat.Definitions, func(a, b capture.Definition) bool { return a.ID == b.ID }) {
		t.Fatalf("applied %v, catalog %v", m.Definitions(), cat.Definitions)
	}
}
