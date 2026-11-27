// Package platform is the single statement of which Windows builds Nebula
// ships and supports.
//
// Windows 10 x86 (32-bit) is NOT supported, and this is not a policy choice:
// the installer and the launcher are Wails v2 applications, and Wails v2 has no
// windows/386 target. Its documented platforms are windows/amd64 and
// windows/arm64 only. Both components are mandatory, so a 32-bit-only Windows
// cannot run the product at all.
//
// The check below is a safety net for a hand-built binary. A shipped build is
// windows/amd64, which Windows refuses to start on a 32-bit-only system before
// any of this code runs ("not a valid Win32 application").
package platform

import (
	"fmt"
	"runtime"
)

// SupportedWindows identifies the Windows releases Nebula supports. They are
// listed here because the documentation and the runtime check must not drift.
const (
	Windows10 = "Windows 10 x64"
	Windows11 = "Windows 11 x64"
)

// Supported reports whether this executable was built for a platform Nebula
// supports. A non-Windows build is left alone: the packages are unit-tested on
// Linux, and development on another operating system is not a shipped target.
func Supported() error {
	return Check(runtime.GOOS, runtime.GOARCH)
}

// SupportedSummary is the one sentence that names every supported Windows
// release. The refusal below and the installation routine both use it, so the
// product cannot tell a person one thing in a message and another in the record.
func SupportedSummary() string {
	return Windows10 + " and " + Windows11
}

// Check is Supported with the platform passed in, so the policy is testable on
// any machine.
func Check(goos, goarch string) error {
	if goos != "windows" {
		return nil
	}
	if goarch == "amd64" {
		return nil
	}
	return fmt.Errorf(
		"Nebula supports %s only; this executable is windows/%s. "+
			"Windows 10 x86 (32-bit) is not supported: the installer and the launcher "+
			"are Wails v2 applications, and Wails v2 has no windows/386 target",
		SupportedSummary(), goarch)
}
