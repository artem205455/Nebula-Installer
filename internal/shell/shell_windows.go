//go:build windows

package shell

import (
	"os/exec"
	"syscall"
)

// detachedProcess starts the child without inheriting the installer's console.
const detachedProcess = 0x00000008

// OpenPath reveals a folder in File Explorer.
func OpenPath(path string) error {
	if path == "" {
		return ErrEmptyPath
	}
	return exec.Command("explorer.exe", path).Start()
}

// StartDetached launches an executable relative to dir and returns at once, so
// the installer can close without killing the client it just installed.
func StartDetached(exe string, args []string, dir string) error {
	if exe == "" {
		return ErrEmptyPath
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detachedProcess}
	return cmd.Start()
}
