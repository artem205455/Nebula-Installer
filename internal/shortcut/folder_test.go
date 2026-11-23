package shortcut

import (
	"errors"
	"runtime"
	"strings"
	"testing"
)

func TestFolderScriptTargetsTheDesktopByDefault(t *testing.T) {
	spec := Spec{Name: "Nebula", TargetPath: `C:\Nebula\Nebula.exe`}
	script := spec.FolderScript()
	if !strings.Contains(script, "GetFolderPath('Desktop')") {
		t.Fatalf("the desktop script does not resolve the desktop:\n%s", script)
	}
	if strings.Contains(script, "Join-Path") {
		t.Fatalf("the desktop script must not create a group folder:\n%s", script)
	}
}

func TestFolderScriptPutsTheStartMenuShortcutInAGroup(t *testing.T) {
	spec := Spec{Name: "Nebula", TargetPath: `C:\Nebula\Nebula.exe`, Kind: StartMenu}
	script := spec.FolderScript()
	if !strings.Contains(script, "GetFolderPath('Programs')") {
		t.Fatalf("the Start menu script does not resolve the Start menu:\n%s", script)
	}
	if !strings.Contains(script, "Join-Path $base 'Nebula'") {
		t.Fatalf("the Start menu script has no group folder:\n%s", script)
	}
}

func TestFolderScriptEscapesAnApostrophe(t *testing.T) {
	spec := Spec{Name: "O'Brien", Kind: StartMenu}
	if got := spec.FolderScript(); !strings.Contains(got, "'O''Brien'") {
		t.Fatalf("the apostrophe was not doubled:\n%s", got)
	}
}

func TestRemoveIsUnsupportedOffWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("on Windows this would delete a real shortcut")
	}
	if _, err := Remove(Spec{Name: "Nebula", TargetPath: `C:\Nebula\Nebula.exe`}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Remove() = %v, want ErrUnsupported", err)
	}
}
