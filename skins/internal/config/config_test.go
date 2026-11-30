package config

import (
	"net/url"
	"strings"
	"testing"
)

// setEnv sets one variable and clears the rest this package reads, so a test
// does not inherit the machine's environment.
func setEnv(t *testing.T, values map[string]string) {
	t.Helper()
	for _, name := range []string{
		EnvListen, EnvPublicBaseURL, EnvSiteURL, EnvDSN, EnvStorageDir, EnvLogDebug,
		EnvShutdownTimeout, EnvDBMaxOpen, EnvDBMaxIdle, EnvDBConnLifetime,
		EnvAllowNonLoopback, EnvAllowPlainHTTP, EnvMigrate, EnvTrustedProxies,
	} {
		t.Setenv(name, "")
	}
	for name, value := range values {
		t.Setenv(name, value)
	}
}

const goodDSN = "nebula:secret@tcp(127.0.0.1:3306)/nebula_skins?parseTime=true"

func TestFromEnvRefusesAMissingDatabase(t *testing.T) {
	setEnv(t, nil)
	if _, err := FromEnv("test"); err == nil || !strings.Contains(err.Error(), EnvDSN) {
		t.Fatalf("FromEnv = %v, want a refusal naming %s", err, EnvDSN)
	}
}

func TestFromEnvAcceptsTheDefaults(t *testing.T) {
	setEnv(t, map[string]string{EnvDSN: goodDSN})
	cfg, err := FromEnv("1.2.3")
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	if cfg.Listen != DefaultListen || cfg.PublicBaseURL != DefaultPublicBaseURL {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.Version != "1.2.3" || !cfg.Migrate || cfg.Debug {
		t.Fatalf("unexpected flags: %+v", cfg)
	}
	// The proxy on the same machine is trusted by default, and nothing else
	// is.
	if len(cfg.TrustedProxies) != 2 {
		t.Fatalf("TrustedProxies = %v, want the loopback pair", cfg.TrustedProxies)
	}
	if cfg.TrustedProxies[0].String() != "127.0.0.0/8" || cfg.TrustedProxies[1].String() != "::1/128" {
		t.Fatalf("TrustedProxies = %v", cfg.TrustedProxies)
	}
	if !strings.Contains(cfg.Describe(), "trustedProxies=127.0.0.0/8,::1/128") {
		t.Fatalf("Describe does not name the proxies: %s", cfg.Describe())
	}
}

// TestFromEnvReadsTheTrustedProxies is the list a deployment names for its
// own reverse proxy: a CIDR, a single address, and "none" for no proxy at all.
func TestFromEnvReadsTheTrustedProxies(t *testing.T) {
	setEnv(t, map[string]string{EnvDSN: goodDSN, EnvTrustedProxies: "10.1.2.0/24, 192.0.2.7,::1"})
	cfg, err := FromEnv("test")
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	want := []string{"10.1.2.0/24", "192.0.2.7/32", "::1/128"}
	if len(cfg.TrustedProxies) != len(want) {
		t.Fatalf("TrustedProxies = %v, want %v", cfg.TrustedProxies, want)
	}
	for i, prefix := range cfg.TrustedProxies {
		if prefix.String() != want[i] {
			t.Fatalf("TrustedProxies[%d] = %s, want %s", i, prefix, want[i])
		}
	}

	setEnv(t, map[string]string{EnvDSN: goodDSN, EnvTrustedProxies: "none"})
	cfg, err = FromEnv("test")
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	if len(cfg.TrustedProxies) != 0 {
		t.Fatalf("TrustedProxies = %v, want none", cfg.TrustedProxies)
	}
	if !strings.Contains(cfg.Describe(), "trustedProxies=none") {
		t.Fatalf("Describe does not say none: %s", cfg.Describe())
	}
}

// TestFromEnvRefusesABadProxyList is §9.8: a list that is not addresses is a
// refusal, and a list that trusts everything is the very hole the list closes.
func TestFromEnvRefusesABadProxyList(t *testing.T) {
	for _, value := range []string{
		"not-a-cidr",
		"10.0.0.0/24, not-an-address",
		"0.0.0.0/0",
		"::/0",
	} {
		setEnv(t, map[string]string{EnvDSN: goodDSN, EnvTrustedProxies: value})
		if _, err := FromEnv("test"); err == nil {
			t.Fatalf("TrustedProxies %q must be refused", value)
		}
	}
}

// TestFromEnvWritesAMappedRangeInFourBytes is §9.8: a proxy list written as
// ::ffff:10.0.0.0/104 is the 10.0.0.0/8 it means, and the range that would be
// every IPv4 address is refused rather than trusted whole.
func TestFromEnvWritesAMappedRangeInFourBytes(t *testing.T) {
	setEnv(t, map[string]string{EnvDSN: goodDSN, EnvTrustedProxies: "::ffff:10.0.0.0/104"})
	cfg, err := FromEnv("test")
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	if len(cfg.TrustedProxies) != 1 || cfg.TrustedProxies[0].String() != "10.0.0.0/8" {
		t.Fatalf("TrustedProxies = %v, want 10.0.0.0/8", cfg.TrustedProxies)
	}

	for _, value := range []string{"::ffff:0:0/96", "::ffff:0:0/95"} {
		setEnv(t, map[string]string{EnvDSN: goodDSN, EnvTrustedProxies: value})
		if _, err := FromEnv("test"); err == nil {
			t.Fatalf("TrustedProxies %q must be refused", value)
		}
	}
}

func TestFromEnvRefusesANonLoopbackListener(t *testing.T) {
	setEnv(t, map[string]string{EnvDSN: goodDSN, EnvListen: "0.0.0.0:39083"})
	if _, err := FromEnv("test"); err == nil {
		t.Fatal("a public listen address must be refused without SKINS_ALLOW_NON_LOOPBACK")
	}
	setEnv(t, map[string]string{EnvDSN: goodDSN, EnvListen: "0.0.0.0:39083", EnvAllowNonLoopback: "1"})
	if _, err := FromEnv("test"); err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
}

func TestFromEnvRefusesPlainHTTP(t *testing.T) {
	setEnv(t, map[string]string{EnvDSN: goodDSN, EnvPublicBaseURL: "http://skins.example.test"})
	if _, err := FromEnv("test"); err == nil {
		t.Fatal("an http public address must be refused without SKINS_ALLOW_PLAIN_HTTP")
	}
	setEnv(t, map[string]string{
		EnvDSN: goodDSN, EnvPublicBaseURL: "http://skins.example.test", EnvAllowPlainHTTP: "1",
	})
	if _, err := FromEnv("test"); err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
}

func TestFromEnvRefusesABadPool(t *testing.T) {
	setEnv(t, map[string]string{EnvDSN: goodDSN, EnvDBMaxOpen: "2", EnvDBMaxIdle: "5"})
	if _, err := FromEnv("test"); err == nil {
		t.Fatal("more idle connections than open ones must be refused")
	}
	setEnv(t, map[string]string{EnvDSN: goodDSN, EnvListen: "127.0.0.1"})
	if _, err := FromEnv("test"); err == nil {
		t.Fatal("a listen address without a port must be refused")
	}
}

// TestDescribeAndRedactedDSNHideThePassword is the rule of docs/AUTH.md and
// CONTRACT-SKINS.md §9: a password never reaches a log.
func TestDescribeAndRedactedDSNHideThePassword(t *testing.T) {
	setEnv(t, map[string]string{EnvDSN: goodDSN})
	cfg, err := FromEnv("test")
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	for name, text := range map[string]string{
		"RedactedDSN": cfg.RedactedDSN(),
		"Describe":    cfg.Describe(),
	} {
		if strings.Contains(text, "secret") {
			t.Fatalf("%s leaks the password: %q", name, text)
		}
		if !strings.Contains(text, "***") && name == "RedactedDSN" {
			t.Fatalf("%s does not mark the password: %q", name, text)
		}
	}
	if !strings.Contains(cfg.RedactedDSN(), "nebula_skins") {
		t.Fatalf("the redacted DSN lost the database name: %q", cfg.RedactedDSN())
	}
}

// TestTheAddressesAreTheOnesTheProductAlreadyHas pins the placement: the API
// is a prefix on the distribution server's own address, and the page a player
// confirms a linking code on is the website's. Neither is a new host, and no
// DNS record is added for this service.
func TestTheAddressesAreTheOnesTheProductAlreadyHas(t *testing.T) {
	setEnv(t, map[string]string{EnvDSN: goodDSN})
	cfg, err := FromEnv("test")
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	api, err := url.Parse(cfg.PublicBaseURL)
	if err != nil {
		t.Fatalf("%s: %v", EnvPublicBaseURL, err)
	}
	if api.Scheme != "https" || api.Host != "installer.nebula.xyz.ci:39079" || api.Path != "/api/skins" {
		t.Fatalf("%s = %q, want the distribution server's address plus the API prefix",
			EnvPublicBaseURL, cfg.PublicBaseURL)
	}
	site, err := url.Parse(cfg.SiteURL)
	if err != nil || site.Scheme != "https" || site.Host != "nebula.xyz.ci" || site.Path != "" {
		t.Fatalf("%s = %q, want the website", EnvSiteURL, cfg.SiteURL)
	}

	// A base a route cannot be appended to is refused at startup, because
	// /link, /v1/me and /v1/users/{uuid}/skin.png are built from it. A
	// trailing slash is not one of these: it is removed when the value is
	// read, so the base it becomes is the same one.
	for _, bad := range []string{
		"https://installer.nebula.xyz.ci:39079/api//skins",
		"https://installer.nebula.xyz.ci:39079/api/../skins",
	} {
		setEnv(t, map[string]string{EnvDSN: goodDSN, EnvPublicBaseURL: bad})
		if _, err := FromEnv("test"); err == nil {
			t.Fatalf("%q must be refused: a route is appended to it", bad)
		}
	}

	// The linking page is the website's own /link, so the site address is a
	// host without a path and without a query.
	for _, bad := range []string{
		"nebula.xyz.ci",
		"https://nebula.xyz.ci/link",
		"https://nebula.xyz.ci?code=x",
	} {
		setEnv(t, map[string]string{EnvDSN: goodDSN, EnvSiteURL: bad})
		if _, err := FromEnv("test"); err == nil {
			t.Fatalf("%q must be refused as %s", bad, EnvSiteURL)
		}
	}
	setEnv(t, map[string]string{EnvDSN: goodDSN, EnvSiteURL: "http://nebula.xyz.ci", EnvAllowPlainHTTP: "1"})
	if _, err := FromEnv("test"); err != nil {
		t.Fatalf("a plain http site address is allowed for local development: %v", err)
	}
}

// TestTheListenPortIsTheOneAfterTheWebsite pins the port the API binds. The
// distribution server's website listener takes 39082 on the same machine, so a
// service that bound it would refuse to start there; 39083 is the next loopback
// port, and 39079 stays the only public one.
func TestTheListenPortIsTheOneAfterTheWebsite(t *testing.T) {
	if got, want := DefaultListen, "127.0.0.1:39083"; got != want {
		t.Fatalf("DefaultListen = %q, want %q: 39082 is the website's", got, want)
	}
}
