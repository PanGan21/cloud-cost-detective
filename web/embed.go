// Package web holds the built web UI. Run "make web" to build it into dist.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// UI returns the files of the built web UI. Before the first build it has no index.html.
func UI() fs.FS {
	ui, err := fs.Sub(dist, "dist")
	if err != nil {
		// fs.Sub fails only for a path that is not valid, and "dist" is valid.
		panic(err)
	}
	return ui
}
