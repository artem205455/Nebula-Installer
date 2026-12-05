package releaseserve

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	nebulaConfig "github.com/nebula-client/installer/internal/config"
	nebulaweb "github.com/nebula-client/installer/internal/web"
)

const (
	// maxManifestBytes caps a manifest the server will read to inspect it. A
	// manifest is about 1 KiB; 2 MiB is generous and still safe.
	maxManifestBytes = 2 << 20
	// copyBuffer is the streaming buffer. Large enough that a 100 MB package is
	// a few hundred syscalls, small enough that memory per download stays flat.
	copyBuffer = 128 << 10
	// flushEvery pushes data to the player regularly without a flush per read,
	// so progress bars move and a slow line does not look stalled.
	flushEvery = 256 << 10
)

// cachedAsset is one resolved asset id with the time it was fetched.
type cachedAsset struct {
	asset   Asset
	fetched time.Time
}

// Server serves the website and the three components' files, streaming the
// bytes from GitHub without storing them.
type Server struct {
	cfg  Config
	gh   *GitHub
	log  *slog.Logger
	site http.Handler

	mu    sync.RWMutex
	cache map[string]cachedAsset
	// versionsCache holds the answer of one component's versions.json, and
	// packageCache one package's file list, both for AssetCacheTTL. They hold
	// metadata only: a download is always a fresh stream.
	versionsCache map[string]cachedVersions
	packageCache  map[string]cachedShape

	now func() time.Time
}

// New builds a server. It does not require a token: a missing one is reported by
// /healthz and by every release request as 503, which is easier to diagnose than
// a process that will not start.
func New(cfg Config, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{
		cfg:           cfg,
		gh:            NewGitHub(cfg.APIBase, cfg.Token, cfg.Version),
		log:           logger,
		site:          nebulaweb.Handler(),
		cache:         make(map[string]cachedAsset),
		versionsCache: make(map[string]cachedVersions),
		packageCache:  make(map[string]cachedShape),
		now:           time.Now,
	}
}

// Handler is the whole HTTP surface: the website at /, the route list at /api,
// the health probe, and one route per component.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /api", s.handleIndex)
	// The Skins API is a path on this address, not a host or a port of its
	// own: every method under it belongs to the service and is passed on with
	// the prefix removed. Each method is registered on its own, because a path
	// pattern without a method would make the site's own `GET /` ambiguous
	// with it — net/http refuses two patterns where neither is more specific
	// in both the method and the path.
	skins := s.skinsHandler()
	for _, method := range skinsMethods {
		mux.Handle(method+" "+SkinsPrefix+"/", skins)
	}
	mux.HandleFunc("GET "+SkinsPrefix, s.handleSkinsPrefix)
	// The game's own cosmetics route is a second path on the same service and
	// the same address: the mod asks the host a player already has, so the
	// profile it plays is answered on the main domain and the distribution
	// host keeps serving every release.
	client := s.clientHandler()
	for _, method := range skinsMethods {
		mux.Handle(method+" "+ClientPrefix+"/", client)
	}
	mux.HandleFunc("GET /installer/stable/installer-info.json", s.handleInstallerInfo)
	// The releases a component publishes, with the real files each one carries.
	// It is metadata a launcher reads before it installs — which version is
	// current and which paths its package holds — never authority: what may be
	// installed is decided by the signed manifest and the package's SHA-256.
	mux.HandleFunc("GET /{component}/versions.json", s.handleVersions)
	mux.HandleFunc("GET /{component}/stable/{asset}", s.handleAsset)
	mux.HandleFunc("GET /", s.handleSite)
	return s.withLogging(s.withRecovery(mux))
}

// handleInstallerInfo describes the installer this server publishes, so an
// installed copy can tell whether a newer one exists.
//
// The version comes from the source the release workflow checks the tag
// against, not from a release name: the installer's release tag is a fixed name
// ("installer-stable"), so it carries no version to compare.
func (s *Server) handleInstallerInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"name":        "Nebula Installer",
		"version":     nebulaConfig.InstallerVersion,
		"channel":     nebulaConfig.Channel,
		"url":         s.cfg.InstallerURL(),
		"checksumUrl": s.cfg.InstallerChecksumURL(),
		"notes":       "Nebula Installer " + nebulaConfig.InstallerVersion,
	})
}

