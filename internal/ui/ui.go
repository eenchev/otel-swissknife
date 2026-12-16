// Package ui serves the web UI: the Preact + TypeScript app in web/, built
// with `npm run build` into web/dist, which is committed and embedded.
package ui

import (
	"io/fs"

	"github.com/eenchev/otel-swissknife/web"
)

// FS returns the built UI files, rooted at web/dist.
func FS() fs.FS {
	sub, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
