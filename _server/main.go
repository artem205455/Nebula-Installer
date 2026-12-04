package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	installerRepo = "artem205455/Nebula-Installer"
	clientRepo    = "artem205455/Nebula-Client"
	launcherRepo  = "artem205455/Nebula-Launcher"
)

type asset struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	Size int64  `json:"size"`
}
type release struct {
	TagName string  `json:"tag_name"`
	Draft   bool    `json:"draft"`
	Assets  []asset `json:"assets"`
}
type target struct {
	component, repo, tag string
}
type cached struct {
	a  asset
	at time.Time
}

var (
	token         string
	api           = "https://api.github.com"
	apiHTTPClient = newHTTPClient(30 * time.Second)
	streamClient  = newHTTPClient(0) // Package streams are bounded by the caller's context, not a global timeout.
	cacheMu       sync.Mutex
	cache         = map[string]cached{}
)

func main() {
	loadDotEnv(".env")
	var err error
	token, err = readToken()
	if err != nil {
		log.Fatal(err)
	}
	if v := strings.TrimSpace(os.Getenv("GITHUB_API")); v != "" {
		api = strings.TrimRight(v, "/")
	}
	if timeout := envDuration("GITHUB_TIMEOUT", 30*time.Second); timeout > 0 {
		apiHTTPClient.Timeout = timeout
		if transport, ok := apiHTTPClient.Transport.(*http.Transport); ok {
			transport.ResponseHeaderTimeout = timeout
		}
	}

	targets := map[string]target{
		"installer": {"installer", installerRepo, "installer-stable"},
		"client":    {"client", clientRepo, "client-stable"},
		"launcher":  {"launcher", launcherRepo, "launcher-stable"},
	}
	mux := newDistributionHandler(targets)

	var panelHandler http.Handler
	if auth, authErr := newAuthService(); authErr != nil {
		log.Printf("panel disabled: %v", authErr)
	} else {
		panelHandler = auth.handler()
		log.Printf("component=nebula-panel enabled=true public_url=%s", auth.publicURL)
	}

	// Both public hostnames must reach the gateway on 39079. The distribution
	// listener is private and is reached only through the local reverse proxy.
	websiteAddr := "0.0.0.0:39079"
	distributionAddr := "127.0.0.1:39080"

	distributionHandler := logRequests(mux)

	// The public gateway listens on 39079. Route all public hostnames here.
	// Only installer.nebula.xyz.ci is reverse-proxied to the private listener.
	websiteFiles := http.FileServer(http.Dir("./web"))
	distributionURL, _ := url.Parse("http://127.0.0.1:39080")
	distributionProxy := httputil.NewSingleHostReverseProxy(distributionURL)
	distributionProxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		log.Printf("reverse_proxy_error host=%q path=%q error=%v", r.Host, r.URL.Path, err)
		http.Error(w, "Nebula distribution is temporarily unavailable", http.StatusBadGateway)
	}
	gatewayHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A hosting reverse proxy may preserve Host, or pass the original
		// hostname in X-Forwarded-Host while replacing r.Host with an internal name.
		host := strings.TrimSpace(r.Host)
		// Prefer a forwarded hostname only when it names one of our public
		// virtual hosts. Some hosting gateways replace Host with an internal
		// container name and expose the original domain in X-Forwarded-Host.
		// The allowlist prevents arbitrary forwarded values from changing routes.
		forwardedHost := strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
		if i := strings.IndexByte(forwardedHost, ','); i >= 0 {
			forwardedHost = strings.TrimSpace(forwardedHost[:i])
		}
		if h, _, err := net.SplitHostPort(forwardedHost); err == nil {
			forwardedHost = h
		}
		forwardedHost = strings.ToLower(strings.TrimSuffix(strings.Trim(forwardedHost, "[]"), "."))
		if forwardedHost == "nebula.xyz.ci" || forwardedHost == "panel.nebula.xyz.ci" || forwardedHost == "installer.nebula.xyz.ci" {
			host = forwardedHost
		} else if trustedProxy(r) && forwardedHost != "" {
			host = forwardedHost
		}
		// X-Forwarded-Host can contain a comma-separated proxy chain.
		if i := strings.IndexByte(host, ','); i >= 0 {
			host = strings.TrimSpace(host[:i])
		}
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
		proto := requestProtocol(r)
		log.Printf("gateway_route host=%q proto=%q path=%q", host, proto, r.URL.Path)

		// Enforce HTTPS for the canonical website and the existing installer host.
		if proto == "http" && (host == "nebula.xyz.ci" || host == "installer.nebula.xyz.ci" || host == "panel.nebula.xyz.ci") {
			canonicalHost := host
			if canonicalHost == "panel.nebula.xyz.ci" {
				canonicalHost = "nebula.xyz.ci"
			}
			http.Redirect(w, r, "https://"+canonicalHost+r.URL.RequestURI(), http.StatusPermanentRedirect)
			return
		}

		// Retire the former account subdomain without breaking old bookmarks.
		// Account pages, APIs and cosmetics now share the main website origin.
		if host == "panel.nebula.xyz.ci" {
			target := "https://nebula.xyz.ci" + r.URL.RequestURI()
			http.Redirect(w, r, target, http.StatusPermanentRedirect)
			return
		}

		if host == "nebula.xyz.ci" && (r.URL.Path == "/login" || r.URL.Path == "/login/" || r.URL.Path == "/account" || r.URL.Path == "/account/" || r.URL.Path == "/panel") {
			w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
			http.ServeFile(w, r, "./web/panel.html")
			return
		}
		if host == "nebula.xyz.ci" && (r.URL.Path == "/dashboard" || r.URL.Path == "/dashboard/") {
			w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
			http.ServeFile(w, r, "./web/dashboard.html")
			return
		}
		if host == "nebula.xyz.ci" && (r.URL.Path == "/panel.css" || r.URL.Path == "/panel.js" || r.URL.Path == "/dashboard.css" || r.URL.Path == "/dashboard.js" || strings.HasPrefix(r.URL.Path, "/assets/")) {
			if strings.HasSuffix(r.URL.Path, ".js") || strings.HasSuffix(r.URL.Path, ".css") {
				w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
				w.Header().Set("Pragma", "no-cache")
				w.Header().Set("Expires", "0")
			}
			websiteFiles.ServeHTTP(w, r)
			return
		}
		if host == "nebula.xyz.ci" && (strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/cosmetics/") || r.URL.Path == "/verify") {
			if panelHandler == nil {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "account_not_configured", "message": "Личный кабинет временно не настроен."})
				return
			}
			panelHandler.ServeHTTP(w, r)
			return
		}

		if host == "installer.nebula.xyz.ci" {
			// Keep the old root URL usable: it now redirects to the real
			// installer asset route instead of returning a confusing 404.
			if r.URL.Path == "/" {
				http.Redirect(w, r, "/installer/stable/NebulaInstaller.exe", http.StatusFound)
				return
			}
			r.Header.Set("X-Forwarded-Host", host)
			r.Header.Set("X-Forwarded-Proto", proto)
			distributionProxy.ServeHTTP(w, r)
			return
		}

		// Serve the website for its canonical host and provider-internal hostnames.
		// Only the explicit installer hostname is routed to Distribution.
		// Friendly routes for the public trust and information pages.
		if page, ok := sitePageFile(r.URL.Path); ok {
			http.ServeFile(w, r, "./web/"+page)
			return
		}
		websiteFiles.ServeHTTP(w, r)
	})
	distributionServer := &http.Server{
		Addr:              distributionAddr,
		Handler:           distributionHandler,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	certFile, keyFile := tlsFiles()
	log.Printf("component=nebula-gateway website_root=./web installer_proxy=http://127.0.0.1:39080 tls_cert=%s listening=%s", certFile, websiteAddr)
	log.Printf("component=nebula-distribution routes=installer,client,launcher listening=%s", distributionAddr)

	errCh := make(chan error, 2)
	go func() {
		errCh <- listenHTTPAndHTTPS(websiteAddr, certFile, keyFile, logRequests(siteSecurityHeaders(gatewayHandler)))
	}()
	go func() { errCh <- distributionServer.ListenAndServe() }()

	if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("server stopped: %v", err)
	}

}

