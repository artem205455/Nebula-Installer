package releaseserve

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	// The helper below is named manifest(...), so the package it builds documents
	// for is imported under a name of its own.
	signedmanifest "github.com/nebula-client/installer/internal/manifest"
	"github.com/nebula-client/installer/internal/signing"
	"github.com/nebula-client/installer/internal/verify"
)

// fakeRelease is one release the fake GitHub API serves.
type fakeRelease struct {
	tag    string
	assets map[string][]byte
}

// fakeGitHub is a minimal stand-in for the two API endpoints the server uses.
type fakeGitHub struct {
	token      string
	releases   map[string]*fakeRelease // key: "owner/repo@tag"
	status     map[string]int          // forced status per "owner/repo@tag"
	rateLimit  bool
	releaseHit int32
	assetHit   int32

	mu       sync.Mutex
	lastSeen string
}

// record remembers the last release the server asked about, so a test can prove
// which stable tag was used.
func (f *fakeGitHub) record(key string) {
	f.mu.Lock()
	f.lastSeen = key
	f.mu.Unlock()
}

// lastRelease is the key of the last release request, "owner/repo@tag".
func (f *fakeGitHub) lastRelease() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastSeen
}

func (f *fakeGitHub) handler(t *testing.T) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&f.releaseHit, 1)
		if f.token != "" && r.Header.Get("Authorization") != "Bearer "+f.token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// /repos/{owner}/{repo}/releases/tags/{tag}
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/repos/"), "/")
		if len(parts) < 5 || parts[2] != "releases" || parts[3] != "tags" {
			http.NotFound(w, r)
			return
		}
		key := parts[0] + "/" + parts[1] + "@" + parts[4]
		f.record(key)
		if code, ok := f.status[key]; ok {
			if f.rateLimit {
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
			}
			w.WriteHeader(code)
			return
		}
		rel, ok := f.releases[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body := map[string]any{"tag_name": rel.tag, "draft": false, "prerelease": false}
		assets := make([]map[string]any, 0, len(rel.assets))
		var id int64 = 1
		for name, data := range rel.assets {
			assets = append(assets, map[string]any{
				"id":   id,
				"name": name,
				"url":  "http://" + r.Host + "/assets/" + name,
				"size": len(data),
			})
			id++
		}
		body["assets"] = assets
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	})
	mux.HandleFunc("/assets/", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&f.assetHit, 1)
		if r.Header.Get("Accept") != "application/octet-stream" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var data []byte
		found := false
		for _, rel := range f.releases {
			if payload, ok := rel.assets[strings.TrimPrefix(r.URL.Path, "/assets/")]; ok {
				data, found = payload, true
				break
			}
		}
		if !found {
			http.NotFound(w, r)
			return
		}
		if class := handleRange(w, r, data); class != 0 {
			return
		}
	})
	return mux
}

// handleRange serves data honouring a Range header. It returns a non-zero status
// when it answered the request itself.
func handleRange(w http.ResponseWriter, r *http.Request, data []byte) int {
	rangeHeader := strings.TrimSpace(r.Header.Get("Range"))
	if rangeHeader == "" {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return http.StatusOK
	}
	spec := strings.TrimPrefix(rangeHeader, "bytes=")
	bounds := strings.SplitN(spec, "-", 2)
	start, err := strconv.Atoi(bounds[0])
	if err != nil || start < 0 || start >= len(data) {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(data)))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return http.StatusRequestedRangeNotSatisfiable
	}
	end := len(data) - 1
	if len(bounds) == 2 && strings.TrimSpace(bounds[1]) != "" {
		if parsed, err := strconv.Atoi(bounds[1]); err == nil && parsed < end {
			end = parsed
		}
	}
	chunk := data[start : end+1]
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
	w.Header().Set("Content-Length", strconv.Itoa(len(chunk)))
	w.WriteHeader(http.StatusPartialContent)
	_, _ = w.Write(chunk)
	return http.StatusPartialContent
}

// manifest returns a signed-manifest-shaped document. The signature itself is
// irrelevant here: the server never parses or checks it.
func manifest(component, version, packageURL string) []byte {
	return []byte(fmt.Sprintf(`{
  "schema": 2,
  "component": %q,
  "channel": "stable",
  "version": %q,
  "released_at": "2026-11-21T12:00:00Z",
  "entrypoint": %q,
  "package": {
    "url": %q,
    "size": 4096,
    "sha256": "%s",
    "format": "zip"
  },
  "signature": "AAAA",
  "key_id": %q
}
`,
		component, version, entrypointFor(component), packageURL, strings.Repeat("a", 64), keyFor(component)))
}

func entrypointFor(component string) string {
	if component == "launcher" {
		return "Nebula.exe"
	}
	return ""
}

func keyFor(component string) string {
	if component == "launcher" {
		return "launcher-release-1"
	}
	return "client-release-1"
}

// testSetup builds a fake API, a server pointed at it, and an httptest front.
type testSetup struct {
	fake   *fakeGitHub
	server *Server
	http   *httptest.Server
}