// handleSite serves the embedded website. Anything the site does not contain is
// answered with the server's own JSON 404: a mistyped release path must look
// like a missing release, not like a missing page.
func (s *Server) handleSite(w http.ResponseWriter, r *http.Request) {
	if !nebulaweb.Exists(r.URL.Path) {
		s.handleNotFound(w, r)
		return
	}
	s.site.ServeHTTP(w, r)
}

// Routes the server answers. They are the URLs the installer and the launcher
// are built with, so they are not configurable per request. A route says what
// it serves and which component it belongs to — never the repository and the
// tag behind it: which GitHub repository a release is published from is an
// operator's detail, and a public route list is not the place for it.
type routeInfo struct {
	Path        string `json:"path"`
	Component   string `json:"component"`
	ContentType string `json:"contentType"`
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	routes := make([]routeInfo, 0, 6)
	for _, component := range s.cfg.components() {
		if component.Name == s.cfg.Installer.Name {
			routes = append(routes,
				routeInfo{Path: "/installer/stable/" + InstallerAsset, Component: component.Name,
					ContentType: assetContentType(InstallerAsset)},
				routeInfo{Path: "/installer/stable/" + InstallerChecksum, Component: component.Name,
					ContentType: assetContentType(InstallerChecksum)},
			)
			continue
		}
		routes = append(routes,
			routeInfo{
				Path:        "/" + component.Name + "/stable/" + component.ManifestName,
				Component:   component.Name,
				ContentType: "application/json; charset=utf-8",
			},
			routeInfo{
				Path:        "/" + component.Name + "/versions.json",
				Component:   component.Name,
				ContentType: "application/json; charset=utf-8",
			},
		)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":           "nebula-server",
		"version":        s.cfg.Version,
		"serveComponent": s.cfg.servedLabel(),
		"site":           s.cfg.SiteURL,
		"installer":      s.cfg.InstallerURL(),
		"checksum":       s.cfg.InstallerChecksumURL(),
		"routes":         routes,
		// The Skins API is a path on this address, so the route list names
		// the prefix and nothing else: whether the service is placed behind
		// this instance, and at which address, is an operator's detail.
		"skins": map[string]any{"prefix": SkinsPrefix},
	})
}

// handleHealth is the public probe: it says that this instance answers, which
// build it is and which component it serves, and nothing else. A token, a
// repository, a cache lifetime, a strictness switch and an internal service
// address are all an operator's business, and a public probe is not where they
// are read.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "ok",
		"version":        s.cfg.Version,
		"serveComponent": s.cfg.servedLabel(),
	})
}

func (s *Server) handleNotFound(w http.ResponseWriter, r *http.Request) {
	s.writeError(w, r, newError(CodeNotFound, "no route for "+r.URL.Path, nil))
}

func (s *Server) handleAsset(w http.ResponseWriter, r *http.Request) {
	component, ok := s.cfg.Component(r.PathValue("component"))
	if !ok {
		s.writeError(w, r, newError(CodeNotFound,
			"unknown component "+strconv.Quote(r.PathValue("component"))+
				"; this server serves the installer, launcher and client", nil))
		return
	}
	// SERVE_COMPONENT is normally empty, so one listener serves all three components.
	// It can be restricted for isolated tests or deployments.
	if !s.cfg.Serves(component.Name) {
		s.writeError(w, r, newError(CodeNotServed, fmt.Sprintf(
			"this instance serves the %s only; the %s has its own port",
			s.cfg.servedLabel(), component.Name), nil))
		return
	}
	// The requested name is cleaned with the same rule the published ones are, so
	// an invisible character on either side cannot break the lookup. Both sides
	// are logged when they are dirty: tolerating the character is not the same as
	// approving of it.
	name, removed := canonicalName(r.PathValue("asset"))
	if len(removed) > 0 {
		s.log.Warn("requested asset name contains characters that cannot be part of it",
			"path", r.URL.Path, "removed", describeRemoved(removed), "cleaned", quoteName(name))
		if name == "" {
			s.writeError(w, r, newError(CodeNotFound,
				"the requested asset name has no characters a release asset name can contain", nil))
			return
		}
	}
	kind, ok := allowedAsset(component, name)
	if !ok {
		s.writeError(w, r, newError(CodeNotFound, notAnAsset(component, name), nil))
		return
	}
	asset, err := s.resolve(r.Context(), component, name)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if kind == kindManifest {
		s.serveManifest(w, r, component, asset)
		return
	}
	s.servePackage(w, r, component, asset)
}

