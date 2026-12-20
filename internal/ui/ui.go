// Package ui serves the web UI: the Preact + TypeScript app in web/, built
// with `npm run build` into web/dist and embedded.
package ui

import (
	"embed"
	"io/fs"

	"github.com/eenchev/otel-swissknife/web"
)

// notBuilt is the page of a binary built without the UI.
//
//go:embed notbuilt
var notBuilt embed.FS

// FS returns the built UI files, rooted at web/dist. Without a build, it
// has only a page that says so.
func FS() fs.FS { return fsOf(web.Dist, "dist") }

func fsOf(files fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(files, dir)
	if err != nil {
		panic(err)
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return fsOf(notBuilt, "notbuilt")
	}
	return sub
}
