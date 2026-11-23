package uninstall

import (
	"errors"
	"runtime"
	"strings"
	"testing"
)

func testInfo() Info {
	return Info{
		Key:             "Nebula",
		DisplayName:     "Nebula Client",
		DisplayVersion:  "1.0.0",
		Publisher:       "Nebula",
		InstallLocation: `C:\Users\player\AppData\Local\Nebula\Client`,
		DisplayIcon:     `C:\Users\player\AppData\Local\Nebula\Client\Nebula.exe`,
		UninstallString: `"C:\Downloads\NebulaInstaller.exe" --uninstall --dir="C:\Users\player\AppData\Local\Nebula\Client"`,
		EstimatedKB:     204800,
		NoModify:        true,
		NoRepair:        true,
	}
}

func TestValidateRejectsIncompleteEntries(t *testing.T) {
	cases := map[string]Info{
		"no key":     {DisplayName: "Nebula", UninstallString: "run"},
		"no name":    {Key: "Nebula", UninstallString: "run"},
		"no command": {Key: "Nebula", DisplayName: "Nebula"},
		"bad key":    {Key: "Neb/ula", DisplayName: "Nebula", UninstallString: "run"},
	}
	for name, info := range cases {
		if err := info.Validate(); !errors.Is(err, ErrInvalidInfo) {
			t.Errorf("%s: got %v, want ErrInvalidInfo", name, err)
		}
	}
	if err := testInfo().Validate(); err != nil {
		t.Fatalf("a complete entry was rejected: %v", err)
	}
}

func TestRegisterScriptWritesEveryValueWindowsShows(t *testing.T) {
	info := testInfo()
	script, err := RegisterScript(info)
	if err != nil {
		t.Fatalf("RegisterScript: %v", err)
	}

	wants := []string{
		quote(info.KeyPath()),
		quote("DisplayName") + " -Value " + quote(info.DisplayName),
		quote("DisplayVersion") + " -Value " + quote(info.DisplayVersion),
		quote("Publisher") + " -Value " + quote(info.Publisher),
		quote("InstallLocation") + " -Value " + quote(info.InstallLocation),
		quote("UninstallString") + " -Value " + quote(info.UninstallString),
		"EstimatedSize' -Value 204800",
		"'NoModify' -Value 1",
		"'NoRepair' -Value 1",
	}
	for _, want := range wants {
		if !strings.Contains(script, want) {
			t.Errorf("the script does not contain %q:\n%s", want, script)
		}
	}
	if !strings.Contains(script, `CurrentVersion\Uninstall\Nebula`) {
		t.Errorf("the script does not target the per-user Uninstall key:\n%s", script)
	}
}

func TestRegisterScriptEscapesAnApostrophe(t *testing.T) {
	info := testInfo()
	info.InstallLocation = `C:\Users\O'Brien\Nebula`
	script, err := RegisterScript(info)
	if err != nil {
		t.Fatalf("RegisterScript: %v", err)
	}
	if !strings.Contains(script, `O''Brien`) {
		t.Fatalf("the apostrophe was not doubled:\n%s", script)
	}
}

func TestRegisterScriptSkipsEmptyOptionalValues(t *testing.T) {
	info := testInfo()
	info.Publisher = ""
	info.DisplayIcon = ""
	script, err := RegisterScript(info)
	if err != nil {
		t.Fatalf("RegisterScript: %v", err)
	}
	if strings.Contains(script, quote("Publisher")) {
		t.Errorf("an empty publisher was written anyway:\n%s", script)
	}
	if strings.Contains(script, quote("DisplayIcon")) {
		t.Errorf("an empty icon was written anyway:\n%s", script)
	}
}

func TestRemoveScriptDeletesTheKeyAndIsRepeatable(t *testing.T) {
	script, err := RemoveScript("Nebula")
	if err != nil {
		t.Fatalf("RemoveScript: %v", err)
	}
	for _, want := range []string{
		`CurrentVersion\Uninstall\Nebula`,
		"if (Test-Path -LiteralPath $key)",
		"Remove-Item -Path $key -Recurse -Force",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("the script does not contain %q:\n%s", want, script)
		}
	}
	for _, bad := range []string{"", "   ", `Neb\ula`, "Neb:x"} {
		if _, err := RemoveScript(bad); !errors.Is(err, ErrInvalidInfo) {
			t.Errorf("RemoveScript(%q) = %v, want ErrInvalidInfo", bad, err)
		}
	}
}

func TestSelfDeleteScriptWaitsForTheProcess(t *testing.T) {
	script, err := SelfDeleteScript(`C:\Users\player\AppData\Local\Nebula\Client`, 4242)
	if err != nil {
		t.Fatalf("SelfDeleteScript: %v", err)
	}
	for _, want := range []string{
		"$targetPid = 4242",
		"Get-Process -Id $targetPid",
		"while ((Get-Date) -lt $deadline)",
		`Remove-Item -LiteralPath 'C:\Users\player\AppData\Local\Nebula\Client' -Recurse -Force`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("the script does not contain %q:\n%s", want, script)
		}
	}
}

func TestSelfDeleteScriptRejectsImpossibleInput(t *testing.T) {
	if _, err := SelfDeleteScript("  ", 1); err == nil {
		t.Error("an empty folder was accepted")
	}
	if _, err := SelfDeleteScript(`C:\Nebula`, 0); err == nil {
		t.Error("a zero process id was accepted")
	}
	if _, err := SelfDeleteScript(`C:\Nebula`, -3); err == nil {
		t.Error("a negative process id was accepted")
	}
}

func TestRegisterIsUnsupportedOffWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("this would write a real Apps & features entry")
	}
	if err := Register(testInfo()); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Register() = %v, want ErrUnsupported", err)
	}
	if err := Remove("Nebula"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Remove() = %v, want ErrUnsupported", err)
	}
	if err := ScheduleSelfDelete(`C:\Nebula`, 1); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("ScheduleSelfDelete() = %v, want ErrUnsupported", err)
	}
}
