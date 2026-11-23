package website

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fetch runs one request through the site handler.
func fetch(t *testing.T, handler http.Handler, path string) (*http.Response, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec.Result(), rec.Body.String()
}

// TestPageCarriesTheConfiguredAddresses is the point of the templating: the page
// is built from the server's own configuration, so a public link can never name
// another host or an internal port.
func TestPageCarriesTheConfiguredAddresses(t *testing.T) {
	site, err := New("https://sentinel.invalid/installer/stable/NebulaInstaller.exe", "https://site.invalid", "9.9.9")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	resp, page := fetch(t, site.Handler(), "/")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("content type = %q", ct)
	}
	if !strings.Contains(page, `href="https://sentinel.invalid/installer/stable/NebulaInstaller.exe"`) {
		t.Fatalf("the download button does not use the configured address:\n%s", page)
	}
	if !strings.Contains(page, `href="https://site.invalid/"`) {
		t.Fatalf("the page does not name its own address:\n%s", page)
	}
	if strings.Contains(page, "{{") {
		t.Fatalf("an unreplaced marker reached the page:\n%s", page)
	}
	// Nothing production-specific is written into the template: a deployment with
	// another origin gets exactly that origin and no leftover host name.
	for _, leaked := range []string{"nebula.xyz.ci", "151.115.98.31", "localhost", "127.0.0.1"} {
		if strings.Contains(page, leaked) {
			t.Fatalf("the template carries %q independently of the configuration:\n%s", leaked, page)
		}
	}
	if got := resp.Header.Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'self'") {
		t.Fatalf("content security policy = %q", got)
	}
}

// TestSiteFilesAreServed checks the two files the page needs, and the 404 the
// handler gives for anything else.
func TestSiteFilesAreServed(t *testing.T) {
	site, err := New("https://sentinel.invalid/x.exe", "https://site.invalid", "1.0.0")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	handler := site.Handler()

	style, body := fetch(t, handler, "/styles.css")
	if style.StatusCode != http.StatusOK {
		t.Fatalf("styles.css: status = %d", style.StatusCode)
	}
	if ct := style.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/css") {
		t.Fatalf("styles.css content type = %q", ct)
	}
	if !strings.Contains(body, "--accent") {
		t.Fatal("styles.css does not look like the stylesheet")
	}

	mark, svg := fetch(t, handler, "/logo.svg")
	if mark.StatusCode != http.StatusOK {
		t.Fatalf("logo.svg: status = %d", mark.StatusCode)
	}
	if ct := mark.Header.Get("Content-Type"); !strings.HasPrefix(ct, "image/svg") {
		t.Fatalf("logo.svg content type = %q", ct)
	}
	if !strings.Contains(svg, "<svg") {
		t.Fatal("logo.svg does not look like the mark")
	}
}

func TestExistsAcceptsOnlyRealFiles(t *testing.T) {
	site, err := New("https://sentinel.invalid/x.exe", "https://site.invalid", "1.0.0")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for _, path := range []string{"/", "", "/styles.css", "/logo.svg"} {
		if !site.Exists(path) {
			t.Fatalf("%q must exist", path)
		}
	}
	for _, path := range []string{"/nothing-here", "/../etc/passwd", "/..%2fetc%2fpasswd"} {
		if site.Exists(path) {
			t.Fatalf("%q must not be treated as a site file", path)
		}
	}
}

// TestTheTemplateIsNeverServed is the one thing the site must not do: the raw
// index.html still holds the markers, so it is redirected, not served.
func TestTheTemplateIsNeverServed(t *testing.T) {
	site, err := New("https://sentinel.invalid/x.exe", "https://site.invalid", "1.0.0")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	resp, body := fetch(t, site.Handler(), "/index.html")
	if resp.StatusCode != http.StatusMovedPermanently {
		t.Fatalf("status = %d, want a redirect away from the template", resp.StatusCode)
	}
	if strings.Contains(body, "{{") {
		t.Fatalf("the template was served: %s", body)
	}
	if loc := resp.Header.Get("Location"); loc != "./" {
		t.Fatalf("redirect location = %q", loc)
	}
}

func TestNewRefusesAnEmptyInstallerAddress(t *testing.T) {
	if _, err := New("", "https://site.invalid", "1.0.0"); err == nil {
		t.Fatal("a site without a download address would ship a dead button")
	}
}

// TestNewFromDir proves WEB_ROOT works and that a broken directory is reported
// instead of serving an empty page.
func TestNewFromDir(t *testing.T) {
	dir := t.TempDir()
	site, err := NewFromDir(dir, "https://sentinel.invalid/x.exe", "https://site.invalid", "1.0.0")
	if err == nil {
		t.Fatalf("a directory without index.html must be refused, got %v", site)
	}

	page := `<!doctype html><html><body><a href="{{INSTALLER_URL}}">get</a></body></html>`
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}
	site, err = NewFromDir(dir, "https://sentinel.invalid/x.exe", "https://site.invalid", "1.0.0")
	if err != nil {
		t.Fatalf("NewFromDir: %v", err)
	}
	_, body := fetch(t, site.Handler(), "/")
	if !strings.Contains(body, "https://sentinel.invalid/x.exe") {
		t.Fatalf("the override page was not rendered: %s", body)
	}

	if _, err := NewFromDir(filepath.Join(dir, "missing"), "https://x.invalid/a", "https://y.invalid", "1"); err == nil {
		t.Fatal("a missing WEB_ROOT must be reported")
	}
}

func TestEmbeddedFiles(t *testing.T) {
	site, err := New("https://sentinel.invalid/x.exe", "https://site.invalid", "1.0.0")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	names, err := site.FileNames()
	if err != nil {
		t.Fatalf("FileNames: %v", err)
	}
	want := map[string]bool{"index.html": false, "styles.css": false, "logo.svg": false}
	for _, name := range names {
		if _, ok := want[name]; ok {
			want[name] = true
		}
	}
	for name, found := range want {
		if !found {
			t.Fatalf("%s is not embedded; the site would be served without it", name)
		}
	}
}
