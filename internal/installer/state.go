package installer

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nebula-client/installer/internal/config"
)

// Marker is the installation record written into <install dir>/.nebula.
// It lets the installer tell "not installed" from "installed, version X" and
// makes a reinstall an informed repair rather than a guess.
type Marker struct {
	Product          string    `json:"product"`
	Version          string    `json:"version"`
	Channel          string    `json:"channel"`
	SHA256           string    `json:"sha256"`
	Entrypoint       string    `json:"entrypoint"`
	InstalledAt      time.Time `json:"installedAt"`
	InstallerVersion string    `json:"installerVersion"`
	ManifestURL      string    `json:"manifestUrl"`
	Files            int       `json:"files"`
	Bytes            int64     `json:"bytes"`
}

// MarkerPath is the path of the installation record for an install folder.
func MarkerPath(installDir string) string {
	return filepath.Join(installDir, config.MarkerDir, config.MarkerFile)
}

// ReadMarker loads the installation record. A missing or unreadable record is
// reported as (nil, nil): the folder simply is not a Nebula installation as far
// as the installer is concerned.
func ReadMarker(installDir string) (*Marker, error) {
	data, err := os.ReadFile(MarkerPath(installDir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var m Marker
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("installation record is corrupt: %w", err)
	}
	if strings.TrimSpace(m.Version) == "" {
		return nil, errors.New("installation record has no version")
	}
	return &m, nil
}

// WriteMarker writes the record atomically so a power loss cannot leave a
// half-written file that makes the folder look broken.
func WriteMarker(installDir string, m Marker) error {
	dir := filepath.Join(installDir, config.MarkerDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := MarkerPath(installDir) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, MarkerPath(installDir)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// InstalledEntrypoint resolves the launcher executable recorded for installDir.
func InstalledEntrypoint(installDir string) (string, error) {
	m, err := ReadMarker(installDir)
	if err != nil {
		return "", err
	}
	name := config.DefaultEntrypoint
	if m != nil && strings.TrimSpace(m.Entrypoint) != "" {
		name = m.Entrypoint
	}
	exe := filepath.Join(installDir, name)
	if _, err := os.Stat(exe); err != nil {
		return "", fmt.Errorf("%s is not installed: %w", config.ProductName, err)
	}
	return exe, nil
}