// newHTTPClient shares conservative transport limits between API and asset traffic.
// A zero client timeout is reserved for package streaming, whose request context
// is cancelled when the downloader disconnects.
func querySuffix(r *http.Request) string {
	if r.URL.RawQuery == "" {
		return ""
	}
	return "?" + r.URL.RawQuery
}

func newHTTPClient(timeout time.Duration) *http.Client {
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     true,
		DialContext:           (&net.Dialer{Timeout: 12 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   16,
	}
	return &http.Client{Timeout: timeout, Transport: transport}
}

// doGitHubAPI retries only transient connection failures and temporary upstream
// responses. Authentication and missing-release responses are never retried.
func doGitHubAPI(req *http.Request) (*http.Response, error) {
	for attempt := 0; attempt < 3; attempt++ {
		resp, err := apiHTTPClient.Do(req)
		if err == nil {
			if resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
				return resp, nil
			}
			if attempt == 2 {
				return resp, nil
			}
			_ = resp.Body.Close()
		} else if req.Context().Err() != nil {
			return nil, req.Context().Err()
		} else if attempt == 2 {
			return nil, err
		}
		delay := time.Duration(250*(1<<attempt)) * time.Millisecond
		timer := time.NewTimer(delay)
		select {
		case <-req.Context().Done():
			if !timer.Stop() {
				<-timer.C
			}
			return nil, req.Context().Err()
		case <-timer.C:
		}
	}
	return nil, errors.New("GitHub API retry loop ended unexpectedly")
}

