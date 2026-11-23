// Package shortcut creates the Windows desktop and Start menu shortcuts.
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
	// Kind says where the shortcut belongs: the desktop (the zero value) or the
	// Start menu, in a group folder named after it.
	Kind Kind
}

func (s Spec) validate() error {
	if strings.TrimSpace(s.Name) == "" || strings.TrimSpace(s.TargetPath) == "" {
		return ErrInvalidSpec
	}
	return nil
}

// Kind says where a shortcut belongs.
type Kind string

const (
	// Desktop is the current user's desktop. It is the zero value, so every
	// existing caller keeps creating a desktop shortcut.
	Desktop Kind = ""
	// StartMenu is the current user's Start menu, inside a group folder named
	// after the shortcut, which is where an installer is expected to put it.
	StartMenu Kind = "startmenu"
)

// FolderScript is the PowerShell that resolves where the .lnk goes: $base is
// the well known folder and $dir is the folder the file is written into.
//
// It is built here, in the platform independent file, so the part that decides
// between the desktop and the Start menu can be tested on any operating system.
func (s Spec) FolderScript() string {
	if s.Kind == StartMenu {
		return "$base = [Environment]::GetFolderPath('Programs')\n$dir = Join-Path $base " + quotePS(s.Name)
	}
	// GetFolderPath resolves the redirected desktop of a OneDrive profile,
	// which a hardcoded %USERPROFILE%\Desktop does not.
	return "$base = [Environment]::GetFolderPath('Desktop')\n$dir = $base"
}

// quotePS renders s as a PowerShell single quoted string, whose only escape is
// a doubled quote.
func quotePS(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// linkMarker prefixes the one line the PowerShell script prints on success.
const linkMarker = "NEBULA-LNK:"

// markedPath returns the shortcut path the script printed, ignoring everything
// else on the stream.
//
// PowerShell writes first-run module messages and progress records to the same
// output on a profile that has never run it ("Preparing modules for first use"),
// sometimes wrapped in a CLIXML envelope. Taking the last line of that output —
// which is what this used to do — returns the wrapper instead of the path, so a
// fresh Windows account could not install at all. Only the marked line is read.
func markedPath(out string) string {
	path := ""
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, linkMarker) {
			path = strings.TrimSpace(strings.TrimPrefix(line, linkMarker))
		}
	}
	return path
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
