// Package config holds the installer's build-time constants and the few
// defaults that are allowed to be overridden with -ldflags at build time.
package config

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	// ProductName is the user visible product name. The installer installs the
	// launcher; the launcher is what the player runs afterwards.
	ProductName = "Nebula"
	// ProductShortName is used where the full name is too long.
	ProductShortName = "Nebula"
	// Publisher is written next to the product in metadata.
	Publisher = "Nebula"
	// InstallerVersion is the version of the installer itself. It is compared
	// against manifest.required_installer before a release is installed.
	InstallerVersion = "1.0.0"
	// Channel is the release channel the installer tracks.
	Channel = "stable"

	// Component is the only component this installer installs. A manifest for
	// anything else is refused, so a client package can never be installed here.
	Component = "launcher"

	// DefaultEntrypoint is the launcher executable inside the package.
	DefaultEntrypoint = "Nebula.exe"
	// ShortcutName is the file name (without .lnk) of the desktop shortcut.
	ShortcutName = "Nebula"

	// MarkerDir holds installer owned metadata inside the install folder.
	MarkerDir = ".nebula"
	// MarkerFile is the installation record inside MarkerDir.
	MarkerFile = "install.json"
	// StagingDir is where a package is unpacked before it is committed.
	StagingDir = ".nebula-staging"

	// WindowWidth and WindowHeight are the fixed installer window size.
	WindowWidth  = 430
	WindowHeight = 520

	// MaxManifestBytes caps the size of a manifest response.
	MaxManifestBytes = 1 << 20
	// ManifestTimeout bounds the manifest request.
	ManifestTimeout = 30 * time.Second
	// DownloadTimeout bounds a whole package download.
	DownloadTimeout = 20 * time.Minute
	// DownloadRetries is how many extra attempts a transient failure gets.
	DownloadRetries = 3
	// RetryBaseDelay is doubled after every failed attempt.
	RetryBaseDelay = 700 * time.Millisecond
	// DownloadBuffer is the copy buffer used while streaming to disk.
	DownloadBuffer = 64 << 10
	// ProgressInterval throttles progress callbacks to the UI.
	ProgressInterval = 80 * time.Millisecond
	// TempPrefix prefixes every temporary directory the installer creates.
	TempPrefix = "nebula-install-"
	// TempMaxAge is how old an orphaned temp directory must be to be swept.
	TempMaxAge = 24 * time.Hour
)

var (
	// ManifestURL is the launcher's stable manifest, served by the Nebula
	// distribution server (cmd/nebula-server).
	//
	// The server proxies the private GitHub release repositories; nothing here
	// points at github.com, because a player cannot authenticate there. Release
	// builds override it from LAUNCHER_MANIFEST_URL so a shipped installer always
	// carries the URL it was published to:
	//
	//	-ldflags "-X github.com/nebula-client/installer/internal/config.ManifestURL=https://..."
	ManifestURL = "https://releases.nebula-client.net/launcher/stable/launcher-manifest.json"

	// DevMode relaxes production guards. It is only ever true in builds that
	// pass -X ...config.DevMode=true, never in a release build.
	DevMode = false
)

// UserAgent identifies the installer to the release host.
func UserAgent() string {
	return fmt.Sprintf("%s-Installer/%s (%s)", ProductShortName, InstallerVersion, Channel)
}

// PlainHTTPHosts lists the "host:port" values for which a plain http release URL
// is accepted.
//
// It is derived from ManifestURL, never from an environment variable and never
// from a manifest: a build published over https allows no plain http at all, and
// a build whose manifest URL is http allows it for that one host and nowhere
// else. A signed manifest that points at another http host is refused even
// though its signature is valid — that is the point of deriving the list here.
func PlainHTTPHosts() []string {
	u, err := url.Parse(strings.TrimSpace(ManifestURL))
	if err != nil || !strings.EqualFold(u.Scheme, "http") {
		return nil
	}
	host := strings.TrimSpace(u.Host)
	if host == "" {
		return nil
	}
	return []string{host}
}
