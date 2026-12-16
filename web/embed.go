// Package web holds the UI's TypeScript sources and embeds its build
// (npm run build writes dist/, which is committed).
package web

import "embed"

// Dist is the built UI.
//
//go:embed dist
var Dist embed.FS