const (
	kindManifest = "manifest"
	kindPackage  = "package"
)

// clientJarName is the mod jar the client publishes under the game's own name:
// `1.8.9.jar`, the file the launcher installs as `.nebula/client/1.8.9.jar`.
// It is the Nebula Client for Minecraft 1.8.9, not a vanilla Minecraft jar,
// and it is the one asset name that belongs to the client alone.
const clientJarName = "1.8.9.jar"

// notAnAsset explains what the component does publish, so a caller sees the real
// names. A component without a manifest (the installer) publishes two fixed
// files, and a message about a manifest would be wrong for it.
func notAnAsset(component Component, name string) string {
	if component.ManifestName == "" {
		return fmt.Sprintf("%s is not a file of the %s release; it publishes %s and %s",
			quoteName(name), component.Name, quoteName(InstallerAsset), quoteName(InstallerChecksum))
	}
	packages := "nebula-" + component.Name + "-<version>.zip"
	if component.Name == "client" {
		packages = "nebula-client-<version>.zip and 1.8.9.jar"
	}
	return fmt.Sprintf("%s is not an asset of the %s release; it publishes %s and %s",
		quoteName(name), component.Name, quoteName(component.ManifestName), quoteName(packages))
}

// allowedAsset decides whether a requested name is something this component's
// release is allowed to contain. It keeps the proxy from becoming a generic
// GitHub asset reader: only the manifest and the component's own packages are
// reachable.
func allowedAsset(component Component, name string) (string, bool) {
	if component.Name == "installer" {
		if name == "NebulaInstaller.exe" || name == "NebulaInstaller.exe.sha256" {
			return kindPackage, true
		}
		return "", false
	}
	if name == component.ManifestName {
		return kindManifest, true
	}
	// A component publishes `nebula-<name>-<version>.<ext>`; the client also
	// publishes its mod jar under the game's own name — `1.8.9.jar`, the file
	// the launcher installs into `.nebula/client/`. That name belongs to the
	// client alone: an application is not a jar, so the launcher stays zip-only,
	// and no other component may take the client's jar name.
	prefix := "nebula-" + component.Name + "-"
	client_jar := component.Name == "client" && name == clientJarName
	if !strings.HasPrefix(name, prefix) && !client_jar {
		return "", false
	}
	if !validAssetName(name) {
		return "", false
	}
	// A component's package is a packed tree, and the client publishes its mod
	// jar too — `1.8.9.jar`, the file the launcher installs into its own
	// folder. The manifest the server serves names the file, so both are streamed;
	// the launcher stays zip-only, because an application is not a jar.
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".zip") {
		return kindPackage, true
	}
	if component.Name == "client" && strings.HasSuffix(lower, ".jar") {
		return kindPackage, true
	}
	return "", false
}

// validAssetName keeps a path segment to characters a release asset name uses,
// so nothing surprising reaches the GitHub URL.
func validAssetName(name string) bool {
	if len(name) == 0 || len(name) > 128 {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-', r == '_', r == '.', r == '+':
		default:
			return false
		}
	}
	return true
}

