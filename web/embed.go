// Package web embeds the built Vite/React frontend assets from web/dist so
// the documind binary serves the UI with no external files required.
package web

import "embed"

// DistFS contains the compiled static frontend files under dist/.
//
//go:embed all:dist
var DistFS embed.FS