func newTestServer(t *testing.T, mutate func(*Config)) *testSetup {
	t.Helper()
	fake := &fakeGitHub{
		token: "test-token",
		releases: map[string]*fakeRelease{
			"artem205455/Nebula-Launcher@launcher-stable": {
				tag: "launcher-stable",
				assets: map[string][]byte{
					"launcher-manifest.json": manifest("launcher", "1.0.0",
						"https://nebula.test/launcher/stable/nebula-launcher-1.0.0.zip"),
					"nebula-launcher-1.0.0.zip": []byte("launcher-bytes"),
				},
			},
			"artem205455/Nebula-Client@client-stable": {
				tag: "client-stable",
				assets: map[string][]byte{
					"client-manifest.json": manifest("client", "1.0.0",
						"https://nebula.test/client/stable/nebula-client-1.0.0.zip"),
					"nebula-client-1.0.0.zip": []byte("client-package-bytes"),
				},
			},
			"artem205455/Nebula-Installer@installer-stable": {
				tag: "installer-stable",
				assets: map[string][]byte{
					"NebulaInstaller.exe":        []byte("MZ installer bytes"),
					"NebulaInstaller.exe.sha256": []byte("6d0a1f  NebulaInstaller.exe\n"),
				},
			},
		},
		status: map[string]int{},
	}
	api := httptest.NewServer(fake.handler(t))
	t.Cleanup(api.Close)

	cfg := Config{
		Listen:        ":0",
		PublicBaseURL: "https://nebula.test",
		SiteURL:       "https://nebula.test",
		Token:         "test-token",
		APIBase:       api.URL,
		Launcher: Component{
			Name: "launcher", Repo: "artem205455/Nebula-Launcher",
			Tag: "launcher-stable", ManifestName: "launcher-manifest.json",
		},
		Client: Component{
			Name: "client", Repo: "artem205455/Nebula-Client",
			Tag: "client-stable", ManifestName: "client-manifest.json",
		},
		Installer: Component{
			Name: "installer", Repo: "artem205455/Nebula-Installer",
			Tag:          "installer-stable",
			StaticAssets: []string{"NebulaInstaller.exe", "NebulaInstaller.exe.sha256"},
		},
		AssetCacheTTL: time.Minute,
		APITimeout:    5 * time.Second,
		Version:       "test",
	}
	if mutate != nil {
		mutate(&cfg)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := New(cfg, logger)
	front := httptest.NewServer(server.Handler())
	t.Cleanup(front.Close)
	return &testSetup{fake: fake, server: server, http: front}
}

func get(t *testing.T, url string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp, body
}

func errorCode(resp *http.Response) string {
	return resp.Header.Get("X-Nebula-Error")
}

func TestManifestIsServedVerbatim(t *testing.T) {
	s := newTestServer(t, nil)
	want := s.fake.releases["artem205455/Nebula-Launcher@launcher-stable"].assets["launcher-manifest.json"]

	resp, body := get(t, s.http.URL+"/launcher/stable/launcher-manifest.json", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", resp.StatusCode, body)
	}
	if !bytes.Equal(body, want) {
		t.Fatal("the manifest was modified; it must be served byte for byte")
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content type = %q", ct)
	}
	if got := resp.Header.Get("X-Nebula-Version"); got != "1.0.0" {
		t.Fatalf("X-Nebula-Version = %q", got)
	}
	if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "no-cache") {
		t.Fatalf("manifest cache-control = %q", cc)
	}
}

func TestClientManifestRoute(t *testing.T) {
	s := newTestServer(t, nil)
	resp, body := get(t, s.http.URL+"/client/stable/client-manifest.json", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d (%s)", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"component": "client"`) {
		t.Fatalf("unexpected client manifest: %s", body)
	}
}

func TestManifestForTheOtherComponentIsRefused(t *testing.T) {
	s := newTestServer(t, nil)
	// Put the client's manifest where the launcher's belongs.
	s.fake.releases["artem205455/Nebula-Launcher@launcher-stable"].assets["launcher-manifest.json"] =
		manifest("client", "1.0.0", "https://nebula.test/client/stable/nebula-client-1.0.0.zip")

	resp, body := get(t, s.http.URL+"/launcher/stable/launcher-manifest.json", nil)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (%s)", resp.StatusCode, body)
	}
	if got := errorCode(resp); got != CodeManifestComponent {
		t.Fatalf("error code = %q, want %q", got, CodeManifestComponent)
	}
}

func TestManifestPointingElsewhereIsAWarningOrAnError(t *testing.T) {
	// Warning by default: the manifest is still served.
	s := newTestServer(t, func(c *Config) { c.StrictManifestURL = false })
	s.fake.releases["artem205455/Nebula-Launcher@launcher-stable"].assets["launcher-manifest.json"] =
		manifest("launcher", "1.0.0", "https://github.com/elsewhere/nebula-launcher-1.0.0.zip")
	resp, body := get(t, s.http.URL+"/launcher/stable/launcher-manifest.json", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", resp.StatusCode, body)
	}

	// Strict: refused, because clients would download from somewhere else.
	strict := newTestServer(t, func(c *Config) { c.StrictManifestURL = true })
	strict.fake.releases["artem205455/Nebula-Launcher@launcher-stable"].assets["launcher-manifest.json"] =
		manifest("launcher", "1.0.0", "https://github.com/elsewhere/nebula-launcher-1.0.0.zip")
	resp, body = get(t, strict.http.URL+"/launcher/stable/launcher-manifest.json", nil)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (%s)", resp.StatusCode, body)
	}
	if got := errorCode(resp); got != CodeManifestURL {
		t.Fatalf("error code = %q, want %q", got, CodeManifestURL)
	}
}

func TestPackageStreamsWithLengthAndType(t *testing.T) {
	s := newTestServer(t, nil)
	want := s.fake.releases["artem205455/Nebula-Client@client-stable"].assets["nebula-client-1.0.0.zip"]

	resp, body := get(t, s.http.URL+"/client/stable/nebula-client-1.0.0.zip", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d (%s)", resp.StatusCode, body)
	}
	if !bytes.Equal(body, want) {
		t.Fatal("the package was modified")
	}
	if got := resp.Header.Get("Content-Length"); got != strconv.Itoa(len(want)) {
		t.Fatalf("content length = %q, want %d", got, len(want))
	}
	if got := resp.Header.Get("Accept-Ranges"); got != "bytes" {
		t.Fatalf("accept-ranges = %q", got)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "nebula-client-1.0.0.zip") {
		t.Fatalf("content-disposition = %q", cd)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/zip" {
		t.Fatalf("content type = %q", ct)
	}
}

