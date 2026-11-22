// Command nebula-server serves Nebula's release manifests and packages to the
// installer and the launcher, streaming them from the private GitHub release
// repositories with a token that never leaves this process.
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
		fmt.Printf("listen=%s\npublicBaseURL=%s\nserveComponent=%s\ntoken=%s\nlauncher=%s@%s\nclient=%s@%s\nassetCacheTTL=%s\nstrictManifest=%t\n",
			cfg.Listen, cfg.PublicBaseURL, serving(cfg.ServeComponent), described(cfg.Token),
			cfg.Launcher.Repo, cfg.Launcher.Tag, cfg.Client.Repo, cfg.Client.Tag,
			cfg.AssetCacheTTL, cfg.StrictManifestURL)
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
		logger.Warn("PUBLIC_BASE_URL is not set: the server cannot tell you when a signed manifest points elsewhere")
	}

	server := &http.Server{
		Addr:              cfg.Listen,
		Handler:           releaseserve.New(cfg, logger).Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       30 * time.Second,
		// No WriteTimeout: a package download is as long as the player's line
		// takes. Idle connections are still bounded below.
		WriteTimeout: 0,
		IdleTimeout:  120 * time.Second,
	}

	shutdown := make(chan os.Signal, 1)
	signal.Notify(shutdown, os.Interrupt, syscall.SIGTERM)

	go func() {
		logger.Info("nebula-server listening",
			"addr", cfg.Listen, "version", version,
			"serves", serving(cfg.ServeComponent),
			"launcher", cfg.Launcher.Repo+"@"+cfg.Launcher.Tag,
			"client", cfg.Client.Repo+"@"+cfg.Client.Tag,
			"publicBaseURL", cfg.PublicBaseURL)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server stopped", "err", err)
			os.Exit(1)
		}
	}()

	<-shutdown
	logger.Info("shutting down")
	// A download in flight gets 20 seconds to finish; new connections stop at
	// once.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		logger.Error("shutdown incomplete", "err", err)
		_ = server.Close()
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
		return "launcher+client"
	}
	return strings.ToLower(strings.TrimSpace(component))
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
