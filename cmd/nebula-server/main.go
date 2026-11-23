// Command nebula-server serves the Nebula website and the three components'
// release files: the Windows installer, the launcher and the client. It streams
// them from the private GitHub release repositories with a token that never
// leaves this process.
//
// It stores nothing: each request resolves the release asset through the GitHub
// API (cached for a minute) and then streams the bytes, forwarding Range so a
// download can be resumed.
//
// Configuration is environment only — see server/README.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nebula-client/installer/internal/releaseserve"
)

// version is the server's own version. It is reported by /healthz so a deploy
// can be identified without opening the binary.
var version = "1.0.0"

func main() {
	listen := flag.String("listen", "", "address to bind, overrides LISTEN")
	healthCheck := flag.String("healthcheck", "", "probe a running server's /healthz URL and exit")
	printConfig := flag.Bool("print-config", false, "print the resolved configuration (never the token) and exit")
	flag.Parse()

	logger := newLogger()
	if *healthCheck != "" {
		os.Exit(probe(*healthCheck, logger))
	}

	cfg := releaseserve.FromEnv(version)
	if strings.TrimSpace(*listen) != "" {
		cfg.Listen = *listen
	}
	if *printConfig {
		printConfiguration(cfg)
		return
	}
	// A typo in SERVE_COMPONENT would leave a healthy-looking instance serving
	// nothing at all, so it stops the process instead of only a request. The same
	// goes for the asset names the routes compare against: one invisible
	// character there and every request for that component answers 404.
	if err := cfg.ValidateServeComponent(); err != nil {
		logger.Error("cannot start", "err", err)
		os.Exit(2)
	}
	if err := cfg.ValidateNames(); err != nil {
		logger.Error("cannot start", "err", err)
		os.Exit(2)
	}
	if cfg.Token == "" {
		logger.Warn("GITHUB_TOKEN is not set: every release request will answer 503 until it is")
	}
	if cfg.PublicBaseURL == "" {
		logger.Warn("PUBLIC_BASE_URL is not set: a signed manifest cannot be checked and the website has no download link")
	}

	srv := releaseserve.New(cfg, logger)
	if err := srv.SiteError(); err != nil {
		// The release routes do not depend on the site, so this is a warning: the
		// downloads keep working while the page is fixed.
		logger.Error("the website is unavailable; / will answer 503", "err", err, "webRoot", cfg.WebRoot)
	}
	handler := srv.Handler()

	// One handler, one or two listeners. The site and the releases are the same
	// document tree; WEB_LISTEN exists so a reverse proxy can map the site domain
	// and the download domain to different addresses on the same host.
	addresses := []string{cfg.Listen}
	if web := strings.TrimSpace(cfg.WebListen); web != "" && web != cfg.Listen {
		addresses = append(addresses, web)
	}

	servers := make([]*http.Server, 0, len(addresses))
	for _, addr := range addresses {
		servers = append(servers, newHTTPServer(addr, handler))
	}

	shutdown := make(chan os.Signal, 1)
	signal.Notify(shutdown, os.Interrupt, syscall.SIGTERM)

	errs := make(chan error, len(servers))
	var wg sync.WaitGroup
	for i, server := range servers {
		wg.Add(1)
		go func(addr string, server *http.Server) {
			defer wg.Done()
			logger.Info("nebula-server listening",
				"addr", addr, "version", version,
				"serves", serving(cfg.ServeComponent),
				"site", cfg.SiteURL,
				"installer", cfg.InstallerURL(),
				"publicBaseURL", cfg.PublicBaseURL)
			if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errs <- fmt.Errorf("%s: %w", addr, err)
			}
		}(addresses[i], server)
	}

	select {
	case err := <-errs:
		logger.Error("server stopped", "err", err)
		os.Exit(1)
	case <-shutdown:
	}

	logger.Info("shutting down")
	// A download in flight gets 20 seconds to finish; new connections stop at
	// once.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, server := range servers {
		if err := server.Shutdown(ctx); err != nil {
			logger.Error("shutdown incomplete", "addr", server.Addr, "err", err)
			_ = server.Close()
		}
	}
	wg.Wait()
}

// newHTTPServer builds a listener with the timeouts this server wants: a long
// package download must never hit a write timeout, but a stalled request must.
func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:    addr,
		Handler: handler,
		// The client sends a request line and headers, then reads for minutes.
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       30 * time.Second,
		// No WriteTimeout: a package download is as long as the player's line
		// takes. Idle connections are still bounded below.
		WriteTimeout: 0,
		IdleTimeout:  120 * time.Second,
	}
}

// newLogger writes text logs at INFO, or DEBUG when NEBULA_LOG=debug.
func newLogger() *slog.Logger {
	level := slog.LevelInfo
	if strings.EqualFold(strings.TrimSpace(os.Getenv("NEBULA_LOG")), "debug") {
		level = slog.LevelDebug
	}
	handler := slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	return slog.New(handler)
}

// printConfiguration writes the resolved settings for an operator to read before
// starting the service. It never prints the token, only whether it is configured.
func printConfiguration(cfg releaseserve.Config) {
	fmt.Printf("listen=%s\nwebListen=%s\npublicBaseURL=%s\nsiteURL=%s\nwebRoot=%s\n"+
		"installerURL=%s\nserveComponent=%s\ntoken=%s\n"+
		"launcher=%s@%s\nclient=%s@%s\ninstaller=%s@%s\n"+
		"assetCacheTTL=%s\nstrictManifest=%t\n",
		cfg.Listen, orNone(cfg.WebListen), cfg.PublicBaseURL, cfg.SiteURL, orNone(cfg.WebRoot),
		cfg.InstallerURL(), serving(cfg.ServeComponent), described(cfg.Token),
		cfg.Launcher.Repo, cfg.Launcher.Tag,
		cfg.Client.Repo, cfg.Client.Tag,
		cfg.Installer.Repo, cfg.Installer.Tag,
		cfg.AssetCacheTTL, cfg.StrictManifestURL)
}

// described renders a secret as "configured (N bytes)" or "missing".
func described(secret string) string {
	if strings.TrimSpace(secret) == "" {
		return "missing"
	}
	return fmt.Sprintf("configured (%d bytes)", len(secret))
}

// serving names what an instance answers for, in one word.
func serving(component string) string {
	if strings.TrimSpace(component) == "" {
		return "launcher+client+installer"
	}
	return strings.ToLower(strings.TrimSpace(component))
}

// orNone renders an optional setting so a blank line is unambiguous.
func orNone(value string) string {
	if strings.TrimSpace(value) == "" {
		return "none"
	}
	return value
}

// probe asks a running server whether it is healthy, for container health checks
// without curl in the image.
func probe(url string, logger *slog.Logger) int {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		logger.Error("healthcheck failed", "url", url, "err", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		logger.Error("healthcheck failed", "url", url, "status", resp.StatusCode)
		return 1
	}
	return 0
}