func TestRangeRequestIsForwarded(t *testing.T) {
	s := newTestServer(t, nil)
	want := s.fake.releases["artem205455/Nebula-Client@client-stable"].assets["nebula-client-1.0.0.zip"]

	resp, body := get(t, s.http.URL+"/client/stable/nebula-client-1.0.0.zip",
		map[string]string{"Range": "bytes=2-5"})
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206 (%s)", resp.StatusCode, body)
	}
	if !bytes.Equal(body, want[2:6]) {
		t.Fatalf("body = %q, want %q", body, want[2:6])
	}
	if got := resp.Header.Get("Content-Range"); got != fmt.Sprintf("bytes 2-5/%d", len(want)) {
		t.Fatalf("content-range = %q", got)
	}
}

func TestUnsatisfiableRangeIsPassedThrough(t *testing.T) {
	s := newTestServer(t, nil)
	resp, _ := get(t, s.http.URL+"/client/stable/nebula-client-1.0.0.zip",
		map[string]string{"Range": "bytes=9999-10000"})
	if resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("status = %d, want 416", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Range"); !strings.HasPrefix(got, "bytes */") {
		t.Fatalf("content-range = %q", got)
	}
}

func TestHeadReturnsSizeWithoutBody(t *testing.T) {
	s := newTestServer(t, nil)
	want := s.fake.releases["artem205455/Nebula-Launcher@launcher-stable"].assets["nebula-launcher-1.0.0.zip"]

	req, err := http.NewRequest(http.MethodHead, s.http.URL+"/launcher/stable/nebula-launcher-1.0.0.zip", nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("HEAD: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || len(body) != 0 {
		t.Fatalf("status = %d, body = %d bytes", resp.StatusCode, len(body))
	}
	if got := resp.Header.Get("Content-Length"); got != strconv.Itoa(len(want)) {
		t.Fatalf("content length = %q, want %d", got, len(want))
	}
}

func TestUnknownAssetNameNeverReachesGitHub(t *testing.T) {
	s := newTestServer(t, nil)
	before := atomic.LoadInt32(&s.fake.releaseHit)

	for _, name := range []string{"evil.exe", "nebula-client-1.0.0.zip", "launcher-manifest.json.bak", "../x.zip"} {
		resp, body := get(t, s.http.URL+"/launcher/stable/"+name, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404 (%s)", name, resp.StatusCode, body)
		}
	}
	if after := atomic.LoadInt32(&s.fake.releaseHit); after != before {
		t.Fatalf("GitHub was asked about %d rejected names", after-before)
	}
}

func TestUnknownComponentIsRefused(t *testing.T) {
	s := newTestServer(t, nil)
	resp, _ := get(t, s.http.URL+"/installer/stable/installer-manifest.json", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
}

func TestMissingReleaseIs404(t *testing.T) {
	s := newTestServer(t, nil)
	delete(s.fake.releases, "artem205455/Nebula-Client@client-stable")
	resp, body := get(t, s.http.URL+"/client/stable/client-manifest.json", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d (%s)", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "no release") {
		t.Fatalf("unhelpful detail: %s", body)
	}
}

func TestMissingAssetNamesWhatIsThere(t *testing.T) {
	s := newTestServer(t, nil)
	resp, body := get(t, s.http.URL+"/client/stable/nebula-client-9.9.9.zip", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d (%s)", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "nebula-client-1.0.0.zip") {
		t.Fatalf("the error should list the assets that exist: %s", body)
	}
}

func TestGitHubAuthFailureIsReportedAsSuch(t *testing.T) {
	s := newTestServer(t, nil)
	s.fake.status["artem205455/Nebula-Launcher@launcher-stable"] = http.StatusForbidden
	resp, body := get(t, s.http.URL+"/launcher/stable/launcher-manifest.json", nil)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d (%s)", resp.StatusCode, body)
	}
	if got := errorCode(resp); got != CodeGitHubAuth {
		t.Fatalf("error code = %q, want %q", got, CodeGitHubAuth)
	}
	if strings.Contains(strings.ToLower(string(body)), "test-token") {
		t.Fatal("the error body leaked the token")
	}
}

func TestGitHubRateLimitIsReportedAsSuch(t *testing.T) {
	s := newTestServer(t, nil)
	s.fake.status["artem205455/Nebula-Launcher@launcher-stable"] = http.StatusForbidden
	s.fake.rateLimit = true
	resp, body := get(t, s.http.URL+"/launcher/stable/launcher-manifest.json", nil)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d (%s)", resp.StatusCode, body)
	}
	if got := errorCode(resp); got != CodeGitHubRateLimited {
		t.Fatalf("error code = %q, want %q", got, CodeGitHubRateLimited)
	}
}

func TestMissingTokenIs503(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.Token = "" })
	resp, body := get(t, s.http.URL+"/launcher/stable/launcher-manifest.json", nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (%s)", resp.StatusCode, body)
	}
	if got := errorCode(resp); got != CodeNotConfigured {
		t.Fatalf("error code = %q", got)
	}

	health, healthBody := get(t, s.http.URL+"/healthz", nil)
	if health.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d", health.StatusCode)
	}
	if !strings.Contains(string(healthBody), `"tokenConfigured": false`) {
		t.Fatalf("health should report the missing token: %s", healthBody)
	}
}

func TestHealthReportsConfiguration(t *testing.T) {
	s := newTestServer(t, nil)
	resp, body := get(t, s.http.URL+"/healthz", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	for _, want := range []string{
		`"tokenConfigured": true`,
		`"repo": "artem205455/Nebula-Launcher"`,
		`"tag": "client-stable"`,
	} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("health body is missing %s: %s", want, body)
		}
	}
	if strings.Contains(string(body), "test-token") {
		t.Fatal("health leaked the token")
	}
}

