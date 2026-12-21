package releaseserve

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// installerSetup is a server whose installer component has a real release behind
// it, so the download route can be exercised end to end.
func installerSetup(t *testing.T) *testSetup {
	t.Helper()
	s := newTestServer(t, func(c *Config) {
		c.Installer = Component{
			Name: "installer",
			Repo: "artem205455/Nebula-Installer",
			Tag:  "installer-stable",
		}
	})
	s.fake.releases["artem205455/Nebula-Installer@installer-stable"] = &fakeRelease{
		tag: "installer-stable",
		assets: map[string][]byte{
			InstallerAsset:    []byte("MZ installer bytes"),
			InstallerChecksum: []byte("6d0a1f  " + InstallerAsset + "\n"),
		},
	}
	return s
}

// TestSiteIsServedAtTheRoot is the page a visitor gets on the download host: the
// site, not a JSON dump of the route table.
func TestSiteIsServedAtTheRoot(t *testing.T) {
	s := newTestServer(t, nil)

	resp, body := get(t, s.http.URL+"/", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d (%s)", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("content type = %q", ct)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
		t.Fatalf("content security policy = %q", csp)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("x-content-type-options = %q", got)
	}
	page := string(body)
	if !strings.Contains(page, "/assets/logo.svg") {
		t.Fatalf("the page does not show the project mark: %s", page)
	}
	if !strings.Contains(page, `href="`+DefaultPublicBaseURL+"/installer/stable/"+InstallerAsset+`"`) {
		t.Fatalf("the download button does not lead to the installer at %s:\n%s", DefaultPublicBaseURL, page)
	}
	// The distribution server's own port and any loopback address must never
	// reach the page. The gateway's public port does belong there, so the
	// internal one is named exactly: a ":39" prefix also matches the public
	// 39079 the download links must use.
	for _, internal := range []string{"127.0.0.1", "localhost", "[::1]", ":39080"} {
		if strings.Contains(page, internal) {
			t.Fatalf("the page leaks the internal address %q:\n%s", internal, page)
		}
	}
}

// TestSiteFilesAreServed checks the two files the page needs and the site's own
// 404, which the server answers as JSON like every other unknown route.
func TestSiteFilesAreServed(t *testing.T) {
	s := newTestServer(t, nil)

	style, css := get(t, s.http.URL+"/assets/style.css", nil)
	if style.StatusCode != http.StatusOK {
		t.Fatalf("style.css: status = %d", style.StatusCode)
	}
	if ct := style.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/css") {
		t.Fatalf("style.css content type = %q", ct)
	}
	if !strings.Contains(string(css), "--bg") {
		t.Fatal("style.css does not look like the page's stylesheet")
	}

	script, js := get(t, s.http.URL+"/assets/site.js", nil)
	if script.StatusCode != http.StatusOK {
		t.Fatalf("site.js: status = %d", script.StatusCode)
	}
	if ct := script.Header.Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("site.js content type = %q", ct)
	}
	if len(js) == 0 {
		t.Fatal("site.js is empty")
	}

	resp, body := get(t, s.http.URL+"/nothing/here", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
	if got := errorCode(resp); got != CodeNotFound {
		t.Fatalf("unknown site path answered %q, want the server's JSON %q (body %s)", got, CodeNotFound, body)
	}
}

// TestSiteMarkIsServed checks the mark the website embeds. The site keeps its own
// copy: the installer window uses the original PNG, so the two are no longer the
// same file and are no longer compared byte for byte.
func TestSiteMarkIsServed(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("..", "web", "site", "assets", "logo.svg"))
	if err != nil {
		t.Fatalf("the site mark is missing: %v", err)
	}

	s := newTestServer(t, nil)
	resp, body := get(t, s.http.URL+"/assets/logo.svg", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("logo.svg: status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "image/svg") {
		t.Fatalf("logo.svg content type = %q", ct)
	}
	if !bytes.Equal(body, want) {
		t.Fatal("the served mark differs from the site's logo.svg")
	}
}

