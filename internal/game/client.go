package game

import (
	"embed"
	"io/fs"
	"net/http"
)

// The browser client: one static page that joins, streams ticks and sends
// inputs through the game API in http.go. Its sprites are borrowed from the
// engine viewer (internal/web), which stays a separate tool.
//
//go:embed static
var static embed.FS

func clientHandler() http.Handler {
	sub, err := fs.Sub(static, "static")
	if err != nil {
		panic(err) // the embedded tree is fixed at build time
	}
	return http.FileServerFS(sub)
}