// resolve returns the asset, reusing a cached id for AssetCacheTTL.
//
// The cache holds only the asset's identity, never its bytes: the download is
// always a fresh stream from GitHub.
func (s *Server) resolve(ctx context.Context, component Component, name string) (*Asset, error) {
	key := component.Name + "/" + component.Tag + "/" + name
	now := s.now()

	s.mu.RLock()
	entry, ok := s.cache[key]
	s.mu.RUnlock()
	if ok && s.cfg.AssetCacheTTL > 0 && now.Sub(entry.fetched) < s.cfg.AssetCacheTTL {
		asset := entry.asset
		return &asset, nil
	}

	asset, fixups, err := s.gh.Resolve(ctx, component.Repo, component.Tag, name)
	// A published name that had to be cleaned is reported even when the lookup
	// fails, so a 404 says which asset is misnamed instead of only that one is
	// missing.
	for _, fixup := range fixups {
		s.log.Warn("release asset name contains characters that cannot be part of it",
			"component", component.Name, "repo", component.Repo, "tag", component.Tag,
			"published", quoteName(fixup.Published),
			"cleaned", quoteName(fixup.Cleaned),
			"removed", describeRemoved(fixup.Removed))
	}
	if err != nil {
		return nil, err
	}
	// Headers carry the name the client asked for, never the corrupted published
	// one: an invisible character in Content-Disposition would reach a client that
	// then saves a file nobody can find again.
	if cleaned, _ := canonicalName(asset.Name); cleaned != asset.Name {
		asset.Name = cleaned
	}
	s.mu.Lock()
	s.cache[key] = cachedAsset{asset: *asset, fetched: now}
	s.mu.Unlock()
	s.log.Info("resolved release asset",
		"component", component.Name, "repo", component.Repo, "tag", component.Tag,
		"asset", name, "size", asset.Size)
	return asset, nil
}

// manifestDoc is the part of a signed manifest the server inspects. The bytes
// are still served verbatim: nothing here is re-serialised.
type manifestDoc struct {
	Schema     int    `json:"schema"`
	Component  string `json:"component"`
	Channel    string `json:"channel"`
	Version    string `json:"version"`
	ReleasedAt string `json:"released_at"`
	Notes      string `json:"notes"`
	Package    struct {
		URL    string `json:"url"`
		Size   int64  `json:"size"`
		SHA256 string `json:"sha256"`
		Format string `json:"format"`
	} `json:"package"`
}

// serveManifest proxies the signed manifest unchanged, after checking that it
// is the document this route is supposed to serve.
//
// The bytes are what the signature covers, so they are written exactly as GitHub
// stored them: the server has no key and must never re-sign or re-serialise.
func (s *Server) serveManifest(w http.ResponseWriter, r *http.Request, component Component, asset *Asset) {
	resp, err := s.gh.Open(r.Context(), asset.URL, "")
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		s.writeError(w, r, upstreamError(resp, component, asset.Name))
		return
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestBytes+1))
	if err != nil {
		s.writeError(w, r, newError(CodeUpstream, "the manifest download failed", err))
		return
	}
	if len(body) > maxManifestBytes {
		s.writeError(w, r, newError(CodeManifestInvalid, "the published manifest is larger than 2 MiB", nil))
		return
	}
	doc, err := s.inspectManifest(component, body)
	if err != nil {
		s.writeError(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-cache, must-revalidate")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Nebula-Component", component.Name)
	w.Header().Set("X-Nebula-Version", doc.Version)
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	if _, err := w.Write(body); err != nil {
		s.log.Debug("manifest write failed", "component", component.Name, "err", err)
	}
}

// inspectManifest checks that the bytes really are this component's manifest and
// that its package URL points at this server.
func (s *Server) inspectManifest(component Component, body []byte) (*manifestDoc, error) {
	var doc manifestDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, newError(CodeManifestInvalid, "the published manifest is not valid JSON", err)
	}
	if doc.Schema < 2 {
		return nil, newError(CodeManifestInvalid,
			fmt.Sprintf("the published manifest has schema %d; this server expects 2", doc.Schema), nil)
	}
	if !strings.EqualFold(doc.Component, component.Name) {
		return nil, newError(CodeManifestComponent,
			fmt.Sprintf("the release in %s publishes a %q manifest, but this route serves the %q",
				component.Repo, doc.Component, component.Name), nil)
	}
	if err := s.checkPackageURL(component, doc.Package.URL); err != nil {
		return nil, err
	}
	return &doc, nil
}