func TestAssetResolutionIsCached(t *testing.T) {
	s := newTestServer(t, nil)
	for i := 0; i < 3; i++ {
		resp, body := get(t, s.http.URL+"/launcher/stable/launcher-manifest.json", nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d (%s)", resp.StatusCode, body)
		}
	}
	if hits := atomic.LoadInt32(&s.fake.releaseHit); hits != 1 {
		t.Fatalf("the release was resolved %d times, want 1 (cache)", hits)
	}
	if hits := atomic.LoadInt32(&s.fake.assetHit); hits != 3 {
		t.Fatalf("the asset was fetched %d times, want 3 — bytes are never cached", hits)
	}
}

func TestIndexListsTheRoutes(t *testing.T) {
	s := newTestServer(t, nil)
	resp, body := get(t, s.http.URL+"/api", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	for _, want := range []string{
		"/launcher/stable/launcher-manifest.json",
		"/client/stable/client-manifest.json",
		"/installer/stable/NebulaInstaller.exe",
		"https://nebula.test/installer/stable/NebulaInstaller.exe",
	} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("the route list does not mention %q: %s", want, body)
		}
	}
}

/* ---------- the website and the Windows installer ---------- */

// TestWebsiteIsServedAtTheRoot checks the page a visitor gets, and that its
// download button points at the configured distribution origin rather than at
// whatever address the process happens to listen on.
func TestWebsiteIsServedAtTheRoot(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.PublicBaseURL = "https://installer.nebula.xyz.ci"
		c.SiteURL = "https://nebula.xyz.ci"
	})

	resp, body := get(t, s.http.URL+"/", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d (%s)", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("content type = %q", ct)
	}
	page := string(body)
	if !strings.Contains(page, `href="https://installer.nebula.xyz.ci/installer/stable/NebulaInstaller.exe"`) {
		t.Fatalf("the download button does not lead to the installer: %s", page)
	}
	if !strings.Contains(page, `href="https://nebula.xyz.ci/"`) {
		t.Fatalf("the canonical address is missing: %s", page)
	}
	if strings.Contains(page, "{{") {
		t.Fatalf("an unreplaced marker reached the page: %s", page)
	}
	if strings.Contains(page, "127.0.0.1") || strings.Contains(page, ":0") {
		t.Fatalf("the page leaks an internal address: %s", page)
	}

	// The stylesheet the page references is there, with a type the browser can use.
	style, css := get(t, s.http.URL+"/styles.css?v=test", nil)
	if style.StatusCode != http.StatusOK {
		t.Fatalf("styles.css: status = %d", style.StatusCode)
	}
	if ct := style.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/css") {
		t.Fatalf("styles.css content type = %q", ct)
	}
	if !strings.Contains(string(css), "--accent") {
		t.Fatal("styles.css does not look like the page's stylesheet")
	}
}

// TestInstallerIsServedWithItsOwnType is the download the website links to: the
// executable and its checksum, streamed from the private installer release.
func TestInstallerIsServedWithItsOwnType(t *testing.T) {
	s := newTestServer(t, nil)
	rel := s.fake.releases["artem205455/Nebula-Installer@installer-stable"]

	resp, body := get(t, s.http.URL+"/installer/stable/NebulaInstaller.exe", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d (%s)", resp.StatusCode, body)
	}
	if !bytes.Equal(body, rel.assets["NebulaInstaller.exe"]) {
		t.Fatalf("body = %q", body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/vnd.microsoft.portable-executable" {
		t.Fatalf("content type = %q", ct)
	}
	if got := resp.Header.Get("Content-Length"); got != strconv.Itoa(len(body)) {
		t.Fatalf("content length = %q", got)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "NebulaInstaller.exe") {
		t.Fatalf("content disposition = %q", cd)
	}

	checksum, sum := get(t, s.http.URL+"/installer/stable/NebulaInstaller.exe.sha256", nil)
	if checksum.StatusCode != http.StatusOK {
		t.Fatalf("checksum: status = %d", checksum.StatusCode)
	}
	if ct := checksum.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("checksum content type = %q", ct)
	}
	if !strings.Contains(string(sum), "NebulaInstaller.exe") {
		t.Fatalf("checksum body = %q", sum)
	}

	if resp, _ := get(t, s.http.URL+"/installer/stable/launcher-manifest.json", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("the installer release must not serve another component's file: %d", resp.StatusCode)
	}
	if resp, _ := get(t, s.http.URL+"/installer/stable/NebulaInstaller.bat", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("an unpublished name must be refused: %d", resp.StatusCode)
	}
}

// TestInstallerInstanceServesOnlyTheInstaller is the port rule applied to the
// third component.
func TestInstallerInstanceServesOnlyTheInstaller(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.ServeComponent = "installer" })

	if resp, body := get(t, s.http.URL+"/installer/stable/NebulaInstaller.exe", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("the installer must be served: %d (%s)", resp.StatusCode, body)
	}
	for _, path := range []string{
		"/launcher/stable/launcher-manifest.json",
		"/client/stable/client-manifest.json",
	} {
		resp, _ := get(t, s.http.URL+path, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", path, resp.StatusCode)
		}
		if got := errorCode(resp); got != CodeNotServed {
			t.Fatalf("%s: code = %q, want %q", path, got, CodeNotServed)
		}
	}
}

// TestSiteIsIndependentOfTheToken keeps the page available when the releases
// cannot be read: a missing token is a release problem, not a website problem.
func TestSiteIsIndependentOfTheToken(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.Token = "" })
	if resp, body := get(t, s.http.URL+"/", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("the site must still be served: %d (%s)", resp.StatusCode, body)
	}
	if resp, _ := get(t, s.http.URL+"/launcher/stable/launcher-manifest.json", nil); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("a release request without a token must answer 503, got %d", resp.StatusCode)
	}
}

