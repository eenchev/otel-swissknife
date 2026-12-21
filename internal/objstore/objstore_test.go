package objstore_test

import (
	"fmt"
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
