// Package paths resolves the folders the installer touches and validates
// user supplied paths.
package paths

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/nebula-client/installer/internal/config"
)

// ErrEmpty is returned for a blank path.
var ErrEmpty = errors.New("path is empty")

// Environment references are expanded only when the variable actually exists.
// A Windows folder may legitimately contain a dollar sign, and os.ExpandEnv
// would replace an unknown "$New" with the empty string and quietly destroy the
// path the user typed.
var (
	winVarRe    = regexp.MustCompile(`%([A-Za-z0-9_#()]+)%`)
	dollarVarRe = regexp.MustCompile(`\$\{([A-Za-z0-9_]+)\}|\$([A-Za-z0-9_]+)`)
)

// reservedNames are the Windows device names that can never be used as a file
// or directory name, with or without an extension.
var reservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"CONIN$": true, "CONOUT$": true,
	"COM0": true, "COM1": true, "COM2": true, "COM3": true, "COM4": true,
	"COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT0": true, "LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true,
	"LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// LocalAppData is %LOCALAPPDATA%, with portable fallbacks.
func LocalAppData() string {
	if v := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); v != "" {
		return v
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return os.TempDir()
	}
	return home
}

// DefaultInstallDir is where the client is installed unless the user picks
// something else.
func DefaultInstallDir() string {
	return filepath.Join(LocalAppData(), "Nebula", "Client")
}

// LogDir is where installer logs live.
func LogDir() string {
	return filepath.Join(LocalAppData(), "Nebula", "logs")
}

// TempDir is the shared temp root the installer stages downloads in.
func TempDir() string {
	return os.TempDir()
}

// NormalizeUserPath expands environment variables, makes the path absolute and
// cleans it. The directory does not have to exist.
func NormalizeUserPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	p = strings.Trim(p, `"`)
	if p == "" {
		return "", ErrEmpty
	}
	p = expandVars(p)
	if strings.HasPrefix(p, "~") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		p = filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("resolve %q: %w", p, err)
	}
	return filepath.Clean(abs), nil
}

// expandVars understands both $VAR / ${VAR} and Windows %VAR% syntax, because
// users paste paths like %LOCALAPPDATA%\Nebula. Unknown variables are left as
// they are instead of being replaced with an empty string.
func expandVars(s string) string {
	s = winVarRe.ReplaceAllStringFunc(s, func(m string) string {
		if v, ok := os.LookupEnv(m[1 : len(m)-1]); ok {
			return v
		}
		return m
	})
	return dollarVarRe.ReplaceAllStringFunc(s, func(m string) string {
		name := strings.TrimSuffix(strings.TrimPrefix(m, "${"), "}")
		name = strings.TrimPrefix(name, "$")
		if v, ok := os.LookupEnv(name); ok {
			return v
		}
		return m
	})
}

// EnsureDir creates dir if needed and proves that it is writable, so failures
// surface before a download rather than after it.
func EnsureDir(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	st, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	probe := filepath.Join(dir, ".nebula-write-probe")
	f, err := os.OpenFile(probe, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Remove(probe)
}

// IsSubPath reports whether p is root itself or lives under it.
func IsSubPath(root, p string) bool {
	root = filepath.Clean(root)
	p = filepath.Clean(p)
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}
	return !filepath.IsAbs(rel)
}

// IsReservedName reports whether name is a Windows device name (CON, NUL,
// COM1…), looking past the extension the way Windows does: "CON.txt" is still
// the console device.
func IsReservedName(name string) bool {
	base := name
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	return reservedNames[strings.ToUpper(strings.TrimSpace(base))]
}

// CleanStaleTemp removes staging directories left behind by a crash or a power
// loss. Anything younger than maxAge is left alone because it may belong to a
// running install.
func CleanStaleTemp(maxAge time.Duration) error {
	root := TempDir()
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	now := time.Now()
	var firstErr error
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), config.TempPrefix) {
			continue
		}
		full := filepath.Join(root, e.Name())
		st, err := e.Info()
		if err != nil {
			continue
		}
		if now.Sub(st.ModTime()) < maxAge {
			continue
		}
		if err := os.RemoveAll(full); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