func TestUnknownRouteIs404JSON(t *testing.T) {
	s := newTestServer(t, nil)
	resp, body := get(t, s.http.URL+"/nothing/here", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if !strings.Contains(string(body), CodeNotFound) {
		t.Fatalf("unexpected body: %s", body)
	}
}

func TestAllowedAsset(t *testing.T) {
	launcher := Component{Name: "launcher", ManifestName: "launcher-manifest.json"}
	cases := []struct {
		name string
		kind string
		ok   bool
	}{
		{"launcher-manifest.json", kindManifest, true},
		{"nebula-launcher-1.0.0.zip", kindPackage, true},
		{"nebula-launcher-1.0.0.zip.sig", "", false},
		{"nebula-client-1.0.0.zip", "", false},
		{"launcher-manifest.json.bak", "", false},
		{"..%2Fetc%2Fpasswd", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		kind, ok := allowedAsset(launcher, tc.name)
		if ok != tc.ok || kind != tc.kind {
			t.Fatalf("allowedAsset(%q) = %q/%t, want %q/%t", tc.name, kind, ok, tc.kind, tc.ok)
		}
	}
}

func TestConfigFromEnvDefaults(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("LAUNCHER_REPO", "")
	cfg := FromEnv("test")
	if cfg.Launcher.Repo != "artem205455/Nebula-Launcher" {
		t.Fatalf("launcher repo = %q", cfg.Launcher.Repo)
	}
	if cfg.Client.Tag != "client-stable" {
		t.Fatalf("client tag = %q", cfg.Client.Tag)
	}
	if cfg.Launcher.ManifestName != "launcher-manifest.json" || cfg.Client.ManifestName != "client-manifest.json" {
		t.Fatal("manifest names must match what the installer and launcher request")
	}
	if _, ok := cfg.Component("launcher"); !ok {
		t.Fatal("the launcher component must resolve")
	}
	if _, ok := cfg.Component("installer"); ok {
		t.Fatal("the installer is not served by this server")
	}
}

/* ---------- one instance per component (ports 39080 and 39081) ---------- */

func TestClientInstanceServesOnlyTheClient(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.ServeComponent = "client" })

	resp, body := get(t, s.http.URL+"/client/stable/client-manifest.json", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the client manifest must be served: %d (%s)", resp.StatusCode, body)
	}
	resp, body = get(t, s.http.URL+"/client/stable/nebula-client-1.0.0.zip", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the client package must be served: %d (%s)", resp.StatusCode, body)
	}

	before := atomic.LoadInt32(&s.fake.releaseHit)
	for _, path := range []string{
		"/launcher/stable/launcher-manifest.json",
		"/launcher/stable/nebula-launcher-1.0.0.zip",
	} {
		resp, body = get(t, s.http.URL+path, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404 (%s)", path, resp.StatusCode, body)
		}
		if got := errorCode(resp); got != CodeNotServed {
			t.Fatalf("%s: error code = %q, want %q", path, got, CodeNotServed)
		}
	}
	if after := atomic.LoadInt32(&s.fake.releaseHit); after != before {
		t.Fatalf("the launcher repository was asked about %d times by the client's instance", after-before)
	}

	// The index and /healthz say what this instance is, so two units on two
	// ports can be told apart without reading the environment.
	_, index := get(t, s.http.URL+"/api", nil)
	if strings.Contains(string(index), "/launcher/stable/") {
		t.Fatalf("the client's instance advertises the launcher route: %s", index)
	}
	_, health := get(t, s.http.URL+"/healthz", nil)
	if !strings.Contains(string(health), `"serveComponent": "client"`) {
		t.Fatalf("health does not report the served component: %s", health)
	}
}

func TestLauncherInstanceServesOnlyTheLauncher(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.ServeComponent = "launcher" })

	resp, body := get(t, s.http.URL+"/launcher/stable/launcher-manifest.json", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the launcher manifest must be served: %d (%s)", resp.StatusCode, body)
	}
	resp, body = get(t, s.http.URL+"/launcher/stable/nebula-launcher-1.0.0.zip", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the launcher package must be served: %d (%s)", resp.StatusCode, body)
	}

	before := atomic.LoadInt32(&s.fake.releaseHit)
	for _, path := range []string{
		"/client/stable/client-manifest.json",
		"/client/stable/nebula-client-1.0.0.zip",
	} {
		resp, body = get(t, s.http.URL+path, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404 (%s)", path, resp.StatusCode, body)
		}
		if got := errorCode(resp); got != CodeNotServed {
			t.Fatalf("%s: error code = %q, want %q", path, got, CodeNotServed)
		}
	}
	if after := atomic.LoadInt32(&s.fake.releaseHit); after != before {
		t.Fatalf("the client repository was asked about %d times by the launcher's instance", after-before)
	}
}

func TestServeComponentMustNameAComponent(t *testing.T) {
	cfg := Config{
		Launcher: Component{Name: "launcher"},
		Client:   Component{Name: "client"},
	}
	if err := cfg.ValidateServeComponent(); err != nil {
		t.Fatalf("an instance with no SERVE_COMPONENT serves both: %v", err)
	}
	cfg.ServeComponent = "client"
	if err := cfg.ValidateServeComponent(); err != nil {
		t.Fatalf("client: %v", err)
	}
	for _, bad := range []string{"installer", "clients", "launcher-client"} {
		cfg.ServeComponent = bad
		if err := cfg.ValidateServeComponent(); err == nil {
			t.Fatalf("%q must be refused at startup", bad)
		}
	}
	cfg.ServeComponent = "CLIENT"
	if err := cfg.ValidateServeComponent(); err != nil {
		t.Fatalf("the value is case insensitive: %v", err)
	}
}

