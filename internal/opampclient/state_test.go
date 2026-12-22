package opampclient

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/objstore"
)

func TestStores(t *testing.T) {
	shared, err := objstore.NewFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, err := NewSharedStore(shared, "default")
	if err != nil {
		t.Fatal(err)
	}
	for name, st := range map[string]Store{
		"memory": NewFileStore(""), "file": NewFileStore(filepath.Join(t.TempDir(), "new")), "shared": main,
	} {
		first, err := Load(t.Context(), st)
		if err != nil || first.UID == "" {
			t.Fatalf("%s: %+v %v", name, first, err)
		}
		first.Hash, first.Config = "ab", "response_mode: async"
		if err := st.Save(t.Context(), first); err != nil {
			t.Fatal(err)
		}
		again, err := Load(t.Context(), st)
		if err != nil || again != first {
			t.Errorf("%s: %+v %v, want %+v", name, again, err, first)
		}
		if set, err := again.Settings(); err != nil || *set.ResponseMode != "async" {
			t.Errorf("%s: settings %+v %v", name, set, err)
		}
	}
	if _, err := NewSharedStore(shared, "../x"); err == nil {
		t.Error("a bad tenant")
	}
}

func TestBadState(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, stateFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(t.Context(), NewFileStore(dir)); err == nil || !strings.Contains(err.Error(), stateFile) {
		t.Errorf("a broken file: %v", err)
	}
	file := filepath.Join(dir, stateFile)
	if _, err := Load(t.Context(), NewFileStore(file)); err == nil {
		t.Error("the folder is a file")
	}
	st, err := objstore.NewFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, _ := NewSharedStore(st, "default")
	if _, err := st.Put(t.Context(), "opamp/v1/default/client.json", []byte("[")); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(t.Context(), s); err == nil {
		t.Error("a broken object")
	}
}
