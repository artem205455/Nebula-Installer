// Command nebula-server serves the Nebula website and all private release
// assets from one Go process: the two signed manifests and packages, and the
// Windows installer with its checksum.
//
// The site is served by the same handler as the releases, so a single listener
// answers `/`, `/api`, `/healthz` and every download. WEB_LISTEN adds a second
// listener for a deployment that maps the site domain to another local address;
// it is empty by default and no extra port is invented for it.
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

var version = "1.2.0"

func main() {
	listen := flag.String("listen", "", "distribution address, overrides LISTEN")
	webListen := flag.String("web-listen", "", "website address, overrides WEB_LISTEN")
	healthCheck := flag.String("healthcheck", "", "probe a running server's /healthz URL and exit")
	printConfig := flag.Bool("print-config", false, "print resolved configuration without secrets")
	flag.Parse()

	logger := newLogger()
	if *healthCheck != "" {
		os.Exit(probe(*healthCheck, logger))
	}

	cfg := releaseserve.FromEnv(version)
	if strings.TrimSpace(*listen) != "" {
		cfg.Listen = strings.TrimSpace(*listen)
	}
	webAddr := strings.TrimSpace(os.Getenv("WEB_LISTEN"))
	if strings.TrimSpace(*webListen) != "" {
		webAddr = strings.TrimSpace(*webListen)
	}
	if *printConfig {
		printConfiguration(cfg, webAddr)
		return
	}
	if err := cfg.ValidateServeComponent(); err != nil {
		logger.Error("cannot start", "error", err)
		os.Exit(2)
	}
	if err := cfg.ValidateNames(); err != nil {
		logger.Error("cannot start", "error", err)
		os.Exit(2)
	}
	// SKINS_URL is optional — an instance without the Skins service is a
	// correct deployment of everything else — but a value that is not an
	// address would answer every skin request with a 502 nobody can explain.
	if err := cfg.ValidateSkins(); err != nil {
		logger.Error("cannot start", "error", err)
		os.Exit(2)
	}
	if cfg.Token == "" {
		logger.Warn("GITHUB_TOKEN is missing: private installer, launcher and client releases will return 503")
	}

	handler := releaseserve.New(cfg, logger).Handler()

	// One handler, one or two listeners. The site lives on both, so whichever
	// hostname a proxy sends here answers with the page as well as the routes.
	addresses := []string{cfg.Listen}
	if webAddr != "" && webAddr != cfg.Listen {
		addresses = append(addresses, webAddr)
	}
	servers := make([]*http.Server, 0, len(addresses))
	for _, addr := range addresses {
		servers = append(servers, newHTTPServer(addr, handler))
	}

	errs := make(chan error, len(servers))
	var wg sync.WaitGroup
	for i := range servers {
		wg.Add(1)
		go func(addr string, server *http.Server) {
			defer wg.Done()
			logger.Info("Nebula endpoint listening",
				"addr", addr, "version", version,
				"site", cfg.SiteURL, "installer", cfg.InstallerURL())
			if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errs <- fmt.Errorf("%s endpoint: %w", addr, err)
			}
		}(addresses[i], servers[i])
	}

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	select {
	case sig := <-signals:
		logger.Info("shutdown signal received", "signal", sig.String())
	case err := <-errs:
		logger.Error("endpoint stopped", "error", err)
	}

	// A download in flight gets a moment to finish; new connections stop at once.
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	for _, server := range servers {
		if err := server.Shutdown(ctx); err != nil {
			logger.Warn("graceful shutdown incomplete", "addr", server.Addr, "error", err)
			_ = server.Close()
		}
	}
	wg.Wait()
}

// newHTTPServer builds a listener with the timeouts this server wants: a long
// package download must never hit a write timeout, but a stalled request must.
func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       30 * time.Second,
		// No WriteTimeout: a package download is as long as the player's line
		// takes. Idle connections are still bounded below.
		WriteTimeout: 0,
		IdleTimeout:  120 * time.Second,
	}
}

// printConfiguration writes the resolved settings for an operator to read before
// starting the service. It never prints the token, only whether it is configured.
func printConfiguration(cfg releaseserve.Config, webAddr string) {
	fmt.Printf("distributionListen=%s\nwebsiteListen=%s\npublicBaseURL=%s\nsiteURL=%s\n"+
		"installerURL=%s\ninstallerChecksumURL=%s\nserveComponent=%s\ntoken=%s\n"+
		"installer=%s@%s\nlauncher=%s@%s\nclient=%s@%s\n"+
		"skinsURL=%s\nskinsPublicURL=%s\n"+
		"assetCacheTTL=%s\ngithubTimeout=%s\nstrictManifest=%t\n",
		cfg.Listen, orNone(webAddr), cfg.PublicBaseURL, cfg.SiteURL,
		cfg.InstallerURL(), cfg.InstallerChecksumURL(), serving(cfg.ServeComponent), described(cfg.Token),
		cfg.Installer.Repo, cfg.Installer.Tag,
		cfg.Launcher.Repo, cfg.Launcher.Tag,
		cfg.Client.Repo, cfg.Client.Tag,
		orMissingSkins(cfg.SkinsURL), cfg.SkinsPublicURL(),
		cfg.AssetCacheTTL, cfg.APITimeout, cfg.StrictManifestURL)
}

// orNone renders an optional address so a blank value is unambiguous.
func orNone(value string) string {
	if strings.TrimSpace(value) == "" {
		return "none (served on distributionListen)"
	}
	return value
}

// orMissingSkins renders an absent SKINS_URL so a deployment that does not
// place the Skins API here is unambiguous in the printed configuration.
func orMissingSkins(value string) string {
	if strings.TrimSpace(value) == "" {
		return "not placed behind this server (the " + releaseserve.SkinsPrefix + " prefix answers 503)"
	}
	return value
}

func newLogger() *slog.Logger {
	level := slog.LevelInfo
	if strings.EqualFold(strings.TrimSpace(os.Getenv("NEBULA_LOG")), "debug") {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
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
		return "installer+launcher+client"
	}
	return strings.ToLower(strings.TrimSpace(component))
}

// probe asks a running server whether it is healthy, for container health checks
// without curl in the image.
func probe(url string, logger *slog.Logger) int {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		logger.Error("healthcheck failed", "url", url, "error", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		logger.Error("healthcheck failed", "url", url, "status", resp.StatusCode)
		return 1
	}
	return 0
}
