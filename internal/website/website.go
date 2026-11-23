// Package website serves the Nebula landing page.
//
// The page is embedded in the binary, so one file is the whole server: no
// document root to mount, no working directory to get wrong, nothing to copy
// next to the binary on the host. WEB_ROOT overrides it with a directory when
// the page has to be updated without a rebuild.
//
// The download button is not written into the HTML. It is filled in from the
// server's configuration, which is how an internal host or port can never end up
// in a public link.
package website

import (
	"embed"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"os"
	"strings"
)

//go:embed site
var embedded embed.FS

// files is the embedded document root.
const root = "site"

// Template markers the page carries instead of a hardcoded address.
const (
	tokenInstallerURL = "{{INSTALLER_URL}}"
	tokenSiteURL      = "{{SITE_URL}}"
	tokenVersion      = "{{VERSION}}"
)

// Site is the landing page and its assets.
type Site struct {
	files fs.FS
	index []byte
}

// New builds the site from the embedded copy.
func New(installerURL, siteURL, version string) (*Site, error) {
	sub, err := fs.Sub(embedded, root)
	if err != nil {
		return nil, fmt.Errorf("website: embedded root: %w", err)
	}
	return newSite(sub, installerURL, siteURL, version)
}

// NewFromDir builds the site from a directory instead of the embedded copy.
func NewFromDir(dir, installerURL, siteURL, version string) (*Site, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("website: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("website: %s is not a directory", dir)
	}
	return newSite(os.DirFS(dir), installerURL, siteURL, version)
}

func newSite(files fs.FS, installerURL, siteURL, version string) (*Site, error) {
	if strings.TrimSpace(installerURL) == "" {
		return nil, fmt.Errorf("website: the installer address is empty, so the download button would lead nowhere")
	}
	raw, err := fs.ReadFile(files, "index.html")
	if err != nil {
		return nil, fmt.Errorf("website: index.html: %w", err)
	}
	page := strings.NewReplacer(
		tokenInstallerURL, html.EscapeString(installerURL),
		tokenSiteURL, html.EscapeString(strings.TrimRight(siteURL, "/")),
		tokenVersion, html.EscapeString(version),
	).Replace(string(raw))
	if strings.Contains(page, "{{") {
		return nil, fmt.Errorf("website: index.html still contains an unreplaced marker")
	}
	return &Site{files: files, index: []byte(page)}, nil
}

// Handler serves the page at / and its assets below it.
func (s *Site) Handler() http.Handler {
	mux := http.NewServeMux()
	// GET patterns also answer HEAD, so a crawler that only asks for headers is
	// served without a body by net/http itself.
	mux.HandleFunc("GET /{$}", s.handleIndex)
	// index.html is the template the page is rendered from, not a document to
	// hand out: serving it would publish the unreplaced markers.
	mux.HandleFunc("GET /index.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "./", http.StatusMovedPermanently)
	})
	mux.Handle("GET /", s.handleAssets())
	return mux
}

func (s *Site) handleIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", fmt.Sprint(len(s.index)))
	// The page carries the version and the current download address, so it is
	// always revalidated; the files it references are cached.
	w.Header().Set("Cache-Control", "no-cache, must-revalidate")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
	w.Header().Set("Content-Security-Policy",
		"default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; base-uri 'none'; form-action 'none'")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(s.index)
}

// handleAssets serves the rest of the site (the mark, the stylesheet) with a
// short cache: a deployment can replace them, so they are not immutable.
func (s *Site) handleAssets() http.Handler {
	server := http.FileServerFS(s.files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=300")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		server.ServeHTTP(w, r)
	})
}

// Exists reports whether urlPath names a file the site actually has, so a
// request for anything else can be answered with the server's own JSON 404
// instead of the file server's plain-text one.
func (s *Site) Exists(urlPath string) bool {
	name := strings.Trim(strings.TrimSpace(urlPath), "/")
	if name == "" {
		return true
	}
	if !fs.ValidPath(name) {
		return false
	}
	info, err := fs.Stat(s.files, name)
	return err == nil && !info.IsDir()
}

// FileNames lists the files the site carries, for a startup log line and for
// tests that want to prove nothing else is embedded.
func (s *Site) FileNames() ([]string, error) {
	var names []string
	err := fs.WalkDir(s.files, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			names = append(names, path)
		}
		return nil
	})
	return names, err
}
