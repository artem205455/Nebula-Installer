package releaseserve

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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
		},
		status: map[string]int{},
	}
	api := httptest.NewServer(fake.handler(t))
	t.Cleanup(api.Close)

	cfg := Config{
		Listen:        ":0",
		PublicBaseURL: "https://nebula.test",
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
	resp, body := get(t, s.http.URL+"/", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if !strings.Contains(string(body), "/launcher/stable/launcher-manifest.json") ||
		!strings.Contains(string(body), "/client/stable/client-manifest.json") {
		t.Fatalf("index does not list both manifests: %s", body)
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
