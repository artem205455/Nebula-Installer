package platform

import (
	"runtime"
	"strings"
	"testing"
)

// TestSupportedWindowsIsX64Only pins the decision the documentation states:
// Windows 10 x86 is not a supported target because Wails v2 cannot build one.
func TestSupportedWindowsIsX64Only(t *testing.T) {
	if err := Check("windows", "amd64"); err != nil {
		t.Fatalf("windows/amd64 must be supported: %v", err)
	}
	for _, arch := range []string{"386", "arm", "arm64"} {
		err := Check("windows", arch)
		if err == nil {
			t.Fatalf("windows/%s must be refused", arch)
		}
		if !strings.Contains(err.Error(), "Windows 10 x86 (32-bit) is not supported") {
			t.Fatalf("windows/%s: the error does not explain the x86 limit: %v", arch, err)
		}
		if !strings.Contains(err.Error(), "windows/"+arch) {
			t.Fatalf("windows/%s: the error does not name the build: %v", arch, err)
		}
	}
}

// TestNonWindowsBuildsAreLeftAlone keeps the unit tests and development builds
// on Linux and macOS working: only a Windows build has a shipped architecture.
func TestNonWindowsBuildsAreLeftAlone(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		if err := Check(goos, "amd64"); err != nil {
			t.Fatalf("%s/amd64 must not be refused: %v", goos, err)
		}
	}
}

// TestThisBuildIsSupported is the one assertion about the binary being tested:
// CI runs on linux/amd64, which Check deliberately allows.
func TestThisBuildIsSupported(t *testing.T) {
	if runtime.GOOS != "windows" {
		return
	}
	if err := Supported(); err != nil {
		t.Fatalf("this Windows build is not one the product supports: %v", err)
	}
}

// TestSupportedSummaryNamesEveryRelease keeps a message from naming only one of
// the two supported Windows releases: the installer used to say "Nebula runs on
// Windows 11 x64" while the documentation named Windows 10 x64 as well.
func TestSupportedSummaryNamesEveryRelease(t *testing.T) {
	summary := SupportedSummary()
	for _, want := range []string{Windows10, Windows11} {
		if !strings.Contains(summary, want) {
			t.Fatalf("SupportedSummary() = %q, want it to name %q", summary, want)
		}
	}
	if err := Check("windows", "amd64"); err != nil {
		t.Fatalf("windows/amd64 must be supported: %v", err)
	}
}
