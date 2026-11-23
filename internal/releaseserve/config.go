package releaseserve

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Component is one release channel the server proxies: a repository, the tag
// that is kept up to date, and the asset names that may be requested from it.
//
// The names are not invented here — they are what the release workflows publish
// and what the installation chain asks for:
//
//	Nebula-Launcher  @ launcher-stable : launcher-manifest.json, nebula-launcher-<v>.zip
//	Nebula-Client    @ client-stable   : client-manifest.json,  nebula-client-<v>.zip
//	Nebula-Installer @ installer-stable: NebulaInstaller.exe,  NebulaInstaller.exe.sha256
//
// The installer has no signed manifest: it does not update itself, so the two
// files in its release are the whole component.
type Component struct {
	// Name is the path segment: "launcher", "client" or "installer".
	Name string
	// Repo is "owner/name" on GitHub.
	Repo string
	// Tag is the stable release tag the server resolves on every cache miss.
	Tag string
	// ManifestName is the signed manifest asset served verbatim. Empty for a
	// component that publishes no manifest.
	ManifestName string
	// StaticAssets are the exact asset names this component may serve besides
	// its manifest — a fixed list, so the proxy stays unable to read anything
	// else out of the private repositories.
	StaticAssets []string
}

// Config is the server's configuration, read from the environment.
type Config struct {
	// Listen is the address to bind, e.g. ":8080".
	Listen string
	// WebListen is the address the website is also served on, e.g. ":8081". It
	// may be empty: the same handler answers on Listen, so a single listener
	// serves both the site and the releases, and a reverse proxy decides which
	// domain maps where.
	WebListen string
	// PublicBaseURL is the origin releases are served from, e.g.
	// "https://installer.nebula.xyz.ci". Clients build their manifest URLs from
	// it, published manifests must point into it, and the website's download
	// button is generated from it — so an internal port can never leak into a
	// public link.
	PublicBaseURL string
	// SiteURL is the public origin of the website, e.g. "https://nebula.xyz.ci".
	SiteURL string
	// WebRoot serves the site from a directory instead of the embedded copy.
	// Empty means the embedded site, which is what a release build wants.
	WebRoot string
	// Token is the GitHub PAT. It never leaves the server.
	Token string
	// APIBase is the GitHub API root, for GitHub Enterprise or tests.
	APIBase string
	// ServeComponent restricts this instance to one component: "launcher",
	// "client" or "installer". Empty serves all of them, which is what a
	// single-listener deployment wants.
	ServeComponent string

	Launcher  Component
	Client    Component
	Installer Component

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

// Production addresses. They are defaults only: every deployment sets them in
// its environment file, and the release workflows bake the same values into the
// applications, so the two cannot drift silently.
const (
	DefaultPublicBaseURL = "https://installer.nebula.xyz.ci"
	DefaultSiteURL       = "https://nebula.xyz.ci"
)

// FromEnv reads the configuration. A missing token is not fatal: the server
// starts, /healthz says so, and every release request answers 503 with a clear
// message, which is easier to diagnose than a crash loop.
func FromEnv(version string) Config {
	return Config{
		Listen:        envString("LISTEN", ":8080"),
		WebListen:     envString("WEB_LISTEN", ""),
		PublicBaseURL: strings.TrimRight(envString("PUBLIC_BASE_URL", DefaultPublicBaseURL), "/"),
		SiteURL:       strings.TrimRight(envString("SITE_URL", DefaultSiteURL), "/"),
		WebRoot:       envString("WEB_ROOT", ""),
		Token:         strings.TrimSpace(os.Getenv("GITHUB_TOKEN")),
		APIBase:       strings.TrimRight(envString("GITHUB_API", "https://api.github.com"), "/"),
		// The empty default is deliberate: one process serves every component
		// unless an operator splits them across ports.
		ServeComponent: strings.ToLower(strings.TrimSpace(os.Getenv("SERVE_COMPONENT"))),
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
		Installer: Component{
			Name:         "installer",
			Repo:         envString("INSTALLER_REPO", "artem205455/Nebula-Installer"),
			Tag:          envString("INSTALLER_TAG", "installer-stable"),
			StaticAssets: []string{"NebulaInstaller.exe", "NebulaInstaller.exe.sha256"},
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
	case c.Installer.Name:
		return c.Installer, true
	default:
		return Component{}, false
	}
}

// InstallerURL is the public address of the Windows installer, built from
// PublicBaseURL so it can never contain an internal port or a different host.
func (c Config) InstallerURL() string {
	return c.PublicBaseURL + "/" + c.Installer.Name + "/stable/" + installerAsset
}

// installerAsset is the file the website links to.
const installerAsset = "NebulaInstaller.exe"

// Serves reports whether this instance answers for a component. An instance
// with no SERVE_COMPONENT answers for both; one with SERVE_COMPONENT answers for
// that component alone, and refuses the other before it reaches GitHub.
func (c Config) Serves(name string) bool {
	if strings.TrimSpace(c.ServeComponent) == "" {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(name), strings.TrimSpace(c.ServeComponent))
}

// components returns the components this instance answers for, in a stable order.
func (c Config) components() []Component {
	out := make([]Component, 0, 3)
	for _, component := range []Component{c.Launcher, c.Client, c.Installer} {
		if c.Serves(component.Name) {
			out = append(out, component)
		}
	}
	return out
}

// servedLabel describes the instance in /healthz and in the index.
func (c Config) servedLabel() string {
	if strings.TrimSpace(c.ServeComponent) == "" {
		return "all"
	}
	return strings.ToLower(strings.TrimSpace(c.ServeComponent))
}

// ValidateServeComponent refuses a SERVE_COMPONENT that names no component. It
// is separate from Valid because an instance with a typo there looks healthy and
// serves nothing, which is worth failing at startup for even when the token is
// missing and the rest of Valid is deliberately soft.
func (c Config) ValidateServeComponent() error {
	switch strings.ToLower(strings.TrimSpace(c.ServeComponent)) {
	case "", c.Launcher.Name, c.Client.Name, c.Installer.Name:
		return nil
	default:
		return newError(CodeNotConfigured, fmt.Sprintf(
			"SERVE_COMPONENT must be empty, %q, %q or %q, got %q",
			c.Launcher.Name, c.Client.Name, c.Installer.Name, c.ServeComponent), nil)
	}
}

// ValidateNames refuses an asset name that is not exactly the one the release
// workflows publish.
//
// This is the single place the expected names are written down: a stray character
// in one of them — an invisible one included — would break every request for that
// component, and it would look identical on screen. Checking it at startup turns
// that into a refusal to run rather than a release nobody can download.
func (c Config) ValidateNames() error {
	for _, component := range []Component{c.Launcher, c.Client, c.Installer} {
		if component.ManifestName != "" {
			if err := validateAssetName(component, component.ManifestName); err != nil {
				return err
			}
			if want := component.Name + "-manifest.json"; component.ManifestName != want {
				return newError(CodeNotConfigured, fmt.Sprintf(
					"the %s manifest asset name is %q; the release workflows publish %q",
					component.Name, component.ManifestName, want), nil)
			}
		}
		if len(component.StaticAssets) == 0 && component.ManifestName == "" {
			return newError(CodeNotConfigured,
				"the "+component.Name+" component has neither a manifest nor any asset", nil)
		}
		for _, name := range component.StaticAssets {
			if err := validateAssetName(component, name); err != nil {
				return err
			}
		}
	}
	return nil
}

// validateAssetName rejects a name that is not exactly what a release publishes.
func validateAssetName(component Component, name string) error {
	if cleaned, removed := canonicalName(name); len(removed) > 0 || cleaned != name {
		return newError(CodeNotConfigured, fmt.Sprintf(
			"the %s asset name %q contains characters that cannot be part of one (%s)",
			component.Name, name, describeRemoved(removed)), nil)
	}
	if !validAssetName(name) {
		return newError(CodeNotConfigured,
			"the "+component.Name+" asset name "+strconv.Quote(name)+" is not a valid asset name", nil)
	}
	return nil
}

// Valid reports whether the configuration can serve anything at all.
func (c Config) Valid() error {
	if strings.TrimSpace(c.Token) == "" {
		return newError(CodeNotConfigured,
			"GITHUB_TOKEN is not set, so the private release repositories cannot be read", nil)
	}
	if err := c.ValidateServeComponent(); err != nil {
		return err
	}
	if err := c.ValidateNames(); err != nil {
		return err
	}
	for _, component := range []Component{c.Launcher, c.Client, c.Installer} {
		if !strings.Contains(component.Repo, "/") {
			return newError(CodeNotConfigured,
				"repository for "+component.Name+" must be owner/name, got "+strconv.Quote(component.Repo), nil)
		}
		if strings.TrimSpace(component.Tag) == "" {
			return newError(CodeNotConfigured, "release tag for "+component.Name+" is empty", nil)
		}
	}
	if strings.TrimSpace(c.PublicBaseURL) == "" {
		return newError(CodeNotConfigured,
			"PUBLIC_BASE_URL is not set, so clients would be given relative addresses", nil)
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
