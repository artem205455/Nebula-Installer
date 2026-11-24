// Package config reads Nebula Skins' configuration from the environment and
// refuses one that cannot be run safely.
//
// Every value has a production default except the database DSN, because a
// password belongs in the service account's environment file and nowhere else.
// Nothing here writes a secret: Describe and RedactedDSN are what an operator
// reads, and both hide the password.
package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Environment variables this package reads.
const (
	EnvListen           = "SKINS_LISTEN"
	EnvPublicBaseURL    = "SKINS_PUBLIC_BASE_URL"
	EnvDSN              = "SKINS_DSN"
	EnvStorageDir       = "SKINS_STORAGE_DIR"
	EnvLogDebug         = "SKINS_LOG_DEBUG"
	EnvShutdownTimeout  = "SKINS_SHUTDOWN_TIMEOUT"
	EnvDBMaxOpen        = "SKINS_DB_MAX_OPEN"
	EnvDBMaxIdle        = "SKINS_DB_MAX_IDLE"
	EnvDBConnLifetime   = "SKINS_DB_CONN_LIFETIME"
	EnvAllowNonLoopback = "SKINS_ALLOW_NON_LOOPBACK"
	EnvAllowPlainHTTP   = "SKINS_ALLOW_PLAIN_HTTP"
	EnvMigrate          = "SKINS_MIGRATE"
)

// Defaults, which are the production values of docs/CONTRACT-SKINS.md §5.
const (
	DefaultListen            = "127.0.0.1:39082"
	DefaultPublicBaseURL     = "https://skins.nebula.xyz.ci"
	DefaultStorageDir        = "/var/lib/nebula-skins"
	DefaultShutdownTimeout   = 25 * time.Second
	DefaultDBMaxOpen         = 10
	DefaultDBMaxIdle         = 5
	DefaultDBConnMaxLifetime = 30 * time.Minute
)

// Config is one resolved configuration.
type Config struct {
	// Listen is the TCP address the API binds, loopback by default.
	Listen string
	// PublicBaseURL is the address clients and the site use.
	PublicBaseURL string
	// DSN is the MySQL DSN. It is never printed.
	DSN string
	// StorageDir holds the skin files.
	StorageDir string
	// Debug raises the log level.
	Debug bool
	// AllowNonLoopback permits a listen address other than the loopback, for a
	// container that is reached only through a proxy on the same network.
	AllowNonLoopback bool
	// AllowPlainHTTP permits an http public address, for local development
	// only: a token is never published over plain http.
	AllowPlainHTTP bool
	// Migrate applies the schema migrations at startup.
	Migrate bool
	// ShutdownTimeout bounds a graceful stop.
	ShutdownTimeout time.Duration
	// DBMaxOpen, DBMaxIdle and DBConnMaxLifetime tune the pool.
	DBMaxOpen         int
	DBMaxIdle         int
	DBConnMaxLifetime time.Duration
	// Version is the build version, reported by /healthz.
	Version string
}

// FromEnv resolves the configuration and validates it.
func FromEnv(version string) (Config, error) {
	c := Config{
		Listen:            stringEnv(EnvListen, DefaultListen),
		PublicBaseURL:     strings.TrimRight(stringEnv(EnvPublicBaseURL, DefaultPublicBaseURL), "/"),
		DSN:               strings.TrimSpace(os.Getenv(EnvDSN)),
		StorageDir:        stringEnv(EnvStorageDir, DefaultStorageDir),
		Debug:             boolEnv(EnvLogDebug, false),
		AllowNonLoopback:  boolEnv(EnvAllowNonLoopback, false),
		AllowPlainHTTP:    boolEnv(EnvAllowPlainHTTP, false),
		Migrate:           boolEnv(EnvMigrate, true),
		ShutdownTimeout:   durationEnv(EnvShutdownTimeout, DefaultShutdownTimeout),
		DBMaxOpen:         intEnv(EnvDBMaxOpen, DefaultDBMaxOpen),
		DBMaxIdle:         intEnv(EnvDBMaxIdle, DefaultDBMaxIdle),
		DBConnMaxLifetime: durationEnv(EnvDBConnLifetime, DefaultDBConnMaxLifetime),
		Version:           version,
	}
	if err := c.Validate(); err != nil {
		return c, err
	}
	return c, nil
}