func TestServeComponentComesFromTheEnvironment(t *testing.T) {
	t.Setenv("SERVE_COMPONENT", "Client")
	cfg := FromEnv("test")
	if cfg.ServeComponent != "client" {
		t.Fatalf("SERVE_COMPONENT = %q, want client", cfg.ServeComponent)
	}
	if !cfg.Serves("client") || cfg.Serves("launcher") {
		t.Fatal("an instance with SERVE_COMPONENT=client must serve only the client")
	}
	t.Setenv("SERVE_COMPONENT", "")
	cfg = FromEnv("test")
	if !cfg.Serves("client") || !cfg.Serves("launcher") {
		t.Fatal("an instance with no SERVE_COMPONENT serves both")
	}
}

/* ---------- downloads: resume and repeat ---------- */

func TestResumedDownloadReassemblesTheWholePackage(t *testing.T) {
	s := newTestServer(t, nil)
	url := s.http.URL + "/client/stable/nebula-client-1.0.0.zip"
	want := s.fake.releases["artem205455/Nebula-Client@client-stable"].assets["nebula-client-1.0.0.zip"]

	full, whole := get(t, url, nil)
	if full.StatusCode != http.StatusOK {
		t.Fatalf("status = %d (%s)", full.StatusCode, whole)
	}

	split := len(want) / 2
	first, head := get(t, url, map[string]string{"Range": fmt.Sprintf("bytes=0-%d", split-1)})
	if first.StatusCode != http.StatusPartialContent {
		t.Fatalf("first part: status = %d (%s)", first.StatusCode, head)
	}
	second, tail := get(t, url, map[string]string{"Range": fmt.Sprintf("bytes=%d-", split)})
	if second.StatusCode != http.StatusPartialContent {
		t.Fatalf("second part: status = %d (%s)", second.StatusCode, tail)
	}
	if got := string(head) + string(tail); got != string(whole) {
		t.Fatalf("a resumed download reassembled to %q, want %q", got, whole)
	}
	if got := second.Header.Get("Content-Range"); got != fmt.Sprintf("bytes %d-%d/%d", split, len(want)-1, len(want)) {
		t.Fatalf("second Content-Range = %q", got)
	}
}

func TestRepeatedDownloadsAreIdentical(t *testing.T) {
	s := newTestServer(t, nil)
	url := s.http.URL + "/client/stable/nebula-client-1.0.0.zip"
	_, first := get(t, url, nil)
	_, second := get(t, url, nil)
	if !bytes.Equal(first, second) {
		t.Fatal("two downloads of the same release returned different bytes")
	}
	want := s.fake.releases["artem205455/Nebula-Client@client-stable"].assets["nebula-client-1.0.0.zip"]
	if !bytes.Equal(first, want) {
		t.Fatal("the download does not match the bytes GitHub holds")
	}
}

/* ---------- the token never leaves the process ---------- */

func TestTokenNeverAppearsInAResponse(t *testing.T) {
	const token = "test-token"

	cases := []struct {
		name    string
		arrange func(*testSetup)
		path    string
	}{
		{"auth refused", func(s *testSetup) {
			s.fake.status["artem205455/Nebula-Launcher@launcher-stable"] = http.StatusUnauthorized
		}, "/launcher/stable/launcher-manifest.json"},
		{"rate limited", func(s *testSetup) {
			s.fake.status["artem205455/Nebula-Launcher@launcher-stable"] = http.StatusTooManyRequests
			s.fake.rateLimit = true
		}, "/launcher/stable/launcher-manifest.json"},
		{"missing release", func(s *testSetup) {
			delete(s.fake.releases, "artem205455/Nebula-Client@client-stable")
		}, "/client/stable/client-manifest.json"},
		{"missing asset", func(s *testSetup) {}, "/client/stable/nebula-client-9.9.9.zip"},
		{"wrong component", func(s *testSetup) {
			s.fake.releases["artem205455/Nebula-Launcher@launcher-stable"].assets["launcher-manifest.json"] =
				manifest("client", "1.0.0", "https://nebula.test/client/stable/nebula-client-1.0.0.zip")
		}, "/launcher/stable/launcher-manifest.json"},
		{"not served here", func(s *testSetup) {}, "/client/stable/client-manifest.json"},
		{"unknown route", func(s *testSetup) {}, "/nothing/here"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t, func(c *Config) {
				if tc.name == "not served here" {
					c.ServeComponent = "launcher"
				}
			})
			tc.arrange(s)

			resp, body := get(t, s.http.URL+tc.path, nil)
			if resp.StatusCode < 400 {
				t.Fatalf("status = %d, this case is supposed to fail (%s)", resp.StatusCode, body)
			}
			if strings.Contains(string(body), token) {
				t.Fatalf("the body leaked the token: %s", body)
			}
			for name, values := range resp.Header {
				for _, value := range values {
					if strings.Contains(value, token) {
						t.Fatalf("header %s leaked the token: %s", name, value)
					}
				}
			}
		})
	}
}

/* ---------- a distribution server published without TLS ---------- */

func TestManifestOnPlainHTTPInstanceIsAccepted(t *testing.T) {
	// The deployed shape: PUBLIC_BASE_URL=http://151.115.98.31:39080, and the
	// client release signed with that same base URL.
	s := newTestServer(t, func(c *Config) {
		c.ServeComponent = "client"
		c.PublicBaseURL = "http://151.115.98.31:39080"
		c.StrictManifestURL = true
	})
	s.fake.releases["artem205455/Nebula-Client@client-stable"].assets["client-manifest.json"] =
		manifest("client", "1.0.0", "http://151.115.98.31:39080/client/stable/nebula-client-1.0.0.zip")

	resp, body := get(t, s.http.URL+"/client/stable/client-manifest.json", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a manifest under this instance's own base URL must be served: %d (%s)", resp.StatusCode, body)
	}
}

