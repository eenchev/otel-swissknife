// Package web holds the UI's TypeScript sources and embeds its build.
// `npm run build` (make web-build) writes dist/. Git keeps only
// dist/.gitkeep: the release builds, the image and `make build` build the
// UI first. A plain `go build` without it gives a binary whose UI page says
// how to build the UI.
package web

import "embed"

// Dist is the built UI.
//
//go:embed all:dist
var Dist embed.FS
