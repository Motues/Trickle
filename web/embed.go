// Package web embeds the built dashboard.
//
// The authoring sources live under web/src and are built with Vite into
// web/dist. `pnpm --dir web run build` must run before a production Go build;
// the repository keeps a .gitkeep placeholder so `go build ./...` still works
// in a fresh checkout (the handler then reports that the UI was not built).
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the dashboard files rooted at dist, plus whether a built
// index.html is present. A false second value means the UI has not been built
// in this checkout.
func Dist() (fs.FS, bool) {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil, false
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return nil, false
	}
	return sub, true
}
