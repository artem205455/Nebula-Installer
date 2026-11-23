// Package uninstall writes the Windows "Apps & features" record for an
// installation, removes it again, and hands the deletion of the installer's own
// folder to a process that outlives it.
//
// The scripts are built here, away from the platform code, so their content can
// be checked on any operating system: the tests are the only place this
// repository can run the Windows half.
package uninstall

import (
	"errors"
	"fmt"
	"strings"
)

// ErrInvalidInfo is returned when the entry Windows would show is incomplete.
var ErrInvalidInfo = errors.New("uninstall entry needs a key, a display name and an uninstall command")

// ErrUnsupported is returned on platforms without the Windows uninstall key.
// The installer treats it as "nothing to do here", never as a failure, so it
// can still be built and exercised off Windows.
var ErrUnsupported = errors.New("uninstall registration is only supported on Windows")

// RegistryRoot is the per-user Add/Remove Programs key. A per-user entry needs
// no administrator rights, which is the same reason the installer needs none.
const RegistryRoot = `HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall`

// Info is the record Windows shows in Apps & features.
type Info struct {
	// Key is the subkey name, normally the product name.
	Key string `json:"key"`
	// DisplayName is the line the user reads in the list.
	DisplayName string `json:"displayName"`
	// DisplayVersion is shown next to the name.
	DisplayVersion string `json:"displayVersion"`
	// Publisher, InstallLocation and DisplayIcon fill in the details page.
	Publisher       string `json:"publisher"`
	InstallLocation string `json:"installLocation"`
	DisplayIcon     string `json:"displayIcon"`
	// UninstallString is the command Windows runs; it must be quoted.
	UninstallString string `json:"uninstallString"`
	// EstimatedKB is the size Windows shows, in kilobytes.
	EstimatedKB int64 `json:"estimatedSizeKb"`
	// NoModify and NoRepair hide the two buttons that would do nothing.
	NoModify bool `json:"noModify"`
	NoRepair bool `json:"noRepair"`
}

// Validate checks the fields Windows needs and refuses a key that could not be
// a registry subkey, rather than letting PowerShell fail with a message nobody
// can act on.
func (i Info) Validate() error {
	if strings.TrimSpace(i.Key) == "" ||
		strings.TrimSpace(i.DisplayName) == "" ||
		strings.TrimSpace(i.UninstallString) == "" {
		return ErrInvalidInfo
	}
	if strings.ContainsAny(i.Key, `\/:*?"<>|`) {
		return fmt.Errorf("%w: key %q contains a character a registry key cannot hold", ErrInvalidInfo, i.Key)
	}
	return nil
}

// KeyPath is the full registry path of this entry.
func (i Info) KeyPath() string {
	return RegistryRoot + `\` + i.Key
}

// quote renders s as a PowerShell single quoted string. Doubling the quote is
// the only escape such a string has, and it is what keeps a folder name with an
// apostrophe from breaking the script.
func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// RegisterScript builds the PowerShell that writes the entry. Empty optional
// values are skipped so Windows shows blanks rather than an empty string.
func RegisterScript(i Info) (string, error) {
	if err := i.Validate(); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("$ErrorActionPreference = 'Stop'\n")
	fmt.Fprintf(&b, "$key = %s\n", quote(i.KeyPath()))
	b.WriteString("if (-not (Test-Path -LiteralPath $key)) { New-Item -Path $key -Force | Out-Null }\n")

	setString := func(name, value string) {
		if strings.TrimSpace(value) == "" {
			return
		}
		fmt.Fprintf(&b, "New-ItemProperty -Path $key -Name %s -Value %s -PropertyType String -Force | Out-Null\n",
			quote(name), quote(value))
	}
	setString("DisplayName", i.DisplayName)
	setString("DisplayVersion", i.DisplayVersion)
	setString("Publisher", i.Publisher)
	setString("InstallLocation", i.InstallLocation)
	setString("DisplayIcon", i.DisplayIcon)
	setString("UninstallString", i.UninstallString)

	if i.EstimatedKB > 0 {
		fmt.Fprintf(&b, "New-ItemProperty -Path $key -Name 'EstimatedSize' -Value %d -PropertyType DWord -Force | Out-Null\n",
			i.EstimatedKB)
	}
	flag := func(name string, on bool) {
		value := 0
		if on {
			value = 1
		}
		fmt.Fprintf(&b, "New-ItemProperty -Path $key -Name %s -Value %d -PropertyType DWord -Force | Out-Null\n",
			quote(name), value)
	}
	flag("NoModify", i.NoModify)
	flag("NoRepair", i.NoRepair)
	b.WriteString("Write-Output $key\n")
	return b.String(), nil
}

// RemoveScript builds the PowerShell that deletes the entry. Removing an entry
// that is not there is not a failure: an uninstall must be repeatable.
func RemoveScript(key string) (string, error) {
	key = strings.TrimSpace(key)
	if key == "" || strings.ContainsAny(key, `\/:*?"<>|`) {
		return "", ErrInvalidInfo
	}
	var b strings.Builder
	b.WriteString("$ErrorActionPreference = 'SilentlyContinue'\n")
	fmt.Fprintf(&b, "$key = %s\n", quote(RegistryRoot+`\`+key))
	b.WriteString("if (Test-Path -LiteralPath $key) { Remove-Item -Path $key -Recurse -Force }\n")
	b.WriteString("Write-Output $key\n")
	return b.String(), nil
}

// SelfDeleteScript builds the PowerShell that waits for the installer to exit
// and then removes the folder it ran from.
//
// Windows refuses to delete a running executable, so the last step of an
// uninstall is handing that job to a process that outlives this one. The wait
// has a deadline: if the installer is somehow still alive after a minute, the
// deletion is attempted anyway and simply fails where it has to.
func SelfDeleteScript(dir string, pid int) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", errors.New("uninstall: there is no folder to remove")
	}
	if pid <= 0 {
		return "", errors.New("uninstall: the process id must be positive")
	}
	var b strings.Builder
	b.WriteString("$ErrorActionPreference = 'SilentlyContinue'\n")
	fmt.Fprintf(&b, "$targetPid = %d\n", pid)
	b.WriteString("$deadline = (Get-Date).AddSeconds(60)\n")
	b.WriteString("while ((Get-Date) -lt $deadline) {\n")
	b.WriteString("  if (-not (Get-Process -Id $targetPid -ErrorAction SilentlyContinue)) { break }\n")
	b.WriteString("  Start-Sleep -Milliseconds 250\n")
	b.WriteString("}\n")
	b.WriteString("Start-Sleep -Milliseconds 300\n")
	fmt.Fprintf(&b, "Remove-Item -LiteralPath %s -Recurse -Force\n", quote(dir))
	b.WriteString("Write-Output 'done'\n")
	return b.String(), nil
}
