# Platform support

This document is the single statement of which Windows systems the three Nebula
components support. It distinguishes declared support from actual testing and
explains the 32-bit limit without hiding it.

## Supported

* Windows 10 x64
* Windows 11 x64

## Tested

* Windows 11 x64 only

No test result exists for Windows 10 x64 or for any 32-bit system. Supported is
an architecture and dependency statement, not a claim that every Windows 10
build has been exercised.

## Windows 10 x86 is not supported

All three components are mandatory for a working product:

| Component | Architecture dependency | 32-bit Windows |
| --- | --- | --- |
| Installer | Wails v2 / WebView2 GUI | No supported build target |
| Launcher | Wails v2 / WebView2 GUI, x64 Java 8 runtime | No supported build target |
| Client | Forge 1.8.9 on Java 8 with LWJGL natives | Could run on 32-bit Java in principle, but the other two cannot |

Wails v2 documents `windows/amd64` and `windows/arm64` as its Windows targets.
There is no `windows/386`, so a 32-bit installer or launcher cannot be produced
from this codebase. Supporting it would mean replacing both GUIs, which is a
different product, not a build flag. Nothing is removed from the current builds
to pretend otherwise.

Additional blockers for 32-bit, even if a Wails build existed:

* The launcher's managed Java runtime is downloaded from Adoptium with
  `architecture=x64`. A 32-bit process cannot load a 64-bit JVM, and no x86
  fallback is configured.
* The default JVM heap is 2048 MB (`settings.DefaultMemoryMB`). A 32-bit JVM
  cannot provide that heap; the native address space is far smaller than 4 GB.
* Minecraft 1.8.9's LWJGL 2 natives are selected by the launcher's
  `internal/mc/platform.go`; an x86 target would need its own 32-bit natives and
  a matching Java runtime, neither of which this product ships.

## Program Files and WOW64

The installer detects both `ProgramFiles` and `ProgramFiles(x86)` in
`internal/installer/detect.go` so an existing folder is found on either a 32-bit
process running under WOW64 or a native x64 process. On 64-bit Windows, a 32-bit
process sees the redirected `Program Files (x86)` view through WOW64. Detection
alone does not make an unsupported build runnable.

No supported build writes into a system-protected folder by default: the
installer's default target is the user's own application folder. Installation
into `Program Files` is possible only when that folder is writable, which
normally requires elevated rights; installer code reports a permission problem
rather than silently continuing.

## Architecture checks before installation

A manifest and SHA-256 prove that the package is the signed one; they do not
prove it can run here. Before the package is committed to the install folder,
the installer now reads the launcher's PE COFF machine field:

* `0x8664` (x64) is accepted.
* Anything else, including `0x014c` (i386/32-bit) and `0xaa64` (ARM64), is
  refused with `ErrArchitecture` / code `architecture`.
* A file without a readable PE header is refused the same way.

The refusal happens while the files are still in the staging folder, so no
partially installed launcher is left behind. The check is covered by unit tests
with hand-built PE fixtures, including a signed package containing a 32-bit
launcher.

`internal/platform` additionally guards a hand-built executable at startup:
an explicit `windows/386` build reports the same limitation instead of failing
later inside an install. The shipped build is `windows/amd64`, which Windows
itself refuses to start on a 32-bit-only system.

## Testing boundary

Only Windows 11 x64 was available for manual testing. CI runs Go and Gradle
checks on Linux, which verify architecture logic with fixtures but cannot prove
Windows GUI behaviour. WebView2 must be present on the target machine; Wails
v2.17.1's default strategy downloads its bootstrapper when it is missing.

## Updating components

The launcher installs the client and Java independently of itself. Updates keep
the same architecture rule: the launcher downloads the x64 Java 8 runtime and
the x64 client package. A future manifest that ships a different PE machine
type is refused by the installer's architecture check, including during repair.
