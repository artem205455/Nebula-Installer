package releaseserve

import (
	"fmt"
	"net/url"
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
//	Nebula-Installer @ installer-stable : NebulaInstaller.exe (+ checksum)
//	Nebula-Launcher  @ launcher-stable  : launcher-manifest.json, nebula-launcher-<v>.zip
//	Nebula-Client    @ client-stable    : client-manifest.json, nebula-client-<v>.zip
type Component struct {
	// Name is the path segment: "installer", "launcher" or "client".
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
	// "https://installer.nebula.xyz.ci". It is used to check that a published
	// manifest points at this server, appears in /healthz, and is what the route
	// list reports for the installer download.
	PublicBaseURL string
	// SiteURL is the public address of the website, e.g. "https://nebula.xyz.ci".
	// It is reported by /healthz and /api; the page itself is served by this
	// process, so the two names can share one deployment.
	SiteURL string
	// SkinsURL is the address of the Nebula Skins service this server
	// publishes under SkinsPrefix, e.g. "http://127.0.0.1:39083". It is the
	// service's own loopback listener: the service is not given a host, a port
	// or a certificate of its own, and an empty value means it is not placed
	// here — the prefix then answers 503 with a message that says so.
	SkinsURL string
	// Token is the GitHub PAT. It never leaves the server.
	Token string
	// APIBase is the GitHub API root, for GitHub Enterprise or tests.
	APIBase string
	// ServeComponent restricts this instance to one component: "launcher" or
	// "client". Empty serves both, which is what a single-container deployment
	// wants. Two instances of the same binary — one per port, one per component
	// — set it so neither port can ever hand out the other component's release.
	ServeComponent string

	Installer Component
	Launcher  Component
	Client    Component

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

// Production addresses. They are defaults only — every deployment can override
// them — but they are the values the installer, the launcher and the release
// workflows are built with, so having them here keeps a server started without
// an environment file from reporting an empty address.
const (
	DefaultPublicBaseURL = "https://installer.nebula.xyz.ci:39079"
	DefaultSiteURL       = "https://nebula.xyz.ci"

	// InstallerAsset and InstallerChecksum are the two files the installer's
	// release publishes. The server serves exactly these and nothing else from
	// that repository.
	InstallerAsset    = "NebulaInstaller.exe"
	InstallerChecksum = InstallerAsset + ".sha256"
)

// FromEnv reads the configuration. A missing token is not fatal: the server
// starts, /healthz says so, and every release request answers 503 with a clear
// message, which is easier to diagnose than a crash loop.
func FromEnv(version string) Config {
	return Config{
		Listen:        envString("LISTEN", ":8080"),
		PublicBaseURL: strings.TrimRight(envString("PUBLIC_BASE_URL", DefaultPublicBaseURL), "/"),
		SiteURL:       strings.TrimRight(envString("SITE_URL", DefaultSiteURL), "/"),
		SkinsURL:      strings.TrimRight(strings.TrimSpace(os.Getenv("SKINS_URL")), "/"),
		Token:         strings.TrimSpace(os.Getenv("GITHUB_TOKEN")),
		APIBase:       strings.TrimRight(envString("GITHUB_API", "https://api.github.com"), "/"),
		// The empty default is deliberate: one process serves both components
		// unless an operator splits them across ports.
		ServeComponent: strings.ToLower(strings.TrimSpace(os.Getenv("SERVE_COMPONENT"))),
		Installer: Component{
			Name: "installer",
			Repo: envString("INSTALLER_REPO", "artem205455/Nebula-Installer"),
			Tag:  envString("INSTALLER_TAG", "installer-stable"),
		},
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

// InstallerURL is the public address of the Windows installer. It is built from
// PublicBaseURL so the route list, the page link and the configuration can never
// disagree about the host or leak an internal port.
func (c Config) InstallerURL() string {
	return c.PublicBaseURL + "/" + c.Installer.Name + "/stable/" + InstallerAsset
}

// InstallerChecksumURL is the public address of the installer's checksum file.
func (c Config) InstallerChecksumURL() string {
	return c.PublicBaseURL + "/" + c.Installer.Name + "/stable/" + InstallerChecksum
}

// SkinsPublicURL is the address clients use for the Skins API: this server's
// own public address plus SkinsPrefix. The API therefore needs no host, no port
// and no certificate of its own — it is a path on the address this product
// already publishes.
func (c Config) SkinsPublicURL() string {
	return c.PublicBaseURL + SkinsPrefix
}

// hasSkins reports whether the Skins service is placed behind this server.
func (c Config) hasSkins() bool {
	return strings.TrimSpace(c.SkinsURL) != ""
}

// ValidateSkins refuses a SKINS_URL this server cannot proxy to.
//
// It is separate from Valid because an instance without the Skins service is a
// correct deployment: the prefix then answers 503 with a message that names the
// variable, which is easier to read than a connection error.
func (c Config) ValidateSkins() error {
	raw := strings.TrimSpace(c.SkinsURL)
	if raw == "" {
		return nil
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return newError(CodeSkinsNotConfigured,
			"SKINS_URL must be the service's address, e.g. http://127.0.0.1:39083, got "+strconv.Quote(raw), err)
	}
	if !strings.EqualFold(parsed.Scheme, "http") && !strings.EqualFold(parsed.Scheme, "https") {
		return newError(CodeSkinsNotConfigured,
			"SKINS_URL must be http or https, got "+strconv.Quote(parsed.Scheme), nil)
	}
	if path := strings.TrimSpace(parsed.Path); path != "" && path != "/" {
		return newError(CodeSkinsNotConfigured,
			"SKINS_URL is the service's own address without a path; the prefix "+SkinsPrefix+" is this server's", nil)
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return newError(CodeSkinsNotConfigured, "SKINS_URL must carry no query and no fragment", nil)
	}
	return nil
}

// Component returns the component for a path segment.
func (c Config) Component(name string) (Component, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case c.Installer.Name:
		return c.Installer, true
	case c.Launcher.Name:
		return c.Launcher, true
	case c.Client.Name:
		return c.Client, true
	default:
		return Component{}, false
	}
}

// Serves reports whether this instance answers for a component. An instance
// with no SERVE_COMPONENT answers for both; one with SERVE_COMPONENT answers for
// that component alone, and refuses the other before it reaches GitHub.
func (c Config) Serves(name string) bool {
	if strings.TrimSpace(c.ServeComponent) == "" {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(name), strings.TrimSpace(c.ServeComponent))
}

// components returns the components this instance answers for.
func (c Config) components() []Component {
	out := make([]Component, 0, 3)
	for _, component := range []Component{c.Installer, c.Launcher, c.Client} {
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
	case "", c.Installer.Name, c.Launcher.Name, c.Client.Name:
		return nil
	default:
		return newError(CodeNotConfigured, fmt.Sprintf(
			"SERVE_COMPONENT must be empty, %q, %q or %q, got %q",
			c.Installer.Name, c.Launcher.Name, c.Client.Name, c.ServeComponent), nil)
	}
}

// ValidateNames refuses a manifest asset name that is not exactly the one the
// release workflows publish.
//
// This is the single place the expected names are written down: a stray character
// in one of them — an invisible one included — would break every request for that
// component, and it would look identical on screen. Checking it at startup turns
// that into a refusal to run rather than a release nobody can download.
func (c Config) ValidateNames() error {
	// The installer release contains a binary and checksum, not a signed
	// component manifest. Its asset names are validated by allowedAsset.
	for _, component := range []Component{c.Launcher, c.Client} {
		name := component.ManifestName
		if cleaned, removed := canonicalName(name); len(removed) > 0 || cleaned != name {
			return newError(CodeNotConfigured, fmt.Sprintf(
				"the %s manifest asset name %q contains characters that cannot be part of one (%s)",
				component.Name, name, describeRemoved(removed)), nil)
		}
		if want := component.Name + "-manifest.json"; name != want {
			return newError(CodeNotConfigured, fmt.Sprintf(
				"the %s manifest asset name is %q; the release workflows publish %q",
				component.Name, name, want), nil)
		}
		if !validAssetName(name) {
			return newError(CodeNotConfigured,
				"the "+component.Name+" manifest asset name is not a valid asset name", nil)
		}
	}
	return nil
}

// Valid reports whether the configuration can serve anything at all.
func (c Config) Valid() error {
	if strings.TrimSpace(c.Token) == "" {
		return newError(CodeNotConfigured,
			"GITHUB_TOKEN is not set, so the three private release repositories cannot be read", nil)
	}
	if err := c.ValidateServeComponent(); err != nil {
		return err
	}
	if err := c.ValidateNames(); err != nil {
		return err
	}
	for _, component := range []Component{c.Installer, c.Launcher, c.Client} {
		if !strings.Contains(component.Repo, "/") {
			return newError(CodeNotConfigured,
				"repository for "+component.Name+" must be owner/name, got "+strconv.Quote(component.Repo), nil)
		}
		if strings.TrimSpace(component.Tag) == "" {
			return newError(CodeNotConfigured, "release tag for "+component.Name+" is empty", nil)
		}
	}
	if strings.TrimSpace(c.PublicBaseURL) == "" {
		// Without it a published manifest cannot be checked and the route list
		// would advertise a relative installer URL that leads nowhere.
		return newError(CodeNotConfigured,
			"PUBLIC_BASE_URL is empty, so clients would be given an address the server cannot vouch for", nil)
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
