//go:build windows

package localcheck

import (
	"os/exec"
	"strconv"
	"syscall"
)

// createNoWindow keeps a console window from flashing up for every step: the
// installer is a GUI process, and the output belongs in the window's own pane.
const createNoWindow = 0x08000000

// harden starts the script without a console of its own.
func harden(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}

// killTree stops the tools the script started, as well as the script itself:
// taskkill is the only way to reach the grandchildren of a PowerShell process.
func killTree(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	kill.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	_ = kill.Run()
}
