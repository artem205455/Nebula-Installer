//go:build windows

package shortcut

import (
	"encoding/base64"
	"fmt"
	"os/exec"
	"strings"
	"unicode/utf16"
)

// create writes a .lnk on the current user's desktop.
//
// It shells out to Windows PowerShell's WScript.Shell COM object instead of
// hand-writing the Shell Link binary format: no cgo, no extra dependency, and
// it is the same mechanism every scripted Windows installer uses.
func create(spec Spec) (string, error) {
	if err := spec.validate(); err != nil {
		return "", err
	}
	script := buildScript(spec)
	cmd := exec.Command(
		"powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-ExecutionPolicy", "Bypass",
		"-EncodedCommand", encodeCommand(script),
	)
	out, err := cmd.CombinedOutput()
	text := string(out)
	if err != nil {
		return "", fmt.Errorf("create desktop shortcut: %v: %s", err, strings.TrimSpace(text))
	}
	path := lastLine(text)
	if path == "" || !strings.HasSuffix(strings.ToLower(path), ".lnk") {
		return "", fmt.Errorf("create desktop shortcut: unexpected output %q", strings.TrimSpace(text))
	}
	return path, nil
}

// Create is the platform entry point used by the installer.
var Create = create

func buildScript(spec Spec) string {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	var b strings.Builder
	b.WriteString("$ErrorActionPreference = 'Stop'\n")
	// [Environment]::GetFolderPath resolves the redirected desktop of a
	// OneDrive profile, which a hardcoded %USERPROFILE%\Desktop does not.
	b.WriteString("$desktop = [Environment]::GetFolderPath('Desktop')\n")
	fmt.Fprintf(&b, "$path = Join-Path $desktop %s\n", quote(spec.Name+".lnk"))
	b.WriteString("if (-not (Test-Path -LiteralPath $desktop)) { New-Item -ItemType Directory -Path $desktop | Out-Null }\n")
	b.WriteString("$shell = New-Object -ComObject WScript.Shell\n")
	b.WriteString("$sc = $shell.CreateShortcut($path)\n")
	fmt.Fprintf(&b, "$sc.TargetPath = %s\n", quote(spec.TargetPath))
	if spec.Arguments != "" {
		fmt.Fprintf(&b, "$sc.Arguments = %s\n", quote(spec.Arguments))
	}
	if spec.WorkingDir != "" {
		fmt.Fprintf(&b, "$sc.WorkingDirectory = %s\n", quote(spec.WorkingDir))
	}
	if spec.IconPath != "" {
		fmt.Fprintf(&b, "$sc.IconLocation = %s\n", quote(spec.IconPath+",0"))
	}
	if spec.Description != "" {
		fmt.Fprintf(&b, "$sc.Description = %s\n", quote(spec.Description))
	}
	b.WriteString("$sc.WindowStyle = 1\n")
	b.WriteString("$sc.Save()\n")
	b.WriteString("Write-Output $path\n")
	return b.String()
}

// encodeCommand renders a script for powershell.exe -EncodedCommand, which
// expects base64 of UTF-16LE text. Using it avoids every quoting problem an
// inline -Command would introduce in a path with spaces or quotes.
func encodeCommand(script string) string {
	units := utf16.Encode([]rune(script))
	buf := make([]byte, len(units)*2)
	for i, u := range units {
		buf[2*i] = byte(u)
		buf[2*i+1] = byte(u >> 8)
	}
	return base64.StdEncoding.EncodeToString(buf)
}
