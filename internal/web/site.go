// Package web embeds and serves the public Nebula website.
package web

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed site
var assets embed.FS

// Handler serves the embedded website without requiring a separate web host.
func Handler() http.Handler {
	sub, err := fs.Sub(assets, "site")
	if err != nil {
		panic(err)
	}
	return http.FileServer(http.FS(sub))
}
