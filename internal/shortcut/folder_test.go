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

func TestMarkedPathIgnoresPowerShellNoise(t *testing.T) {
	// This is the shape of the output that broke shortcut creation on a fresh
	// Windows profile: the path is present, but the stream also carries a
	// first-run module message and a CLIXML envelope.
	out := strings.Join([]string{
		`#< CLIXML`,
		`C:\Users\me\AppData\Roaming\Microsoft\Windows\Start Menu`,
		`NEBULA-LNK:C:\Users\me\Desktop\Nebula.lnk`,
		`<Objs Version="1.1.0.1" xmlns="http://schemas.microsoft.com/powershell/2004/04"><Obj S="progress" /></Objs>`,
	}, "\r\n")
	if got := markedPath(out); got != `C:\Users\me\Desktop\Nebula.lnk` {
		t.Fatalf("markedPath() = %q, want the marked shortcut path", got)
	}
	if got := markedPath("no marker in this output"); got != "" {
		t.Fatalf("markedPath() = %q without a marker, want an empty string", got)
	}
	// The last marked line wins, so a repeated write cannot resurrect an older
	// path.
	two := "NEBULA-LNK:C:\\old.lnk\nNEBULA-LNK:C:\\new.lnk\n"
	if got := markedPath(two); got != `C:\new.lnk` {
		t.Fatalf("markedPath() = %q, want the last marked path", got)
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
