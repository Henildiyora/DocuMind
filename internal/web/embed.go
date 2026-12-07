// Package web embeds the Vite production build for the Go server.
package web

import "embed"

//go:embed all:dist
var Dist embed.FS