// newDistributionHandler exposes only explicit component routes. The public
// website is handled by the gateway and never shares the distribution root.
func newDistributionHandler(targets map[string]target) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		jsonReply(w, http.StatusOK, map[string]string{"status": "ok", "component": "nebula-distribution"})
	})
	mux.HandleFunc("HEAD /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		path := strings.Trim(r.URL.Path, "/")
		parts := strings.SplitN(path, "/", 2)
		t, ok := targets[parts[0]]
		if !ok {
			http.NotFound(w, r)
			return
		}
		route(t, w, r)
	})
	return mux
}

// loadDotEnv loads simple KEY=VALUE entries from .env without overriding
// variables already provided by the hosting panel.
func loadDotEnv(path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("dotenv: cannot read %s: %v", path, err)
		}
		return
	}
	for lineNo, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			log.Printf("dotenv: ignoring malformed line %d", lineNo+1)
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" {
			continue
		}
		if len(value) >= 2 && ((value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'')) {
			value = value[1 : len(value)-1]
		}
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, value)
		}
	}
	log.Printf("dotenv: loaded configuration from %s (secret values hidden)", path)
}

func readToken() (string, error) {
	// Hosting panels and .env files can provide the secret directly. The private
	// token file remains a fallback for panels without environment settings.
	if value := strings.TrimSpace(os.Getenv("GITHUB_TOKEN")); value != "" {
		return strings.Trim(value, "\"'"), nil
	}
	const tokenPath = "files/token.txt"
	b, err := os.ReadFile(tokenPath)
	if err != nil {
		return "", fmt.Errorf("cannot read %s: %w", tokenPath, err)
	}
	v := strings.TrimSpace(string(b))
	if strings.HasPrefix(v, "GITHUB_TOKEN=") {
		v = strings.TrimSpace(strings.TrimPrefix(v, "GITHUB_TOKEN="))
	}
	v = strings.Trim(v, "\"'")
	if v == "" {
		return "", fmt.Errorf("%s is empty", tokenPath)
	}
	return v, nil
}

func route(t target, w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" && r.Method != "HEAD" {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", 405)
		return
	}
	if t.component == "installer" {
		const prefix = "/installer/stable/"
		if !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, prefix)
		if name != "NebulaInstaller.exe" && name != "NebulaInstaller.exe.sha256" {
			http.NotFound(w, r)
			return
		}
		a, err := resolve(r.Context(), t, name)
		if err != nil {
			upstreamError(w, err)
			return
		}
		streamAsset(w, r, a, name)
		return
	}
	prefix := "/" + t.component + "/stable/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, prefix)
	if name == "" || strings.Contains(name, "/") || !allowed(t.component, name) {
		http.NotFound(w, r)
		return
	}
	a, err := resolve(r.Context(), t, name)
	if err != nil {
		upstreamError(w, err)
		return
	}
	streamAsset(w, r, a, name)
}

func allowed(component, name string) bool {
	switch component {
	case "client":
		return name == "client-manifest.json" || (strings.HasPrefix(name, "nebula-client-") && strings.HasSuffix(name, ".zip"))
	case "launcher":
		return name == "launcher-manifest.json" || (strings.HasPrefix(name, "nebula-launcher-") && strings.HasSuffix(name, ".zip"))
	}
	return false
}

