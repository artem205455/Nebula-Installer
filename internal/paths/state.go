package paths

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// StateDir is the per-user folder holding what the installer remembers between
// runs. It is not the install folder: a player may install Nebula to a second
// drive and the installer still has to find it next time.
func StateDir() string {
	return filepath.Join(LocalAppData(), "Nebula")
}

// rememberFile holds the install folder of the last successful run.
func rememberFile() string {
	return filepath.Join(StateDir(), "last-install.txt")
}

// RememberInstallDir records dir for the next run, so an installation the user
// put somewhere unusual is found again instead of being installed twice.
func RememberInstallDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ErrEmpty
	}
	if err := os.MkdirAll(StateDir(), 0o755); err != nil {
		return err
	}
	tmp := rememberFile() + ".tmp"
	if err := os.WriteFile(tmp, []byte(dir+"\n"), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, rememberFile())
}

// LastInstallDir returns the folder a previous run recorded, or "" when there
// is none or it no longer parses.
func LastInstallDir() string {
	data, err := os.ReadFile(rememberFile())
	if err != nil {
		return ""
	}
	dir, err := NormalizeUserPath(string(data))
	if err != nil {
		return ""
	}
	return dir
}

// ForgetInstallDir removes the folder a previous run recorded, so the next run
// does not offer a folder that no longer holds an installation.
func ForgetInstallDir() error {
	if err := os.Remove(rememberFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
