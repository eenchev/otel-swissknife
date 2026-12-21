package objstore_test

import (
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
