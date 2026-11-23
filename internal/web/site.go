// Package web embeds and serves the public Nebula website.
//
// The page is part of the binary: one file is the whole server, there is no
// document root to mount and no directory to copy next to it. Its only external
// references are its own stylesheet, its own script and the download links,
// which point at the distribution host.
package web

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed site
var assets embed.FS

// root is the document root inside the embedded tree.
const root = "site"

// site returns the document root of the embedded page.
func site() fs.FS {
	sub, err := fs.Sub(assets, root)
	if err != nil {
		// The tree is embedded at build time, so this cannot fail unless the
		// package itself does not compile.
		panic("web: embedded site: " + err.Error())
	}
	return sub
}

// Exists reports whether urlPath names a file the site really has. Anything else
// is answered by the server's own JSON 404, so a mistyped release path does not
// look like a missing page.
func Exists(urlPath string) bool {
	name := strings.Trim(strings.TrimSpace(urlPath), "/")
	if name == "" {
		return true // the page itself
	}
	if !fs.ValidPath(name) {
		return false
	}
	info, err := fs.Stat(site(), name)
	return err == nil && !info.IsDir()
}

// Handler serves the embedded website with the headers a public page needs.
func Handler() http.Handler {
	files := http.FileServerFS(site())
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The page loads only its own stylesheet and script and links outward
		// only through <a>, so everything else is refused by the browser: an
		// injected script, an inline style, a foreign frame.
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; "+
				"connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		files.ServeHTTP(w, r)
	})
}
