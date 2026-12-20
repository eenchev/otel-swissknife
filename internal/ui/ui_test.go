package ui

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

// A build must point at its assets. Without a build (git keeps only
// web/dist/.gitkeep), the UI is the page that says how to build it.
func TestBuiltUIIsEmbedded(t *testing.T) {
	index, err := fs.ReadFile(FS(), "index.html")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(index), "The UI is not in this binary") {
		t.Skip("web/dist has no build (run make web-build)")
	}
	assets, err := fs.Glob(FS(), "assets/index-*.js")
	if err != nil || len(assets) != 1 {
		t.Fatalf("want one built script, got %v (%v)", assets, err)
	}
	if !strings.Contains(string(index), "/"+assets[0]) {
		t.Errorf("index.html does not load %s", assets[0])
	}
}

func TestNotBuiltPage(t *testing.T) {
	ui := fsOf(fstest.MapFS{"dist/.gitkeep": {}}, "dist")
	index, err := fs.ReadFile(ui, "index.html")
	if err != nil || !strings.Contains(string(index), "make build") {
		t.Fatalf("stub page: %v", err)
	}
	built := fsOf(fstest.MapFS{"dist/index.html": {Data: []byte("app")}}, "dist")
	if b, _ := fs.ReadFile(built, "index.html"); string(b) != "app" {
		t.Error("a build is not served")
	}
}

// The tab icon is the project's logo itself: web/public/logo.svg, which the
// build copies into dist, must stay a copy of docs/logo.svg.
func TestTabIconIsTheProjectsLogo(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("..", "..", "docs", "logo.svg"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join("..", "..", "web", "public", "logo.svg"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Error("web/public/logo.svg differs from docs/logo.svg; copy docs/logo.svg to web/public/logo.svg")
	}
	index, err := os.ReadFile(filepath.Join("..", "..", "web", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(index), `rel="icon" type="image/svg+xml" href="/logo.svg"`) {
		t.Error("web/index.html does not use /logo.svg as its icon")
	}
}

// The image builds the UI with the Node of web/.nvmrc.
func TestDockerfileNodeIsNvmrc(t *testing.T) {
	nvmrc, err := os.ReadFile(filepath.Join("..", "..", "web", ".nvmrc"))
	if err != nil {
		t.Fatal(err)
	}
	docker, err := os.ReadFile(filepath.Join("..", "..", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^ARG NODE_VERSION=(\S+)$`).FindSubmatch(docker)
	if len(m) < 2 || string(m[1]) != strings.TrimSpace(string(nvmrc)) {
		t.Errorf("Dockerfile NODE_VERSION %q, web/.nvmrc %q", m, nvmrc)
	}
}
