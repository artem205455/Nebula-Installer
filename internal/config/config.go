// Package config holds the installer's build-time constants and the few
// defaults that are allowed to be overridden with -ldflags at build time.
package config

import (
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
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
	InstallerVersion = "1.1.0"
	// Channel is the release channel the installer tracks.
	Channel = "stable"

	// Component is the only component this installer installs. A manifest for
	// anything else is refused, so a client package can never be installed here.
	Component = "launcher"

	// DefaultEntrypoint is the launcher executable inside the package.
	DefaultEntrypoint = "Nebula.exe"
	// ShortcutName is the file name (without .lnk) of the desktop shortcut and
	// the name of the Start menu group folder.
	ShortcutName = "Nebula"

	// UninstallKey is the subkey written under the per-user Uninstall key, so
	// the installation appears in Windows' Apps & features.
	UninstallKey = "Nebula"
	// UninstallFlag makes the installer remove an installation instead of
	// installing one. Windows starts it from the Apps & features entry.
	UninstallFlag = "--uninstall"
	// InstallerInfoPath is the route the distribution server answers with the
	// published installer's version and addresses.
	InstallerInfoPath = "/installer/stable/installer-info.json"
	// LauncherFileName is the launcher package the release database publishes
	// and the installer downloads into the folder the user chose.
	LauncherFileName = "NebulaLauncher.zip"
	// FreeSpaceMargin is the room that must stay free beyond the package on
	// both the install folder and the temp folder before a download starts.
	FreeSpaceMargin int64 = 128 << 20

	// MarkerDir holds installer owned metadata inside the install folder.
	MarkerDir = ".nebula"
	// MarkerFile is the installation record inside MarkerDir.
	MarkerFile = "install.json"
	// StagingDir is where a package is unpacked before it is committed.
	StagingDir = ".nebula-staging"

	// WindowWidth and WindowHeight are the fixed installer window size.
	WindowWidth  = 780
	WindowHeight = 500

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
	ManifestURL = "https://installer.nebula.xyz.ci:39079/launcher/stable/launcher-manifest.json"

	// ReleaseIndexURL is the release database's file list, served by the Nebula
	// Web distribution server: every file published into releases/ with the
	// size and the SHA-256 the database holds. That digest is what the
	// installer verifies the downloaded launcher package against, so the
	// database is the source of truth for what a release is. A release build
	// may override it with
	//
	//	-ldflags "-X github.com/nebula-client/installer/internal/config.ReleaseIndexURL=https://..."
	ReleaseIndexURL = "https://nebula.moonblue.space/releases"

	// DevMode relaxes production guards. It is only ever true in builds that
	// pass -X ...config.DevMode=true, never in a release build.
	DevMode = false
)

// UserAgent identifies the installer to the release host.
func UserAgent() string {
	return fmt.Sprintf("%s-Installer/%s (%s)", ProductShortName, InstallerVersion, Channel)
}

// CleanURL removes the characters that cannot be part of a URL — whitespace and
// the invisible formatting ones — and returns them as "U+2060" style codepoints.
//
// The manifest URL reaches a release build through a repository variable and
// -ldflags. A zero-width character pasted along with it is invisible everywhere
// it is displayed, and it turns every request into a 404 for a file published
// under exactly the name it appears to be. Only these characters are removed;
// nothing else in the URL is touched, so a genuinely different URL stays
// different.
func CleanURL(raw string) (string, []string) {
	var b strings.Builder
	b.Grow(len(raw))
	var removed []string
	for _, r := range raw {
		if unicode.IsSpace(r) || invisibleRune(r) {
			removed = append(removed, fmt.Sprintf("U+%04X", r))
			continue
		}
		b.WriteRune(r)
	}
	return b.String(), removed
}

// invisibleRune reports whether r is a zero-width or formatting character that
// cannot be part of a URL or an asset name: word joiner, zero width space and
// joiners, the bidi marks and embeddings, the invisible operators, a BOM, the
// soft hyphen, and control characters.
func invisibleRune(r rune) bool {
	switch r {
	case '\u00AD', '\u180E', '\u200B', '\u200C', '\u200D', '\u200E', '\u200F',
		'\u202A', '\u202B', '\u202C', '\u202D', '\u202E',
		'\u2060', '\u2061', '\u2062', '\u2063', '\u2064', '\uFEFF':
		return true
	}
	return r < 0x20 || r == 0x7F
}

// InstallerInfoURL is where this build asks for the published installer's
// version. It is derived from ManifestURL — same scheme and host — so a build
// pointed at a mirror asks that mirror, and nothing has to be configured twice.
func InstallerInfoURL() string {
	cleaned, _ := CleanURL(ManifestURL)
	u, err := url.Parse(strings.TrimSpace(cleaned))
	if err != nil || u.Host == "" {
		return "https://installer.nebula.xyz.ci:39079" + InstallerInfoPath
	}
	return u.Scheme + "://" + u.Host + InstallerInfoPath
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
	cleaned, _ := CleanURL(ManifestURL)
	u, err := url.Parse(strings.TrimSpace(cleaned))
	if err != nil || !strings.EqualFold(u.Scheme, "http") {
		return nil
	}
	host := strings.TrimSpace(u.Host)
	if host == "" {
		return nil
	}
	return []string{host}
}
