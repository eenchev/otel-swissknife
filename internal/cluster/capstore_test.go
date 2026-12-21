package cluster

import (
	"errors"
	"fmt"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
	"github.com/eenchev/otel-swissknife/internal/storage"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func TestPrefixedBlobs(t *testing.T) {
	for name, open := range objstoretest.Backends(t) {
		t.Run(name, func(t *testing.T) {
			st := open()
			b, err := CaptureBlobs(st, "default")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := b.Get(t.Context(), "c/x", 10); !errors.Is(err, storage.ErrNoBlob) {
				t.Fatalf("missing: %v", err)
			}
			for i := range listPage + 5 { // more than one page
				if err := b.Put(t.Context(), fmt.Sprintf("c/%05d", i), []byte("v")); err != nil {
					t.Fatal(err)
				}
			}
			list, err := b.List(t.Context(), "c/")
			if err != nil || len(list) != listPage+5 || list[0].Key != "c/00000" {
				t.Fatalf("list %d %v", len(list), err)
			}
			if _, err := b.Get(t.Context(), "c/00000", 0); !errors.Is(err, storage.ErrTooLarge) {
				t.Fatalf("over the cap: %v", err)
			}
			if err := b.Delete(t.Context(), "c/00000"); err != nil {
				t.Fatal(err)
			}
			// The archive keys stay apart.
			if objs, _ := st.List(t.Context(), "captures/v1/default/c/", "", 1); len(objs) != 1 {
				t.Fatalf("namespace: %+v", objs)
			}
			if _, err := StatsBlobs(st, "default", "ingestor", "../x"); err == nil {
				t.Fatal("a bad instance id is a key part")
			}
		})
	}
}

// Two analyzers save in the shared storage, all captures (also without
// persist: true); Main reads the items of both.
func TestCapturesInSharedStorage(t *testing.T) {
	st := objstoretest.Backends(t)["file"]()
	b, err := CaptureBlobs(st, "default")
	if err != nil {
		t.Fatal(err)
	}
	def := capture.Definition{ID: "c", Signal: model.Traces, Version: 1} // persist: false
	manager := func(instance string) *capture.Manager {
		id, err := storage.NewIdentity(instance, "")
		if err != nil {
			t.Fatal(err)
		}
		m := capture.NewManager(100, "")
		m.SetStore(storage.OpenShared(b, id, 0))
		if _, err := m.Sync([]capture.Definition{def}); err != nil {
			t.Fatal(err)
		}
		return m
	}
	for _, an := range []string{"an-a", "an-b"} {
		m := manager(an)
		m.SetPersistAll(true)
		req := testutil.Traces("svc", testutil.Span(1, 1, 0, an, 0, 1, false))
		model.WalkTraces(req, func(v *model.View) { m.Offer(v, nil) })
		if err := m.Save(); err != nil {
			t.Fatal(err)
		}
	}
	main := manager("main")
	if err := main.Refresh(); err != nil {
		t.Fatal(err)
	}
	s, _ := main.Session("c")
	if n := len(s.Records()); n != 2 {
		t.Fatalf("Main sees %d items, want 2", n)
	}
}
