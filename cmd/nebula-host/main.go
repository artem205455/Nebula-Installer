// Command nebula-host runs both Nebula distribution endpoints in one Go process.
// It is the Plugged.host entry point. The existing installer service on 39079
// is deliberately not referenced or managed here.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/nebula-client/installer/internal/releaseserve"
)

const version = "1.0.0"

type instance struct {
	name      string
	listen    string
	publicURL string
}

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: logLevel(),
	}))

	if strings.TrimSpace(releaseserve.FromEnv(version).Token) == "" {
		logger.Error("GitHub token missing: set GITHUB_TOKEN or create secrets/github-token.txt")
		os.Exit(2)
	}

	instances, err := configuredInstances()
	if err != nil {
		logger.Error("invalid configuration", "error", err)
		os.Exit(2)
	}

	servers := make([]*http.Server, 0, len(instances))
	errs := make(chan error, len(instances))

	for _, item := range instances {
		cfg := releaseserve.FromEnv(version)
		cfg.Listen = item.listen
		cfg.PublicBaseURL = item.publicURL
		cfg.ServeComponent = item.name

		if err := cfg.ValidateServeComponent(); err != nil {
			logger.Error("invalid component configuration", "component", item.name, "error", err)
			os.Exit(2)
		}

		server := &http.Server{
			Addr:              item.listen,
			Handler:           releaseserve.New(cfg, logger).Handler(),
			ReadHeaderTimeout: 15 * time.Second,
			ReadTimeout:       30 * time.Second,
			IdleTimeout:       120 * time.Second,
		}
		servers = append(servers, server)

		go func(s *http.Server, component string) {
			logger.Info("Nebula distribution endpoint starting",
				"component", component, "listen", s.Addr, "version", version)
			if err := s.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errs <- fmt.Errorf("%s endpoint: %w", component, err)
			}
		}(server, item.name)
	}

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)

	select {
	case sig := <-signals:
		logger.Info("shutdown signal received", "signal", sig.String())
	case err := <-errs:
		logger.Error("distribution endpoint stopped", "error", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, server := range servers {
		if err := server.Shutdown(ctx); err != nil {
			logger.Warn("graceful shutdown incomplete", "address", server.Addr, "error", err)
			_ = server.Close()
		}
	}
	logger.Info("Nebula distribution server stopped")
}

func configuredInstances() ([]instance, error) {
	clientPort, err := envPort("NEBULA_PORT_CLIENT", "39080")
	if err != nil {
		return nil, err
	}
	launcherPort, err := envPort("NEBULA_PORT_LAUNCHER", "39081")
	if err != nil {
		return nil, err
	}
	if clientPort == launcherPort {
		return nil, fmt.Errorf("client and launcher ports must be different")
	}
	if clientPort == "39079" || launcherPort == "39079" {
		return nil, fmt.Errorf("port 39079 belongs to the existing installer service and is reserved")
	}

	clientURL := envString("PUBLIC_BASE_URL_CLIENT", "http://151.115.98.31:"+clientPort)
	launcherURL := envString("PUBLIC_BASE_URL_LAUNCHER", "http://151.115.98.31:"+launcherPort)

	if err := validatePublicURL(clientURL); err != nil {
		return nil, fmt.Errorf("PUBLIC_BASE_URL_CLIENT: %w", err)
	}
	if err := validatePublicURL(launcherURL); err != nil {
		return nil, fmt.Errorf("PUBLIC_BASE_URL_LAUNCHER: %w", err)
	}

	return []instance{
		{name: "client", listen: ":" + clientPort, publicURL: strings.TrimRight(clientURL, "/")},
		{name: "launcher", listen: ":" + launcherPort, publicURL: strings.TrimRight(launcherURL, "/")},
	}, nil
}

func envPort(name, fallback string) (string, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		value = fallback
	}
	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > 65535 {
		return "", fmt.Errorf("%s must be a TCP port between 1 and 65535", name)
	}
	return strconv.Itoa(port), nil
}

func envString(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func validatePublicURL(value string) error {
	if !strings.HasPrefix(value, "https://") && !strings.HasPrefix(value, "http://") {
		return fmt.Errorf("URL must start with http:// or https://")
	}
	if strings.ContainsAny(value, " \t\r\n") {
		return fmt.Errorf("URL contains whitespace")
	}
	return nil
}

func logLevel() slog.Level {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("NEBULA_LOG")), "debug") {
		return slog.LevelDebug
	}
	return slog.LevelInfo
}
