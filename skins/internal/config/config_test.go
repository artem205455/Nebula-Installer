package config

import (
	"strings"
	"testing"
)

// setEnv sets one variable and clears the rest this package reads, so a test
// does not inherit the machine's environment.
func setEnv(t *testing.T, values map[string]string) {
	t.Helper()
	for _, name := range []string{
		EnvListen, EnvPublicBaseURL, EnvDSN, EnvStorageDir, EnvLogDebug,
		EnvShutdownTimeout, EnvDBMaxOpen, EnvDBMaxIdle, EnvDBConnLifetime,
		EnvAllowNonLoopback, EnvAllowPlainHTTP, EnvMigrate,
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
}

func TestFromEnvRefusesANonLoopbackListener(t *testing.T) {
	setEnv(t, map[string]string{EnvDSN: goodDSN, EnvListen: "0.0.0.0:39082"})
	if _, err := FromEnv("test"); err == nil {
		t.Fatal("a public listen address must be refused without SKINS_ALLOW_NON_LOOPBACK")
	}
	setEnv(t, map[string]string{EnvDSN: goodDSN, EnvListen: "0.0.0.0:39082", EnvAllowNonLoopback: "1"})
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
