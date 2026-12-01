// Command nebula-skins is Nebula Skins' API: one Go process behind the
// reverse proxy, MySQL for the identities and the tokens, and the PNG files on
// disk. It is a separate process from nebula-server, and it never touches the
// installer's ports or routes.
//
//	SKINS_DSN='nebula:…@tcp(127.0.0.1:3306)/nebula_skins?parseTime=true' \
//	  ./nebula-skins
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/nebula-client/installer/skins/internal/config"
	"github.com/nebula-client/installer/skins/internal/health"
	"github.com/nebula-client/installer/skins/internal/httpapi"
	"github.com/nebula-client/installer/skins/internal/licence"
	"github.com/nebula-client/installer/skins/internal/logx"
	"github.com/nebula-client/installer/skins/internal/siteauth"
	"github.com/nebula-client/installer/skins/internal/storage"
	"github.com/nebula-client/installer/skins/internal/store"
)

// version is the build version, reported by /healthz. It is overridden with
// -ldflags "-X main.version=<tag>".
var version = "0.1.0"

func main() {
	listen := flag.String("listen", "", "distribution address, overrides SKINS_LISTEN")
	printConfig := flag.Bool("print-config", false, "print the resolved configuration without secrets")
	healthURL := flag.String("healthcheck", "", "probe a running service's /healthz and exit")
	flag.Parse()

	if strings.TrimSpace(*healthURL) != "" {
		os.Exit(probe(*healthURL))
	}

	cfg, err := config.FromEnv(version)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nebula-skins: %v\n", err)
		os.Exit(2)
	}
	if strings.TrimSpace(*listen) != "" {
		cfg.Listen = strings.TrimSpace(*listen)
		if err := cfg.Validate(); err != nil {
			fmt.Fprintf(os.Stderr, "nebula-skins: %v\n", err)
			os.Exit(2)
		}
	}
	if *printConfig {
		fmt.Print(cfg.Describe())
		return
	}

	logger := logx.New(cfg.Debug)
	logger.Info("nebula-skins starting", "version", cfg.Version, "listen", cfg.Listen,
		"publicBaseURL", cfg.PublicBaseURL, "storageDir", cfg.StorageDir, "dsn", cfg.RedactedDSN())

	// The site's own backend proves its session and signs one assertion for
	// it (internal/siteauth, docs/CONTRACT-SKINS.md §2.2). A deployment
	// without the shared secret refuses every confirmation with
	// site_auth_unavailable instead of believing a session it cannot verify.
	verifier := siteauth.NewVerifier(cfg.SiteSecret, nil)
	if !verifier.Configured() {
		logger.Warn("SKINS_SITE_SECRET is not set: POST /v1/link/confirm answers site_auth_unavailable")
	}
	var site siteauth.Provider = verifier

	// The Nebula licence's ticket (internal/licence). A key that cannot be
	// read stops the service: a deployment that pasted half a key must not
	// run and issue tickets nobody can verify.
	signer, signErr := licence.NewSigner(cfg.LicenceKey, nil)
	if signErr != nil {
		logger.Error("cannot use the licence key", "error", signErr)
		os.Exit(2)
	}
	if !signer.Configured() {
		logger.Warn("SKINS_LICENCE_KEY is not set: no launch ticket is issued")
	} else {
		logger.Info("licence tickets are signed with this public key", "publicKey", signer.PublicKey())
	}

	skins, err := storage.Prepare(cfg.StorageDir)
	if err != nil {
		logger.Error("cannot use the skin directory", "error", err)
		os.Exit(2)
	}

	startCtx, cancelStart := context.WithTimeout(context.Background(), 30*time.Second)
	database, err := store.Open(startCtx, cfg)
	if err != nil {
		cancelStart()
		logger.Error("cannot reach the database", "error", err)
		os.Exit(2)
	}
	if cfg.Migrate {
		if err := store.Migrate(startCtx, database); err != nil {
			cancelStart()
			_ = database.Close()
			logger.Error("cannot apply the schema migrations", "error", err)
			os.Exit(2)
		}
		logger.Info("schema migrations applied")
	}
	cancelStart()

	// The attempts that expired and the OAuth states that were never used are
	// pruned on a timer, so the tables of §3 do not grow without a bound.
	pruneCtx, stopPrune := context.WithCancel(context.Background())
	defer stopPrune()
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-pruneCtx.Done():
				return
			case <-ticker.C:
				if err := database.Prune(pruneCtx); err != nil {
					logger.Warn("cannot prune the expired rows", "error", err)
				}
			}
		}
	}()

	checks := health.Checker{
		Version: cfg.Version,
		PingDB:  func(ctx context.Context) error { return database.Ping(ctx) },
		CheckStorage: func(context.Context) error {
			return skins.Check()
		},
	}
	server := &http.Server{
		Addr: cfg.Listen,
		Handler: httpapi.New(httpapi.Config{
			Checks:         checks,
			Store:          database,
			Files:          skins,
			Site:           site,
			Logger:         logger,
			PublicBaseURL:  cfg.PublicBaseURL,
			SiteURL:        cfg.SiteURL,
			TrustedProxies: cfg.TrustedProxies,
			Owners:         cfg.Owners,
			Licences:       signer,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errs := make(chan error, 1)
	go func() {
		logger.Info("nebula-skins listening", "addr", cfg.Listen)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errs <- fmt.Errorf("%s endpoint: %w", cfg.Listen, err)
		}
	}()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	select {
	case sig := <-signals:
		logger.Info("shutdown signal received", "signal", sig.String())
	case err := <-errs:
		logger.Error("the API stopped", "error", err)
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancelShutdown()
	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Warn("graceful shutdown incomplete", "error", err)
		_ = server.Close()
	}
	if err := database.Close(); err != nil {
		logger.Warn("closing the database", "error", err)
	}
	logger.Info("nebula-skins stopped")
}

// probe asks a running service whether it is healthy, for a container health
// check that has no curl.
func probe(url string) int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 5 * time.Second}
	code, err := httpapi.Probe(ctx, client, url)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nebula-skins: healthcheck failed: %v\n", err)
		return 1
	}
	if code != http.StatusOK {
		fmt.Fprintf(os.Stderr, "nebula-skins: healthcheck failed: HTTP %d\n", code)
		return 1
	}
	return 0
}