// checkPackageURL decides whether the signed package URL may be handed to a
// client.
//
// A URL under this instance's own PUBLIC_BASE_URL is the operator's business,
// whatever its scheme: that is the address this process is published at, and a
// deployment without TLS in front of it is a decision, not a mistake the server
// can make. Anything else has to be https, because the server cannot vouch for
// a host it does not serve.
func (s *Server) checkPackageURL(component Component, rawURL string) error {
	url := strings.TrimSpace(rawURL)
	base := s.cfg.PublicBaseURL
	onThisServer := base != "" && (url == base || strings.HasPrefix(url, base+"/"))
	if onThisServer {
		return nil
	}
	if !strings.HasPrefix(strings.ToLower(url), "https://") {
		return newError(CodeManifestInvalid, fmt.Sprintf(
			"the manifest's package URL %q is neither https nor under this server's public base URL %q",
			url, base), nil)
	}
	if base == "" {
		// Nothing to compare against: PUBLIC_BASE_URL is unset, which /healthz
		// already reports.
		return nil
	}
	detail := fmt.Sprintf("the manifest's package URL is %s, which is not under %s; "+
		"the release was signed with a different public base URL, so clients would download from elsewhere",
		url, base)
	if s.cfg.StrictManifestURL {
		return newError(CodeManifestURL, detail, nil)
	}
	s.log.Warn("manifest package URL is not on this server", "component", component.Name, "url", url)
	return nil
}

// servePackage streams a release asset to the client, forwarding a Range request
// so a download can be resumed.
func (s *Server) servePackage(w http.ResponseWriter, r *http.Request, component Component, asset *Asset) {
	rangeHeader := r.Header.Get("Range")

	if r.Method == http.MethodHead {
		size := asset.Size
		w.Header().Set("Content-Type", assetContentType(asset.Name))
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", asset.Name))
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.WriteHeader(http.StatusOK)
		return
	}

	resp, err := s.gh.Open(r.Context(), asset.URL, rangeHeader)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
	case http.StatusRequestedRangeNotSatisfiable:
		copyIfSet(w.Header(), resp.Header, "Content-Range")
		w.Header().Set("Accept-Ranges", "bytes")
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	default:
		s.writeError(w, r, upstreamError(resp, component, asset.Name))
		return
	}

	copyIfSet(w.Header(), resp.Header, "Content-Length")
	copyIfSet(w.Header(), resp.Header, "Content-Range")
	copyIfSet(w.Header(), resp.Header, "ETag")
	copyIfSet(w.Header(), resp.Header, "Last-Modified")
	if w.Header().Get("Accept-Ranges") == "" {
		w.Header().Set("Accept-Ranges", "bytes")
	}
	w.Header().Set("Content-Type", assetContentType(asset.Name))
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", asset.Name))
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Nebula-Component", component.Name)
	w.WriteHeader(resp.StatusCode)

	if err := stream(w, resp.Body); err != nil {
		// The status is already sent, so the only honest signal left is the
		// server log; the client sees a truncated body and retries.
		s.log.Warn("package stream ended early",
			"component", component.Name, "asset", asset.Name, "err", err)
	}
}

