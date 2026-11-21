// Package config holds the installer's build-time constants and the few
// defaults that are allowed to be overridden with -ldflags at build time.
package config

import (
	"fmt"
	"time"
)

const (
	// ProductName is the user visible product name.
	ProductName = "Nebula Client"
	// ProductShortName is used where the full name is too long.
	ProductShortName = "Nebula"
	// Publisher is written next to the product in metadata.
	Publisher = "Nebula"
	// InstallerVersion is the version of the installer itself. It is compared
	// against manifest.required_installer before a release is installed.
	InstallerVersion = "1.0.0"
	// Channel is the release channel the installer tracks.
	Channel = "stable"

	// DefaultEntrypoint is used when a manifest does not declare one.
	DefaultEntrypoint = "Nebula.exe"
	// ShortcutName is the file name (without .lnk) of the desktop shortcut.
	ShortcutName = "Nebula Client"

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
	// ManifestURL is the public HTTPS location of the stable manifest.
	//
	// It defaults to the newest published GitHub release of this repository,
	// which is where .github/workflows/release.yml puts manifest.json unless a
	// separate releases repository is configured. A release build can point it
	// anywhere without touching the source:
	//
	//	-ldflags "-X github.com/nebula-client/installer/internal/config.ManifestURL=https://..."
	ManifestURL = "https://github.com/artem205455/Nebula-Installer/releases/latest/download/manifest.json"

	// DevMode relaxes production guards. It is only ever true in builds that
	// pass -X ...config.DevMode=true, never in a release build.
	DevMode = false
)

// UserAgent identifies the installer to the release host.
func UserAgent() string {
	return fmt.Sprintf("%s-Installer/%s (%s)", "Nebula", InstallerVersion, Channel)
}