func TestPlainHTTPPointingElsewhereIsRefused(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.PublicBaseURL = "http://151.115.98.31:39080"
		// Strict on purpose: neither url below is on this server.
		c.StrictManifestURL = true
	})
	// Plain http to a host that is not this server's base URL cannot be read
	// outside TLS, so it is refused even when STRICT_MANIFEST_URL is off.
	s.fake.releases["artem205455/Nebula-Client@client-stable"].assets["client-manifest.json"] =
		manifest("client", "1.0.0", "http://elsewhere.test/client/stable/nebula-client-1.0.0.zip")

	resp, body := get(t, s.http.URL+"/client/stable/client-manifest.json", nil)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (%s)", resp.StatusCode, body)
	}
	if got := errorCode(resp); got != CodeManifestInvalid {
		t.Fatalf("error code = %q, want %q", got, CodeManifestInvalid)
	}
}

func TestPlainHTTPOffServerIsRefusedWithoutStrictMode(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.StrictManifestURL = false })
	s.fake.releases["artem205455/Nebula-Client@client-stable"].assets["client-manifest.json"] =
		manifest("client", "1.0.0", "http://elsewhere.test/client/stable/nebula-client-1.0.0.zip")

	resp, body := get(t, s.http.URL+"/client/stable/client-manifest.json", nil)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (%s)", resp.StatusCode, body)
	}
	if got := errorCode(resp); got != CodeManifestInvalid {
		t.Fatalf("error code = %q, want %q", got, CodeManifestInvalid)
	}
}

/* ---------- release tags and asset names ---------- */

// TestStableTagsAreUsed is the tag contract: client-stable and launcher-stable are
// the permanent tags the server reads. A version tag (launcher-v1.0.0,
// client-v1.0.0) only starts a workflow and must never be what the server asks
// GitHub for.
func TestStableTagsAreUsed(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"/launcher/stable/launcher-manifest.json", "artem205455/Nebula-Launcher@launcher-stable"},
		{"/client/stable/client-manifest.json", "artem205455/Nebula-Client@client-stable"},
	}
	for _, tc := range cases {
		t.Run(tc.want, func(t *testing.T) {
			s := newTestServer(t, nil)
			resp, body := get(t, s.http.URL+tc.path, nil)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d (%s)", resp.StatusCode, body)
			}
			if got := s.fake.lastRelease(); got != tc.want {
				t.Fatalf("the server asked for %q, want %q", got, tc.want)
			}
			for _, versionTag := range []string{"launcher-v", "client-v", "installer-stable"} {
				if strings.Contains(s.fake.lastRelease(), versionTag) {
					t.Fatalf("the server asked for a %q tag", versionTag)
				}
			}
		})
	}
}

// TestManifestNamesAreResolved pins the two names the release workflows publish.
func TestManifestNamesAreResolved(t *testing.T) {
	s := newTestServer(t, nil)
	cases := []struct {
		path      string
		component string
	}{
		{"/launcher/stable/launcher-manifest.json", "launcher"},
		{"/client/stable/client-manifest.json", "client"},
	}
	for _, tc := range cases {
		resp, body := get(t, s.http.URL+tc.path, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status = %d (%s)", tc.path, resp.StatusCode, body)
		}
		if got := resp.Header.Get("X-Nebula-Component"); got != tc.component {
			t.Fatalf("%s: X-Nebula-Component = %q", tc.path, got)
		}
		if !strings.Contains(string(body), `"component": "`+tc.component+`"`) {
			t.Fatalf("%s served the wrong document: %s", tc.path, body)
		}
	}
}

// TestPublishedAssetWithAWordJoinerIsResolved is the reported failure: the release
// lists launcher-manifest.json with a U+2060 inside it, so byte equality finds
// nothing while the name looks perfect in every UI.
func TestPublishedAssetWithAWordJoinerIsResolved(t *testing.T) {
	s := newTestServer(t, nil)
	rel := s.fake.releases["artem205455/Nebula-Launcher@launcher-stable"]
	want := rel.assets["launcher-manifest.json"]
	rel.assets["launcher-manifest.json\u2060"] = want
	delete(rel.assets, "launcher-manifest.json")

	resp, body := get(t, s.http.URL+"/launcher/stable/launcher-manifest.json", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the manifest must be found despite the published word joiner: %d (%s)",
			resp.StatusCode, body)
	}
	if !bytes.Equal(body, want) {
		t.Fatal("the manifest bytes were changed by the fixup")
	}
	if got := resp.Header.Get("X-Nebula-Component"); got != "launcher" {
		t.Fatalf("X-Nebula-Component = %q", got)
	}
}

// TestPublishedPackageWithAWordJoinerIsResolved is the same for a package name, and
// checks the bytes and the content type, not just the status.
func TestPublishedPackageWithAWordJoinerIsResolved(t *testing.T) {
	s := newTestServer(t, nil)
	rel := s.fake.releases["artem205455/Nebula-Client@client-stable"]
	want := rel.assets["nebula-client-1.0.0.zip"]
	rel.assets["nebula-client-1.0.0.zip\u2060"] = want
	delete(rel.assets, "nebula-client-1.0.0.zip")

	resp, body := get(t, s.http.URL+"/client/stable/nebula-client-1.0.0.zip", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d (%s)", resp.StatusCode, body)
	}
	if !bytes.Equal(body, want) {
		t.Fatalf("body = %q, want %q", body, want)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/zip" {
		t.Fatalf("content type = %q", ct)
	}
}

// TestRequestedAssetWithAWordJoinerIsResolved covers the other side: a URL that
// carries the character must not break the lookup either.
func TestRequestedAssetWithAWordJoinerIsResolved(t *testing.T) {
	s := newTestServer(t, nil)
	resp, body := get(t, s.http.URL+"/launcher/stable/launcher-manifest.json\u2060", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d (%s)", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"component": "launcher"`) {
		t.Fatalf("unexpected document: %s", body)
	}
}

