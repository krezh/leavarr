// Package web embeds the built frontend in the binary.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the built frontend, rooted at the directory with index.html.
func Dist() (fs.FS, error) {
	return fs.Sub(dist, "dist")
}
