//go:build windows

package shortcut

import (
	"encoding/base64"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"unicode/utf16"
)

// create writes a .lnk into the folder the spec names.
//
// It shells out to Windows PowerShell's WScript.Shell COM object instead of
// hand-writing the Shell Link binary format: no cgo, no extra dependency, and
// it is the same mechanism every scripted Windows installer uses.
func create(spec Spec) (string, error) {
	if err := spec.validate(); err != nil {
		return "", err
	}
	text, err := runPowerShell(buildScript(spec))
	if err != nil {
		return "", fmt.Errorf("create shortcut: %v: %s", err, strings.TrimSpace(text))
	}
	path := markedPath(text)
	if path == "" || !strings.HasSuffix(strings.ToLower(path), ".lnk") {
		return "", fmt.Errorf("create shortcut: unexpected output %q", strings.TrimSpace(text))
	}
	return path, nil
}

// Create is the platform entry point used by the installer.
var Create = create

// remove deletes the shortcut this spec describes. On the Start menu it also
// removes the group folder once nothing is left in it.
func remove(spec Spec) (string, error) {
	if err := spec.validate(); err != nil {
		return "", err
	}
	text, err := runPowerShell(buildRemoveScript(spec))
	if err != nil {
		return "", fmt.Errorf("remove shortcut: %v: %s", err, strings.TrimSpace(text))
	}
	return strings.TrimSpace(text), nil
}

// Remove is the platform entry point used by the uninstaller.
var Remove = remove

func buildScript(spec Spec) string {
	var b strings.Builder
	b.WriteString("$ErrorActionPreference = 'Stop'\n")
	b.WriteString("$ProgressPreference = 'SilentlyContinue'\n")
	b.WriteString(spec.FolderScript() + "\n")
	b.WriteString("if (-not (Test-Path -LiteralPath $dir)) { New-Item -ItemType Directory -Path $dir | Out-Null }\n")
	fmt.Fprintf(&b, "$path = Join-Path $dir %s\n", quotePS(spec.Name+".lnk"))
	b.WriteString("$shell = New-Object -ComObject WScript.Shell\n")
	b.WriteString("$sc = $shell.CreateShortcut($path)\n")
	fmt.Fprintf(&b, "$sc.TargetPath = %s\n", quotePS(spec.TargetPath))
	if spec.Arguments != "" {
		fmt.Fprintf(&b, "$sc.Arguments = %s\n", quotePS(spec.Arguments))
	}
	if spec.WorkingDir != "" {
		fmt.Fprintf(&b, "$sc.WorkingDirectory = %s\n", quotePS(spec.WorkingDir))
	}
	if spec.IconPath != "" {
		fmt.Fprintf(&b, "$sc.IconLocation = %s\n", quotePS(spec.IconPath+",0"))
	}
	if spec.Description != "" {
		fmt.Fprintf(&b, "$sc.Description = %s\n", quotePS(spec.Description))
	}
	b.WriteString("$sc.WindowStyle = 1\n")
	b.WriteString("$sc.Save()\n")
	// The marker is what the caller reads; nothing else in the output is a path.
	fmt.Fprintf(&b, "Write-Output (%s + $path)\n", quotePS(linkMarker))
	return b.String()
}

func buildRemoveScript(spec Spec) string {
	var b strings.Builder
	b.WriteString("$ErrorActionPreference = 'SilentlyContinue'\n")
	b.WriteString(spec.FolderScript() + "\n")
	fmt.Fprintf(&b, "$path = Join-Path $dir %s\n", quotePS(spec.Name+".lnk"))
	b.WriteString("if (Test-Path -LiteralPath $path) { Remove-Item -LiteralPath $path -Force }\n")
	if spec.Kind == StartMenu {
		b.WriteString("if (Test-Path -LiteralPath $dir) { if (-not (Get-ChildItem -LiteralPath $dir -Force)) { Remove-Item -LiteralPath $dir -Force } }\n")
	}
	b.WriteString("Write-Output $path\n")
	return b.String()
}

// runPowerShell runs a script through -EncodedCommand, which expects base64 of
// UTF-16LE text. Using it avoids every quoting problem an inline -Command would
// introduce in a path with spaces or quotes.
func runPowerShell(script string) (string, error) {
	cmd := exec.Command(
		"powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-ExecutionPolicy", "Bypass",
		"-EncodedCommand", encodeCommand(script),
	)
	// A finished installer must never flash a console window at the player.
	// CREATE_NO_WINDOW and HideWindow keep it invisible for the whole run,
	// while stdout and stderr are still captured by CombinedOutput.
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// createNoWindow is CREATE_NO_WINDOW: the child gets no console at all.
const createNoWindow = 0x08000000

// encodeCommand renders a script for powershell.exe -EncodedCommand, which
// expects base64 of UTF-16LE text.
func encodeCommand(script string) string {
	units := utf16.Encode([]rune(script))
	buf := make([]byte, len(units)*2)
	for i, u := range units {
		buf[2*i] = byte(u)
		buf[2*i+1] = byte(u >> 8)
	}
	return base64.StdEncoding.EncodeToString(buf)
}