// stream copies the asset to the client with a fixed buffer and a periodic
// flush. Nothing is buffered beyond one chunk, so memory per download is flat
// and the transfer runs at whatever the client's line allows.
func assetContentType(name string) string {
	switch {
	case strings.EqualFold(name, "NebulaInstaller.exe"):
		return "application/vnd.microsoft.portable-executable"
	case strings.EqualFold(name, "NebulaInstaller.exe.sha256"):
		return "text/plain; charset=utf-8"
	case strings.HasSuffix(strings.ToLower(name), ".zip"):
		return "application/zip"
	case strings.HasSuffix(strings.ToLower(name), ".jar"):
		// The client publishes its mod under the game's own name, and a jar is
		// not a zip by name even though the bytes are a zip container: the
		// launcher saves it as a file, and the type says what it is.
		return "application/java-archive"
	default:
		return "application/octet-stream"
	}
}

func stream(w http.ResponseWriter, src io.Reader) error {
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, copyBuffer)
	sinceFlush := 0
	for {
		n, readErr := src.Read(buf)
		if n > 0 {
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return writeErr
			}
			sinceFlush += n
			if flusher != nil && sinceFlush >= flushEvery {
				flusher.Flush()
				sinceFlush = 0
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

// upstreamError maps a non-2xx asset answer to a client-facing error.
func upstreamError(resp *http.Response, component Component, name string) error {
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return githubAuthError(resp, component.Repo)
	case http.StatusNotFound:
		return newError(CodeNotFound,
			fmt.Sprintf("asset %q is no longer part of the %s release", name, component.Name), nil)
	default:
		return newError(CodeGitHubError,
			fmt.Sprintf("GitHub answered HTTP %d while reading %s", resp.StatusCode, name), nil)
	}
}

// copyIfSet copies one header when the upstream set it.
func copyIfSet(dst, src http.Header, name string) {
	if value := src.Get(name); value != "" {
		dst.Set(name, value)
	}
}

// writeJSON writes a small JSON answer.
func writeJSON(w http.ResponseWriter, status int, payload any) {
	body, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		http.Error(w, "{}", http.StatusInternalServerError)
		return
	}
	body = append(body, '\n')
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// writeError sends the JSON error body and the X-Nebula-Error code.
func (s *Server) writeError(w http.ResponseWriter, r *http.Request, err error) {
	e := asError(err)
	logArgs := []any{
		"method", r.Method,
		"path", r.URL.Path,
		"code", e.Code,
		"status", e.Status,
		"detail", e.Detail,
	}
	if e.Err != nil {
		logArgs = append(logArgs, "err", e.Err.Error())
	}
	if e.Status >= 500 {
		s.log.Error("request failed", logArgs...)
	} else {
		s.log.Warn("request rejected", logArgs...)
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Nebula-Error", e.Code)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	body, marshalErr := json.Marshal(struct {
		Error  string `json:"error"`
		Detail string `json:"detail"`
	}{Error: e.Code, Detail: e.Detail})
	if marshalErr != nil {
		http.Error(w, `{"error":"internal"}`, http.StatusInternalServerError)
		return
	}
	body = append(body, '\n')
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(e.Status)
	_, _ = w.Write(body)
}

// withRecovery turns a panic into a 500 instead of a dropped connection.
func (s *Server) withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				s.log.Error("panic while serving", "path", r.URL.Path, "panic", fmt.Sprint(v))
				s.writeError(w, r, &Error{Code: CodeUpstream, Status: http.StatusInternalServerError,
					Detail: "internal error"})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// statusRecorder remembers what was sent, for the access log.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(p)
	r.bytes += int64(n)
	return n, err
}

// Flush keeps the streaming path working through the recorder.
func (r *statusRecorder) Flush() {
	if flusher, ok := r.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// withLogging records one line per request: method, path, status, bytes, time.
func (s *Server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		recorder := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(recorder, r)
		status := recorder.status
		if status == 0 {
			status = http.StatusOK
		}
		level := slog.LevelInfo
		if status >= 500 {
			level = slog.LevelError
		} else if status >= 400 {
			level = slog.LevelWarn
		}
		if s.log.Enabled(r.Context(), level) {
			s.log.Log(r.Context(), level, "request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", status,
				"bytes", recorder.bytes,
				"duration", time.Since(started).Round(time.Millisecond).String(),
				"range", r.Header.Get("Range"),
			)
		}
	})
}
