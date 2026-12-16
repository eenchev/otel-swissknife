package ui

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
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

// The tab icon is the project's logo itself: web/public/logo.svg, which the
// build copies into dist, must stay a copy of docs/logo.svg.
func TestTabIconIsTheProjectsLogo(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("..", "..", "docs", "logo.svg"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := fs.ReadFile(FS(), "logo.svg")
	if err != nil {
		t.Fatalf("web/dist/logo.svg is missing (run make web-build): %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Error("web/dist/logo.svg differs from docs/logo.svg; copy docs/logo.svg to web/public/logo.svg and run make web-build")
	}
	index, err := fs.ReadFile(FS(), "index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(index), `rel="icon" type="image/svg+xml" href="/logo.svg"`) {
		t.Error("index.html does not use /logo.svg as its icon")
	}
}
