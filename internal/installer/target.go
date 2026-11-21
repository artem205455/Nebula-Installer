package installer

import (
	"fmt"
	"os"
	"strings"

	"github.com/nebula-client/installer/internal/paths"
)

// TargetReport is what the settings screen shows before an installation starts:
// the resolved folder, whether it is usable, and what is already there.
type TargetReport struct {
	// Path is the cleaned, absolute folder the installer would use.
	Path string `json:"path"`
	// Existed is true when the folder was already there before the check, as
	// opposed to being created by it.
	Existed bool `json:"existed"`
	// Writable is true when a probe file could be written, which is the only
	// honest way to promise the user that the installation can proceed.
	Writable bool `json:"writable"`
	// Installed describes an existing Nebula installation in that folder, if
	// there is one, so the UI can say "updating" instead of "installing".
	Installed *Marker `json:"installed"`
}

// CheckTarget resolves and probes an install folder without downloading
// anything: it rejects a path that cannot be a folder, creates the folder when
// it is missing (the installer is expected to do that), proves it is writable,
// and reports an existing installation.
//
// Errors are wrapped with ErrTarget so the UI shows the same message it would
// show if Run refused the path later, and nothing is downloaded first.
func CheckTarget(dir string) (*TargetReport, error) {
	raw := strings.TrimSpace(dir)
	if raw == "" {
		raw = paths.DefaultInstallDir()
	}
	resolved, err := paths.NormalizeUserPath(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTarget, err)
	}
	if isVolumeRoot(resolved) {
		return nil, fmt.Errorf("%w: choose a folder inside a drive, not the drive root", ErrTarget)
	}

	report := &TargetReport{Path: resolved}
	if st, statErr := os.Stat(resolved); statErr == nil {
		if !st.IsDir() {
			return nil, fmt.Errorf("%w: %s is a file, not a folder", ErrTarget, resolved)
		}
		report.Existed = true
	}
	if err := paths.EnsureDir(resolved); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrTarget, resolved, err)
	}
	report.Writable = true

	// A corrupt record is not a reason to block the screen: Run reports it when
	// it actually installs.
	if marker, markerErr := ReadMarker(resolved); markerErr == nil {
		report.Installed = marker
	}
	return report, nil
}
