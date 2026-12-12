// Package web serves the browser viewer: a single static page that draws a
// world's grid from the control API (see docs/control-api.md). It reads and
// drives worlds only through that API, so it cannot affect results.
package web

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed static
var static embed.FS

// Handler serves the viewer's static files from /.
func Handler() http.Handler {
	sub, err := fs.Sub(static, "static")
	if err != nil {
		panic(err) // the embedded tree is fixed at build time
	}
	return http.FileServerFS(sub)
}
