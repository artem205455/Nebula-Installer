//go:build !windows

package localcheck

import "os/exec"

// harden is a no-op away from Windows: powershell() refuses there, so no
// script is ever started here.
func harden(*exec.Cmd) {}

// killTree stops the process itself. There is no PowerShell process tree to
// walk without Windows.
func killTree(*exec.Cmd) {}
