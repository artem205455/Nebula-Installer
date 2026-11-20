// Package shortcut creates the Windows desktop shortcut.
package shortcut

import (
	"errors"
	"strings"
)

// ErrUnsupported is returned on platforms without .lnk files.
var ErrUnsupported = errors.New("shortcuts are only supported on Windows")

// ErrInvalidSpec is returned when the shortcut lacks a name or a target.
var ErrInvalidSpec = errors.New("shortcut needs a name and a target path")

// Spec describes a shortcut to create.
type Spec struct {
	Name        string
	TargetPath  string
	Arguments   string
	WorkingDir  string
	IconPath    string
	Description string
}

func (s Spec) validate() error {
	if strings.TrimSpace(s.Name) == "" || strings.TrimSpace(s.TargetPath) == "" {
		return ErrInvalidSpec
	}
	return nil
}

// lastLine keeps only the final non-empty line of a command's output, so a
// PowerShell warning cannot be mistaken for the shortcut path.
func lastLine(out string) string {
	lines := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}
