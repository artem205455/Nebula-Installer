//go:build windows

package uninstall

import (
	"os/exec"
	"strings"
	"testing"
)

// TestRegisterAndRemoveRoundTrip writes a real per-user entry, reads it back
// with reg.exe and deletes it again.
//
// It uses its own key, so it can never touch the entry a real installation on
// the machine left behind, and it cleans up even when an assertion fails.
func TestRegisterAndRemoveRoundTrip(t *testing.T) {
	if _, err := exec.LookPath("powershell.exe"); err != nil {
		t.Skip("powershell.exe is not available")
	}
	if _, err := exec.LookPath("reg.exe"); err != nil {
		t.Skip("reg.exe is not available")
	}

	info := Info{
		Key:             "NebulaInstallerSelfTest",
		DisplayName:     "Nebula Installer self-test",
		DisplayVersion:  "0.0.0",
		Publisher:       "Nebula",
		InstallLocation: `C:\NebulaSelfTest`,
		DisplayIcon:     `C:\NebulaSelfTest\Nebula.exe`,
		UninstallString: `"C:\NebulaSelfTest\Nebula.exe" --uninstall`,
		EstimatedKB:     1024,
		NoModify:        true,
		NoRepair:        true,
	}
	t.Cleanup(func() { _ = Remove(info.Key) })

	if err := Register(info); err != nil {
		t.Fatalf("Register: %v", err)
	}

	key := `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\` + info.Key
	out, err := exec.Command("reg.exe", "query", key).CombinedOutput()
	if err != nil {
		t.Fatalf("reg query: %v: %s", err, out)
	}
	text := string(out)
	if !strings.Contains(text, info.DisplayName) {
		t.Errorf("the entry has no display name:\n%s", text)
	}
	if !strings.Contains(text, info.UninstallString) {
		t.Errorf("the entry has no uninstall command:\n%s", text)
	}

	if err := Remove(info.Key); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if out, err := exec.Command("reg.exe", "query", key).CombinedOutput(); err == nil {
		t.Fatalf("the entry survived removal:\n%s", out)
	}
}

// TestRemovingAMissingEntryIsNotAnError keeps uninstall repeatable: Windows runs
// the command again when the user clicks Remove twice.
func TestRemovingAMissingEntryIsNotAnError(t *testing.T) {
	if _, err := exec.LookPath("powershell.exe"); err != nil {
		t.Skip("powershell.exe is not available")
	}
	if err := Remove("NebulaInstallerEntryThatDoesNotExist"); err != nil {
		t.Fatalf("Remove of a missing entry: %v", err)
	}
}

// TestSelfDeleteScriptNamesThisProcess proves the deferred deletion is aimed at
// the process that asked for it, and that it removes the folder it was given.
func TestSelfDeleteScriptNamesThisProcess(t *testing.T) {
	script, err := SelfDeleteScript(`C:\NebulaSelfTest`, 1234)
	if err != nil {
		t.Fatalf("SelfDeleteScript: %v", err)
	}
	if !strings.Contains(script, "$targetPid = 1234") {
		t.Errorf("the script does not wait for the calling process:\n%s", script)
	}
	if !strings.Contains(script, `Remove-Item -LiteralPath 'C:\NebulaSelfTest'`) {
		t.Errorf("the script does not remove the folder:\n%s", script)
	}
}