func resolve(ctx context.Context, t target, name string) (asset, error) {
	key := t.repo + "@" + t.tag + "/" + name
	cacheMu.Lock()
	if c, ok := cache[key]; ok && time.Since(c.at) < 45*time.Second {
		cacheMu.Unlock()
		return c.a, nil
	}
	cacheMu.Unlock()

	u := api + "/repos/" + t.repo + "/releases/tags/" + url.PathEscape(t.tag)
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return asset{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "Nebula-Three-Port-Server")
	resp, err := doGitHubAPI(req)
	if err != nil {
		return asset{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return asset{}, fmt.Errorf("GitHub release lookup returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var rel release
	if err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rel); err != nil {
		return asset{}, err
	}
	if rel.Draft || rel.TagName != t.tag {
		return asset{}, fmt.Errorf("release tag %q is missing or draft", t.tag)
	}
	for _, a := range rel.Assets {
		if a.Name == name && a.URL != "" {
			cacheMu.Lock()
			cache[key] = cached{a: a, at: time.Now()}
			cacheMu.Unlock()
			return a, nil
		}
	}
	return asset{}, fmt.Errorf("asset %q not found in %s@%s", name, t.repo, t.tag)
}

func streamAsset(w http.ResponseWriter, r *http.Request, a asset, name string) {
	req, err := http.NewRequestWithContext(r.Context(), "GET", a.URL, nil)
	if err != nil {
		http.Error(w, "cannot create upstream request", 500)
		return
	}
	req.Header.Set("Accept", "application/octet-stream")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "Nebula-Three-Port-Server")
	if v := r.Header.Get("Range"); v != "" {
		req.Header.Set("Range", v)
	}
	resp, err := streamClient.Do(req)
	if err != nil {
		http.Error(w, "upstream asset download failed", 502)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		for _, h := range []string{"Content-Range", "Accept-Ranges"} {
			if v := resp.Header.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		http.Error(w, fmt.Sprintf("GitHub asset storage returned HTTP %d", resp.StatusCode), http.StatusBadGateway)
		return
	}
	for _, h := range []string{"Content-Length", "Content-Range", "Accept-Ranges", "ETag", "Last-Modified"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	// JSON manifests must be served inline so browsers and launchers can read
	// the response as JSON. Only actual downloadable binaries/archives get an
	// attachment disposition.
	if strings.HasSuffix(strings.ToLower(name), ".json") {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	} else {
		w.Header().Set("Content-Disposition", `attachment; filename="`+strings.ReplaceAll(name, `"`, `_`)+`"`)
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	switch {
	case strings.HasSuffix(strings.ToLower(name), ".json"):
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	case name == "NebulaInstaller.exe":
		w.Header().Set("Content-Type", "application/vnd.microsoft.portable-executable")
	case strings.HasSuffix(strings.ToLower(name), ".sha256"):
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	default:
		w.Header().Set("Content-Type", "application/zip")
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(resp.StatusCode)
	if r.Method != "HEAD" {
		_, _ = io.CopyBuffer(w, resp.Body, make([]byte, 128<<10))
	}
}

func upstreamError(w http.ResponseWriter, err error) {
	log.Printf("upstream error: %v", err)
	status := http.StatusBadGateway
	code := "github_error"
	message := "The release service could not complete the request."
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		status, code = http.StatusGatewayTimeout, "github_unreachable"
		message = "The release service timed out while contacting GitHub."
	} else if strings.Contains(err.Error(), "HTTP 404") || strings.Contains(err.Error(), "not found") || strings.Contains(err.Error(), "release tag ") {
		status, code = http.StatusNotFound, "not_published"
		message = "The requested release or asset has not been published."
	} else if strings.Contains(err.Error(), "HTTP 401") || strings.Contains(err.Error(), "HTTP 403") {
		status, code = http.StatusServiceUnavailable, "github_auth"
		message = "The server cannot access the private release repository."
	} else if strings.Contains(err.Error(), "HTTP 429") {
		status, code = http.StatusServiceUnavailable, "github_rate_limited"
		message = "GitHub temporarily limited requests from the server."
	}
	jsonReply(w, status, map[string]string{"error": code, "detail": message})
}
func envDuration(name string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	if d, err := time.ParseDuration(raw); err == nil && d > 0 {
		return d
	}
	if seconds, err := strconv.Atoi(raw); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	log.Printf("config: invalid %s value %q; using default %s", name, raw, fallback)
	return fallback
}

func jsonReply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		log.Printf("request_start method=%s host=%q path=%q remote=%q", r.Method, r.Host, r.URL.Path, r.RemoteAddr)
		next.ServeHTTP(w, r)
		log.Printf("request_done method=%s host=%q path=%q duration=%s", r.Method, r.Host, r.URL.Path, time.Since(start))
	})
}
