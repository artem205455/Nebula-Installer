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
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Environment variables this package reads.
const (
	EnvListen           = "SKINS_LISTEN"
	EnvPublicBaseURL    = "SKINS_PUBLIC_BASE_URL"
	EnvSiteURL          = "SKINS_SITE_URL"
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
	EnvTrustedProxies   = "SKINS_TRUSTED_PROXIES"
	EnvOwnerUUID        = "SKINS_OWNER_NEBULA_UUID"
	EnvSiteSecret       = "SKINS_SITE_SECRET"
	EnvLicenceKey       = "SKINS_LICENCE_KEY"
)

// Defaults, which are the production values of docs/CONTRACT-SKINS.md §5.
//
// DefaultPublicBaseURL is the API's address as clients use it: the distribution
// server's own public address plus the prefix that server publishes the API
// under. The API therefore has no host, no port and no certificate of its own,
// and no DNS record is added for it.
const (
	// DefaultListen is the API's own loopback port. 39079 answers the
	// releases, 39080 and 39081 the two component instances and 39082 is the
	// website (WEB_LISTEN) of the same deployment, so the API takes the next
	// one: a service must not bind a port the website already binds.
	DefaultListen = "127.0.0.1:39083"
	// DefaultPublicBaseURL is the API's address on the product's main domain:
	// Nebula Account, the Dashboard and every cosmetics read answer there, and
	// the distribution host keeps only the releases. The address is the same
	// path on the same process, so no host, port or certificate is added for
	// this service.
	DefaultPublicBaseURL     = "https://nebula.xyz.ci/api/skins"
	DefaultStorageDir        = "/var/lib/nebula-skins"
	DefaultShutdownTimeout   = 25 * time.Second
	DefaultDBMaxOpen         = 10
	DefaultDBMaxIdle         = 5
	DefaultDBConnMaxLifetime = 30 * time.Minute
	// DefaultTrustedProxies is the reverse proxy on the same machine: the
	// API binds the loopback and a proxy sits next to it. Any other proxy is
	// named explicitly, and the address of a request that does not come from
	// one of these is never taken from a header.
	DefaultTrustedProxies = "127.0.0.0/8,::1/128"
)

// DefaultSiteURL is the website, which is where a player confirms a linking
// code. The API's address is not a page, so the URL a linking attempt answers
// with is built from this one and never from DefaultPublicBaseURL.
const DefaultSiteURL = "https://nebula.xyz.ci"

// Config is one resolved configuration.
type Config struct {
	// Listen is the TCP address the API binds, loopback by default.
	Listen string
	// PublicBaseURL is the address clients and the site use: the distribution
	// server's public address plus the prefix that server publishes the API
	// under, so the API is a path on an address the product already has.
	PublicBaseURL string
	// SiteURL is the website's own address. A player confirms a linking code
	// on that site, so the URL a linking attempt answers with is built from
	// this one: the API's address is not a page.
	SiteURL string
	// SiteSecret is the shared secret the website's own backend signs a
	// session assertion with (internal/siteauth). An empty value is a
	// deployment whose site does not sign one: every confirmation answers
	// site_auth_unavailable instead of being believed.
	SiteSecret string
	// LicenceKey is the Ed25519 private key that signs a launch ticket
	// (internal/licence), in base64: a 32-byte seed or the 64-byte key. An
	// empty value is a deployment that issues no ticket, so every launch is
	// refused; the key itself is never printed.
	LicenceKey string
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
	// TrustedProxies are the proxies whose forwarded address is believed
	// (docs/CONTRACT-SKINS.md §5). A request from any other address is
	// counted by that address, so a forged header cannot choose the window
	// it is rate limited in.
	TrustedProxies []netip.Prefix
	// Owners are the Nebula UUIDs of the cape catalog's owners. It is the only
	// source of the administrative role: no client sends one, and an instance
	// that names none accepts no administrative call at all.
	Owners []string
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
	trusted, err := prefixesEnv(EnvTrustedProxies, DefaultTrustedProxies)
	if err != nil {
		return Config{}, err
	}
	owners, err := ownersEnv(EnvOwnerUUID)
	if err != nil {
		return Config{}, err
	}
	c := Config{
		Listen:            stringEnv(EnvListen, DefaultListen),
		PublicBaseURL:     strings.TrimRight(stringEnv(EnvPublicBaseURL, DefaultPublicBaseURL), "/"),
		SiteURL:           strings.TrimRight(stringEnv(EnvSiteURL, DefaultSiteURL), "/"),
		SiteSecret:        strings.TrimSpace(os.Getenv(EnvSiteSecret)),
		LicenceKey:        strings.TrimSpace(os.Getenv(EnvLicenceKey)),
		DSN:               strings.TrimSpace(os.Getenv(EnvDSN)),
		StorageDir:        stringEnv(EnvStorageDir, DefaultStorageDir),
		Debug:             boolEnv(EnvLogDebug, false),
		AllowNonLoopback:  boolEnv(EnvAllowNonLoopback, false),
		AllowPlainHTTP:    boolEnv(EnvAllowPlainHTTP, false),
		TrustedProxies:    trusted,
		Owners:            owners,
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
		return fmt.Errorf("%s is not set: the database is required (see skins/skins.env.example)", EnvDSN)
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
	// The API is a path on the distribution server, not a host of its own, so
	// a base address with a stray path would compose addresses no client can
	// reach: /link, /v1/me and /v1/users/{uuid}/skin.png are appended to it.
	if path := strings.TrimSpace(parsed.Path); path != "" && !validBasePath(path) {
		return fmt.Errorf("%s must be a prefix a route can be appended to: %q", EnvPublicBaseURL, path)
	}

	site, err := url.Parse(c.SiteURL)
	if err != nil || site.Host == "" {
		return fmt.Errorf("%s is not a URL: %q", EnvSiteURL, c.SiteURL)
	}
	if !c.AllowPlainHTTP && !strings.EqualFold(site.Scheme, "https") {
		return fmt.Errorf("%s must be https: the linking page is where a player confirms a code", EnvSiteURL)
	}
	if path := strings.TrimSpace(site.Path); path != "" && path != "/" {
		return fmt.Errorf("%s is the website's own address without a path: the linking page is its /link", EnvSiteURL)
	}
	if site.RawQuery != "" || site.Fragment != "" {
		return fmt.Errorf("%s must carry no query and no fragment", EnvSiteURL)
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
		"siteURL=" + c.SiteURL,
		"siteSecret=" + describeSecret(c.SiteSecret),
		"licenceKey=" + describeSecret(c.LicenceKey),
		"trustedProxies=" + describePrefixes(c.TrustedProxies),
		"owners=" + strconv.Itoa(len(c.Owners)),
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

// describeSecret renders a secret as "configured (N bytes)" or "missing": an
// operator can see whether the site may sign a session, and the secret itself
// is never printed.
func describeSecret(secret string) string {
	trimmed := strings.TrimSpace(secret)
	if trimmed == "" {
		return "missing"
	}
	return "configured (" + strconv.Itoa(len(trimmed)) + " bytes)"
}

// uuidPattern is the 8-4-4-4-12 form a Nebula UUID is written in.
var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// ownersEnv reads the Nebula UUIDs of the cape catalog's owners.
//
// It is the only place the administrative role is decided: no client sends one,
// no request carries one, and an instance with an empty value accepts no
// administrative call. A value that is not a UUID is refused at startup, so a
// typo does not silently leave the catalog unmanageable.
func ownersEnv(name string) ([]string, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return nil, nil
	}
	owners := make([]string, 0, 2)
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" {
			continue
		}
		if !uuidPattern.MatchString(entry) {
			return nil, fmt.Errorf("%s holds %q, which is not a UUID", name, entry)
		}
		owners = append(owners, entry)
	}
	return owners, nil
}

