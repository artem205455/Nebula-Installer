package releaseserve

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// Component is one release channel the server proxies: a repository, the tag
// that is kept up to date, and the manifest asset name for that component.
//
// The names are not invented here — they are what the release workflows publish
// and what the installer and the launcher ask for:
//
//	Nebula-Launcher @ launcher-stable : launcher-manifest.json, nebula-launcher-<v>.zip
//	Nebula-Client   @ client-stable   : client-manifest.json,  nebula-client-<v>.zip
type Component struct {
	// Name is the path segment: "launcher" or "client".
	Name string
	// Repo is "owner/name" on GitHub.
	Repo string
	// Tag is the stable release tag the server resolves on every cache miss.
	Tag string
	// ManifestName is the signed manifest asset served verbatim.
	ManifestName string
}

// Config is the server's configuration, read from the environment.
type Config struct {
	// Listen is the address to bind, e.g. ":8080".
	Listen string
	// PublicBaseURL is the HTTPS address clients use, e.g.
	// "https://nebula.example.com". It is used to check that a published
	// manifest points at this server, and appears in /healthz.
	PublicBaseURL string
	// Token is the GitHub PAT. It never leaves the server.
	Token string
	// APIBase is the GitHub API root, for GitHub Enterprise or tests.
	APIBase string

	Launcher Component
	Client   Component

	// AssetCacheTTL is how long a resolved asset id is reused. Release assets
	// are replaced in place (--clobber), so a short TTL is what makes a new
	// upload visible.
	AssetCacheTTL time.Duration
	// APITimeout bounds the JSON API calls. Asset streaming has no total
	// timeout; it is bound by the client's own request.
	APITimeout time.Duration
	// StrictManifestURL makes a manifest whose package URL does not start with
	// PublicBaseURL a hard error instead of a logged warning.
	StrictManifestURL bool
	// Version is reported by /healthz.
	Version string
}

// FromEnv reads the configuration. A missing token is not fatal: the server
// starts, /healthz says so, and every release request answers 503 with a clear
// message, which is easier to diagnose than a crash loop.
func FromEnv(version string) Config {
	return Config{
		Listen:        envString("LISTEN", ":8080"),
		PublicBaseURL: strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL")), "/"),
		Token:         strings.TrimSpace(os.Getenv("GITHUB_TOKEN")),
		APIBase:       strings.TrimRight(envString("GITHUB_API", "https://api.github.com"), "/"),
		Launcher: Component{
			Name:         "launcher",
			Repo:         envString("LAUNCHER_REPO", "artem205455/Nebula-Launcher"),
			Tag:          envString("LAUNCHER_TAG", "launcher-stable"),
			ManifestName: "launcher-manifest.json",
		},
		Client: Component{
			Name:         "client",
			Repo:         envString("CLIENT_REPO", "artem205455/Nebula-Client"),
			Tag:          envString("CLIENT_TAG", "client-stable"),
			ManifestName: "client-manifest.json",
		},
		AssetCacheTTL:     envDuration("ASSET_CACHE_TTL", 60*time.Second),
		APITimeout:        envDuration("GITHUB_TIMEOUT", 30*time.Second),
		StrictManifestURL: envBool("STRICT_MANIFEST_URL", false),
		Version:           version,
	}
}

// Component returns the component for a path segment.
func (c Config) Component(name string) (Component, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case c.Launcher.Name:
		return c.Launcher, true
	case c.Client.Name:
		return c.Client, true
	default:
		return Component{}, false
	}
}

// Valid reports whether the configuration can serve anything at all.
func (c Config) Valid() error {
	if strings.TrimSpace(c.Token) == "" {
		return newError(CodeNotConfigured,
			"GITHUB_TOKEN is not set, so the private release repositories cannot be read", nil)
	}
	for _, component := range []Component{c.Launcher, c.Client} {
		if !strings.Contains(component.Repo, "/") {
			return newError(CodeNotConfigured,
				"repository for "+component.Name+" must be owner/name, got "+strconv.Quote(component.Repo), nil)
		}
		if strings.TrimSpace(component.Tag) == "" {
			return newError(CodeNotConfigured, "release tag for "+component.Name+" is empty", nil)
		}
	}
	return nil
}

func envString(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

func envDuration(name string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	if d, err := time.ParseDuration(raw); err == nil && d > 0 {
		return d
	}
	if seconds, err := strconv.Atoi(raw); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	return fallback
}

func envBool(name string, fallback bool) bool {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	switch raw {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}
