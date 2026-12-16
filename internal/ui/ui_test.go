package ui

import (
	"io/fs"
	"strings"
	"testing"
)

// The committed build must be there and point at its assets.
func TestBuiltUIIsEmbedded(t *testing.T) {
	index, err := fs.ReadFile(FS(), "index.html")
	if err != nil {
		t.Fatalf("web/dist/index.html is missing (run make web-build): %v", err)
	}
	assets, err := fs.Glob(FS(), "assets/index-*.js")
	if err != nil || len(assets) != 1 {
		t.Fatalf("want one built script, got %v (%v)", assets, err)
	}
	if !strings.Contains(string(index), "/"+assets[0]) {
		t.Errorf("index.html does not load %s", assets[0])
	}
}