// validBasePath reports whether a base URL's path is one a route can be
// appended to: absolute, without a parent step and without a doubled slash.
func validBasePath(path string) bool {
	if !strings.HasPrefix(path, "/") || strings.HasSuffix(path, "/") {
		return false
	}
	return !strings.Contains(path, "//") && !strings.Contains(path, "..")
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

// prefixesEnv reads a comma separated list of CIDRs or single addresses. The
// word "none" is an empty list, and an empty value is the default.
//
// No range may be trusted whole: a /0 proxy list would believe a header every
// client can write, which is the one thing this list exists to stop.
func prefixesEnv(name, fallback string) ([]netip.Prefix, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		raw = fallback
	}
	if raw == "none" {
		return nil, nil
	}
	prefixes := make([]netip.Prefix, 0, 2)
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			address, addressErr := netip.ParseAddr(entry)
			if addressErr != nil {
				return nil, fmt.Errorf("%s holds %q, which is not a CIDR or an address", name, entry)
			}
			prefix = netip.PrefixFrom(address, address.BitLen())
		}
		normalized, ok := fourBytePrefix(prefix)
		if !ok {
			return nil, fmt.Errorf("%s holds %q: a mapped IPv6 range must cover IPv4 only, "+
				"which /96 or narrower does", name, entry)
		}
		// The check is made after the range is written in four bytes: a
		// mapped ::ffff:0:0/96 is every IPv4 address, so it is the
		// 0.0.0.0/0 this list exists to refuse.
		if normalized.Bits() < 1 {
			return nil, fmt.Errorf("%s holds %q: no range may be a trusted proxy whole", name, entry)
		}
		prefixes = append(prefixes, normalized)
	}
	return prefixes, nil
}

// fourBytePrefix writes a range that names IPv4 addresses in the IPv6 form
// (::ffff:10.0.0.0/104) as the four-byte range it is, because the address of
// a request is always read in its four-byte form: a list written that way
// would otherwise match nothing and trust no proxy at all.
//
// A range that covers more than IPv4 can be written as is is not one of
// those, and is refused rather than quietly dropped.
func fourBytePrefix(prefix netip.Prefix) (netip.Prefix, bool) {
	if !prefix.Addr().Is4In6() {
		return prefix.Masked(), true
	}
	bits := prefix.Bits() - 96
	if bits < 0 {
		return netip.Prefix{}, false
	}
	return netip.PrefixFrom(prefix.Addr().Unmap(), bits).Masked(), true
}

// describePrefixes renders the trusted list for an operator, without secrets.
func describePrefixes(prefixes []netip.Prefix) string {
	if len(prefixes) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(prefixes))
	for _, prefix := range prefixes {
		parts = append(parts, prefix.String())
	}
	return strings.Join(parts, ",")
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
