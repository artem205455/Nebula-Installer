//go:build !windows

package shell

import (
	"os/exec"
	"runtime"
)

// OpenPath reveals a folder in the desktop's file manager.
func OpenPath(path string) error {
	if path == "" {
		return ErrEmptyPath
	}
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	return exec.Command(opener, path).Start()
}

// StartDetached launches an executable relative to dir.
func StartDetached(exe string, args []string, dir string) error {
	if exe == "" {
		return ErrEmptyPath
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	return cmd.Start()
}
