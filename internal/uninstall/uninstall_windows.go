//go:build windows

package uninstall

import (
	"encoding/base64"
	"fmt"
	"os/exec"
	"syscall"
	"unicode/utf16"
)

// createNoWindow keeps the helper from flashing a console window at the user.
const createNoWindow = 0x08000000

// runPowerShell runs a script through -EncodedCommand, which takes base64 of
// UTF-16LE text and avoids every quoting problem an inline -Command would have
// with a path containing spaces or quotes.
func runPowerShell(script string) (string, error) {
	cmd := exec.Command("powershell.exe",
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", encodeCommand(script))
	// Registering or removing the entry must not flash a console window.
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// Register writes the entry Windows shows in Apps & features.
func Register(info Info) error {
	script, err := RegisterScript(info)
	if err != nil {
		return err
	}
	if _, err := runPowerShell(script); err != nil {
		return fmt.Errorf("register the uninstall entry: %w", err)
	}
	return nil
}

// Remove deletes the entry. A missing entry is not an error.
func Remove(key string) error {
	script, err := RemoveScript(key)
	if err != nil {
		return err
	}
	if _, err := runPowerShell(script); err != nil {
		return fmt.Errorf("remove the uninstall entry: %w", err)
	}
	return nil
}

// ScheduleSelfDelete starts a hidden process that removes dir once this process
// has exited. It is not waited for: the caller is expected to quit next.
func ScheduleSelfDelete(dir string, pid int) error {
	script, err := SelfDeleteScript(dir, pid)
	if err != nil {
		return err
	}
	cmd := exec.Command("powershell.exe",
		"-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden",
		"-ExecutionPolicy", "Bypass", "-EncodedCommand", encodeCommand(script))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start the folder removal: %w", err)
	}
	return cmd.Process.Release()
}

// encodeCommand renders a script for powershell.exe -EncodedCommand.
func encodeCommand(script string) string {
	units := utf16.Encode([]rune(script))
	buf := make([]byte, len(units)*2)
	for i, u := range units {
		buf[2*i] = byte(u)
		buf[2*i+1] = byte(u >> 8)
	}
	return base64.StdEncoding.EncodeToString(buf)
}