// Validate refuses a configuration that would be unsafe or unusable.
func (c Config) Validate() error {
	if strings.TrimSpace(c.DSN) == "" {
		return fmt.Errorf("%s is not set: the database is required (see skins/.env.example)", EnvDSN)
	}
	if !strings.Contains(c.DSN, "@") || !strings.Contains(c.DSN, "/") {
		return fmt.Errorf("%s is not a MySQL DSN (user:password@tcp(host:port)/database)", EnvDSN)
	}

	host, port, err := net.SplitHostPort(c.Listen)
	if err != nil {
		return fmt.Errorf("%s must be host:port: %w", EnvListen, err)
	}
	if number, convErr := strconv.Atoi(port); convErr != nil || number < 1 || number > 65535 {
		return fmt.Errorf("%s has no usable port: %q", EnvListen, port)
	}
	if !c.AllowNonLoopback && !isLoopback(host) {
		return fmt.Errorf("%s is %q: the API listens on the loopback and a reverse proxy publishes it "+
			"(set %s=1 only for a container reached by its own proxy)", EnvListen, host, EnvAllowNonLoopback)
	}

	parsed, err := url.Parse(c.PublicBaseURL)
	if err != nil || parsed.Host == "" {
		return fmt.Errorf("%s is not a URL: %q", EnvPublicBaseURL, c.PublicBaseURL)
	}
	if !c.AllowPlainHTTP && !strings.EqualFold(parsed.Scheme, "https") {
		return fmt.Errorf("%s must be https: no token is sent over plain http "+
			"(set %s=1 only for local development)", EnvPublicBaseURL, EnvAllowPlainHTTP)
	}

	if strings.TrimSpace(c.StorageDir) == "" {
		return fmt.Errorf("%s is empty: the skin files need a directory", EnvStorageDir)
	}
	if c.ShutdownTimeout <= 0 {
		return fmt.Errorf("%s must be positive", EnvShutdownTimeout)
	}
	if c.DBMaxOpen < 1 {
		return fmt.Errorf("%s must be at least 1", EnvDBMaxOpen)
	}
	if c.DBMaxIdle < 0 || c.DBMaxIdle > c.DBMaxOpen {
		return fmt.Errorf("%s must be between 0 and %s (%d)", EnvDBMaxIdle, EnvDBMaxOpen, c.DBMaxOpen)
	}
	if c.DBConnMaxLifetime <= 0 {
		return fmt.Errorf("%s must be positive", EnvDBConnLifetime)
	}
	return nil
}

// Describe renders the configuration for an operator, without the password.
func (c Config) Describe() string {
	lines := []string{
		"listen=" + c.Listen,
		"publicBaseURL=" + c.PublicBaseURL,
		"storageDir=" + c.StorageDir,
		"dsn=" + c.RedactedDSN(),
		"migrate=" + strconv.FormatBool(c.Migrate),
		"debug=" + strconv.FormatBool(c.Debug),
		"shutdownTimeout=" + c.ShutdownTimeout.String(),
		"dbMaxOpen=" + strconv.Itoa(c.DBMaxOpen),
		"dbMaxIdle=" + strconv.Itoa(c.DBMaxIdle),
		"dbConnMaxLifetime=" + c.DBConnMaxLifetime.String(),
		"version=" + c.Version,
	}
	return strings.Join(lines, "\n") + "\n"
}

// RedactedDSN is the DSN with the password replaced, for a log or a report.
func (c Config) RedactedDSN() string {
	dsn := strings.TrimSpace(c.DSN)
	if dsn == "" {
		return "missing"
	}
	at := strings.LastIndex(dsn, "@")
	if at < 0 {
		return "malformed"
	}
	credentials := dsn[:at]
	if colon := strings.Index(credentials, ":"); colon >= 0 {
		credentials = credentials[:colon] + ":***"
	}
	return credentials + dsn[at:]
}

// isLoopback reports whether a listen host never leaves the machine.
func isLoopback(host string) bool {
	host = strings.TrimSpace(strings.Trim(host, "[]"))
	if host == "" || strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func stringEnv(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func boolEnv(name string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func intEnv(name string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return value
}

func durationEnv(name string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	value, err := time.ParseDuration(raw)
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}