// TestMissingAssetNamesWhatIsThereWithInvisibleCharacters proves the error body is
// diagnosable: the published names are escaped and the codepoint that was removed
// is named, instead of an apparently correct name being reported as missing.
func TestMissingAssetNamesWhatIsThereWithInvisibleCharacters(t *testing.T) {
	s := newTestServer(t, nil)
	rel := s.fake.releases["artem205455/Nebula-Launcher@launcher-stable"]
	rel.assets["nebula-launcher-3.0.0.zip\u2060"] = []byte("another version")
	delete(rel.assets, "launcher-manifest.json")

	resp, body := get(t, s.http.URL+"/launcher/stable/nebula-launcher-2.0.0.zip", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (%s)", resp.StatusCode, body)
	}
	text := string(body)
	for _, want := range []string{"U+2060", `\\u2060`, "nebula-launcher-3.0.0.zip"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the error should contain %q: %s", want, text)
		}
	}
}

/* ---------- what the server serves really verifies ---------- */

// TestServedReleaseVerifies is the end-to-end guarantee: a manifest signed with a
// real Ed25519 key and a package whose SHA-256 the manifest states come back
// byte for byte, so the installer's and the launcher's own checks still pass.
func TestServedReleaseVerifies(t *testing.T) {
	seed, pub := signing.NewKeyPair()
	priv := ed25519.NewKeyFromSeed(seed)
	pkg := bytes.Repeat([]byte("launcher-package-"), 512)
	sum := verify.SHA256Bytes(pkg)

	doc := &signedmanifest.Manifest{
		Schema:     signedmanifest.SupportedSchema,
		Component:  signedmanifest.ComponentLauncher,
		Channel:    "stable",
		Version:    "1.0.0",
		ReleasedAt: time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC),
		Entrypoint: "Nebula.exe",
		KeyID:      "launcher-release-1",
		Package: signedmanifest.Package{
			URL:    "https://nebula.test/launcher/stable/nebula-launcher-1.0.0.zip",
			Size:   int64(len(pkg)),
			SHA256: sum,
			Format: "zip",
		},
	}
	payload, err := doc.SigningPayload()
	if err != nil {
		t.Fatalf("SigningPayload: %v", err)
	}
	sig, err := signing.Sign(priv, payload)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	doc.Signature = sig
	signed, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	s := newTestServer(t, nil)
	rel := s.fake.releases["artem205455/Nebula-Launcher@launcher-stable"]
	rel.assets["launcher-manifest.json"] = signed
	rel.assets["nebula-launcher-1.0.0.zip"] = pkg

	resp, body := get(t, s.http.URL+"/launcher/stable/launcher-manifest.json", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("manifest: status = %d (%s)", resp.StatusCode, body)
	}
	if !bytes.Equal(body, signed) {
		t.Fatal("the manifest was not served byte for byte, so its signature would not verify")
	}
	served, err := signedmanifest.Parse(body)
	if err != nil {
		t.Fatalf("the served manifest does not parse: %v", err)
	}
	servedPayload, err := served.SigningPayload()
	if err != nil {
		t.Fatalf("SigningPayload: %v", err)
	}
	if err := verify.Ed25519(pub, servedPayload, served.Signature); err != nil {
		t.Fatalf("the served manifest's signature does not verify: %v", err)
	}
	if !verify.EqualHex(served.Package.NormalizedSHA256(), sum) {
		t.Fatalf("the served manifest names %s, the package is %s",
			served.Package.NormalizedSHA256(), sum)
	}

	resp, packageBody := get(t, s.http.URL+"/launcher/stable/nebula-launcher-1.0.0.zip", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("package: status = %d", resp.StatusCode)
	}
	if int64(len(packageBody)) != served.Package.Size {
		t.Fatalf("served %d bytes, the manifest states %d", len(packageBody), served.Package.Size)
	}
	if got := verify.SHA256Bytes(packageBody); !verify.EqualHex(got, sum) {
		t.Fatalf("the served package hashes to %s, the manifest states %s", got, sum)
	}
}

// TestBothInstancesServeTheirOwnReleaseAndNothingElse is the port contract in one
// test: each component's two assets resolve on its own instance, and the other
// component's routes do not.
func TestBothInstancesServeTheirOwnReleaseAndNothingElse(t *testing.T) {
	client := newTestServer(t, func(c *Config) {
		c.ServeComponent = "client"
		c.PublicBaseURL = "http://151.115.98.31:39080"
	})
	launcher := newTestServer(t, func(c *Config) {
		c.ServeComponent = "launcher"
		c.PublicBaseURL = "http://151.115.98.31:39081"
	})
	// The deployed shape: each release is signed against its own address.
	client.fake.releases["artem205455/Nebula-Client@client-stable"].assets["client-manifest.json"] =
		manifest("client", "1.0.0", "http://151.115.98.31:39080/client/stable/nebula-client-1.0.0.zip")
	launcher.fake.releases["artem205455/Nebula-Launcher@launcher-stable"].assets["launcher-manifest.json"] =
		manifest("launcher", "1.0.0", "http://151.115.98.31:39081/launcher/stable/nebula-launcher-1.0.0.zip")

	for _, path := range []string{
		"/client/stable/client-manifest.json",
		"/client/stable/nebula-client-1.0.0.zip",
	} {
		if resp, body := get(t, client.http.URL+path, nil); resp.StatusCode != http.StatusOK {
			t.Fatalf("client port, %s: status = %d (%s)", path, resp.StatusCode, body)
		}
		if resp, _ := get(t, launcher.http.URL+path, nil); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("launcher port answered %s with %d", path, resp.StatusCode)
		}
	}
	for _, path := range []string{
		"/launcher/stable/launcher-manifest.json",
		"/launcher/stable/nebula-launcher-1.0.0.zip",
	} {
		if resp, body := get(t, launcher.http.URL+path, nil); resp.StatusCode != http.StatusOK {
			t.Fatalf("launcher port, %s: status = %d (%s)", path, resp.StatusCode, body)
		}
		if resp, _ := get(t, client.http.URL+path, nil); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("client port answered %s with %d", path, resp.StatusCode)
		}
	}
}
