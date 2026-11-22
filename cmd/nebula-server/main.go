// Command nebula-server serves the Nebula website and all private release
// assets from one Go process. The website listens on WEB_LISTEN; the installer,
// launcher and client distribution API share LISTEN.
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
	nebulaweb "github.com/nebula-client/installer/internal/web"
)

var version = "1.1.0"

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
		cfg.Listen = *listen
	}
	if strings.TrimSpace(*webListen) != "" {
		*webListen = strings.TrimSpace(*webListen)
	}
	webAddr := envString("WEB_LISTEN", ":39082")
	if strings.TrimSpace(*webListen) != "" {
		webAddr = *webListen
	}
	if *printConfig {
		fmt.Printf("distributionListen=%s\nwebsiteListen=%s\npublicBaseURL=%s\nserveComponent=%s\ntoken=%s\ninstaller=%s@%s\nlauncher=%s@%s\nclient=%s@%s\n",
			cfg.Listen, webAddr, cfg.PublicBaseURL, serving(cfg.ServeComponent), described(cfg.Token),
			cfg.Installer.Repo, cfg.Installer.Tag, cfg.Launcher.Repo, cfg.Launcher.Tag,
			cfg.Client.Repo, cfg.Client.Tag)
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
	if cfg.Token == "" {
		logger.Warn("GITHUB_TOKEN is missing: private installer, launcher and client releases will return 503")
	}

	distribution := &http.Server{
		Addr: cfg.Listen, Handler: releaseserve.New(cfg, logger).Handler(),
		ReadHeaderTimeout: 15 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 0, IdleTimeout: 120 * time.Second,
	}
	website := &http.Server{
		Addr: webAddr, Handler: securityHeaders(nebulaweb.Handler()),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
	}

	errs := make(chan error, 2)
	start := func(name string, server *http.Server) {
		go func() {
			logger.Info("Nebula endpoint listening", "name", name, "addr", server.Addr, "version", version)
			if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errs <- fmt.Errorf("%s endpoint: %w", name, err)
			}
		}()
	}
	start("distribution", distribution)
	start("website", website)

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	select {
	case sig := <-signals:
		logger.Info("shutdown signal received", "signal", sig.String())
	case err := <-errs:
		logger.Error("endpoint stopped", "error", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	for _, server := range []*http.Server{website, distribution} {
		if err := server.Shutdown(ctx); err != nil {
			logger.Warn("graceful shutdown incomplete", "addr", server.Addr, "error", err)
			_ = server.Close()
		}
	}
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		next.ServeHTTP(w, r)
	})
}

func envString(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func newLogger() *slog.Logger {
	level := slog.LevelInfo
	if strings.EqualFold(strings.TrimSpace(os.Getenv("NEBULA_LOG")), "debug") {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
}

func described(secret string) string {
	if strings.TrimSpace(secret) == "" { return "missing" }
	return fmt.Sprintf("configured (%d bytes)", len(secret))
}

func serving(component string) string {
	if strings.TrimSpace(component) == "" { return "installer+launcher+client" }
	return strings.ToLower(strings.TrimSpace(component))
}

func probe(url string, logger *slog.Logger) int {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(url)
	if err != nil { logger.Error("healthcheck failed", "url", url, "error", err); return 1 }
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK { logger.Error("healthcheck failed", "url", url, "status", resp.StatusCode); return 1 }
	return 0
}