// TestInstallerIsServedAsAnExecutable is the download the site links to: an EXE
// with an EXE content type, its checksum, and nothing else from that repository.
func TestInstallerIsServedAsAnExecutable(t *testing.T) {
	s := installerSetup(t)

	resp, body := get(t, s.http.URL+"/installer/stable/"+InstallerAsset, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d (%s)", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/vnd.microsoft.portable-executable" {
		t.Fatalf("the installer is served as %q, not as an executable", ct)
	}
	if got, want := resp.Header.Get("Content-Length"), strconv.Itoa(len("MZ installer bytes")); got != want {
		t.Fatalf("content length = %q, want %q", got, want)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, InstallerAsset) {
		t.Fatalf("content disposition = %q", cd)
	}

	sum, sumBody := get(t, s.http.URL+"/installer/stable/"+InstallerChecksum, nil)
	if sum.StatusCode != http.StatusOK {
		t.Fatalf("checksum: status = %d", sum.StatusCode)
	}
	if ct := sum.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("checksum content type = %q", ct)
	}
	if !strings.Contains(string(sumBody), InstallerAsset) {
		t.Fatalf("checksum body = %q", sumBody)
	}

	for _, name := range []string{"launcher-manifest.json", "NebulaInstaller.bat", "../NebulaInstaller.exe"} {
		bad, detail := get(t, s.http.URL+"/installer/stable/"+name, nil)
		if bad.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", name, bad.StatusCode)
		}
		if !strings.Contains(string(detail), InstallerAsset) {
			t.Fatalf("%s: the refusal should name what the installer publishes: %s", name, detail)
		}
	}
}

// TestApiAdvertisesThePublicAddresses keeps the machine readable route list and
// the configuration in agreement.
func TestApiAdvertisesThePublicAddresses(t *testing.T) {
	s := installerSetup(t)
	cfg := s.server.cfg

	resp, body := get(t, s.http.URL+"/api", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	for _, want := range []string{
		`"site": "` + cfg.SiteURL + `"`,
		`"installer": "` + cfg.InstallerURL() + `"`,
		"/launcher/stable/launcher-manifest.json",
		"/client/stable/client-manifest.json",
	} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("/api does not contain %q: %s", want, body)
		}
	}
	if strings.Contains(string(body), ":3908") {
		t.Fatalf("/api leaks an internal port: %s", body)
	}
}

// TestHealthSaysNothingButThatItAnswers is what a public probe may say: which
// build answers and which component it serves, and no token, repository, cache
// lifetime, strictness switch or internal service address.
func TestHealthSaysNothingButThatItAnswers(t *testing.T) {
	s := installerSetup(t)
	cfg := s.server.cfg

	resp, body := get(t, s.http.URL+"/healthz", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	for _, want := range []string{`"status": "ok"`, `"serveComponent":`} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("health does not say %q: %s", want, body)
		}
	}
	for _, leak := range []string{
		"test-token", "tokenConfigured", `"repo"`, `"tag"`, "assetCacheTTL",
		"strictManifest", "publicBaseURL", "skins", ":3908", cfg.SkinsURL,
	} {
		if leak != "" && strings.Contains(string(body), leak) {
			t.Fatalf("health says %q: %s", leak, body)
		}
	}
}

// TestSiteLinksMatchTheConfiguredHost ties the static page to the configuration:
// if the distribution origin changes in the config, this fails instead of
// shipping a page whose download button points at the old host.
func TestSiteLinksMatchTheConfiguredHost(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("..", "web", "site", "index.html"))
	if err != nil {
		// The page is embedded in internal/web while this package is its
		// neighbour; the relative path is stable inside the repository.
		t.Fatalf("the site page is missing: %v", err)
	}
	html := string(page)
	for _, want := range []string{
		DefaultPublicBaseURL + "/installer/stable/" + InstallerAsset,
		DefaultPublicBaseURL + "/installer/stable/" + InstallerChecksum,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("the page does not link to %q; the site and the server configuration disagree", want)
		}
	}
	if strings.Contains(html, "{{") {
		t.Fatal("the page still contains template markers")
	}
}

// TestConfigDefaultsToTheProductionAddresses covers a server started without an
// environment file: it must still report the real public names.
func TestConfigDefaultsToTheProductionAddresses(t *testing.T) {
	t.Setenv("PUBLIC_BASE_URL", "")
	t.Setenv("SITE_URL", "")
	t.Setenv("GITHUB_TOKEN", "")

	cfg := FromEnv("test")
	if cfg.PublicBaseURL != DefaultPublicBaseURL {
		t.Fatalf("PublicBaseURL = %q, want %q", cfg.PublicBaseURL, DefaultPublicBaseURL)
	}
	if cfg.SiteURL != DefaultSiteURL {
		t.Fatalf("SiteURL = %q, want %q", cfg.SiteURL, DefaultSiteURL)
	}
	if got, want := cfg.InstallerURL(), DefaultPublicBaseURL+"/installer/stable/NebulaInstaller.exe"; got != want {
		t.Fatalf("InstallerURL() = %q, want %q", got, want)
	}
	if cfg.ValidateNames() != nil {
		t.Fatalf("the default names must validate: %v", cfg.ValidateNames())
	}
}
