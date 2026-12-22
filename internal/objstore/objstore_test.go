package objstore_test

import (
	"fmt"
	"strconv"
	"sync"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
)

func TestConformance(t *testing.T) {
	for name, open := range objstoretest.Backends(t) {
		t.Run(name, func(t *testing.T) { objstoretest.Run(t, open) })
	}
}

func TestCheckPart(t *testing.T) {
	for _, id := range []string{"a", "ing-1", "A_b-9"} {
		if err := objstore.CheckPart("instance", id); err != nil {
			t.Errorf("%q: %v", id, err)
		}
	}
	for _, id := range []string{"", "a/b", "..", "a b", string(make([]byte, 65))} {
		if err := objstore.CheckPart("instance", id); err == nil {
			t.Errorf("%q: no error", id)
		}
	}
}

func TestListAll(t *testing.T) {
	st, err := objstore.NewFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const n = 2*1000 + 5 // more than two pages
	for i := range n {
		if _, err := st.Put(t.Context(), fmt.Sprintf("p/%05d", i), []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Put(t.Context(), "q/other", []byte("x")); err != nil {
		t.Fatal(err)
	}
	objs, err := objstore.ListAll(t.Context(), st, "p/")
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != n || objs[0].Key != "p/00000" || objs[n-1].Key != fmt.Sprintf("p/%05d", n-1) {
		t.Fatalf("%d objects, first %s", len(objs), objs[0].Key)
	}
}

// A delete that empties a folder does not break a write to it at the same
// moment.
func TestFileWriteDuringDelete(t *testing.T) {
	st, err := objstore.NewFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Go(func() {
			key := "a/b/" + strconv.Itoa(w)
			for range 500 {
				if _, err := st.Create(t.Context(), key, []byte("x")); err != nil {
					t.Errorf("create: %v", err)
					return
				}
				if err := st.Delete(t.Context(), key); err != nil {
					t.Errorf("delete: %v", err)
					return
				}
			}
		})
	}
	wg.Wait()
}
