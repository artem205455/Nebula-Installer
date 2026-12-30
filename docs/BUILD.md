# Building

## Requirements

| Tool | Version | Notes |
| --- | --- | --- |
| Go | 1.26 or newer | the Wails v2 release this module requires declares `go 1.26`, so a 1.25 toolchain stops with `requires go >= 1.26.0`; `go.mod` carries `toolchain go1.26.11`, which a 1.25 install switches to on its own |
| Wails CLI | v2.17.1 | `go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.1` — the newest v2. The older v2.9.2 CLI depends on `golang.org/x/tools@v0.17.0`, which does not compile on Go 1.24+ (`invalid array length -delta * delta` in `internal/tokeninternal`), so it cannot be the CLI of this toolchain |
| WebView2 | Evergreen runtime | present on Windows 10/11; required on the target machine |
| Node.js | not needed | the frontend is plain files, there is no bundler |

Building happens on Windows (`windows/amd64`). The Go packages themselves also
compile and test on macOS and Linux, which is what CI uses for the unit tests;
only `internal/shortcut` and `internal/shell` have Windows specific files.

## First build

```bash
go mod tidy
go test ./internal/... ./cmd/...
wails build -platform windows/amd64
```

`go.sum` is not committed with this source drop, so `go mod tidy` has to run once
to resolve and checksum the dependencies. That is also why both workflows run it
before anything else.

Output: `build/bin/NebulaInstaller.exe`.

## Verifying locally, without Actions minutes

`scripts/verify-locally.ps1` runs what the workflows run — `go mod tidy`,
`go vet`, `go test`, the distribution server build, the Wails CLI, the Windows
build, the skins tests when a MySQL DSN is given, `govulncheck` and `gitleaks`
when they are installed — and prints PASS, FAIL or SKIP for each step. It needs
no Actions minutes and deploys nothing:

```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\verify-locally.ps1 -Root ..
```

`-Root` is the folder holding `Nebula-Installer`, `Nebula-Launcher` and
`Nebula-Client`; it defaults to one level above this repository. A step whose
tool is missing is printed as SKIP, never as PASS, and the summary exits
non-zero when a step that ran failed or when a required step could not run.

Two switches make the same script usable from the window. `-Plan` prints the
step list as JSON and runs nothing; `-Only <id>` runs one step. That is the
whole contract with `internal/localcheck`: it asks for the plan, runs the script
and reads the `=== <id>`, `--- PASS: <id>`, `--- FAIL: <id> (exit N)` and
`--- SKIP: <id>` markers the script prints. A step added to the script appears
in the window with no second list to keep in step.

In the installer those checks are the **Verification** screen: `Проверка` on the
welcome screen, or in the maintenance screen. It shows the plan, runs one step
or every step, streams the script's own output and prints the counts. A step
that did not run stays "not run" or "skipped" — it is never drawn as passed.
`Скрипт` reveals the script, `Папка…` points the window at another checkout for
a build that was not started from one, and every line is also appended to
`installer.log`.

## Development

```bash
wails dev
```

Because `frontend:build` is empty in `wails.json`, Wails serves the embedded
files directly. Editing `frontend/dist/*` and reloading the window (`Ctrl+R`) is
the whole loop; there is no watch task to run.

The same `frontend/dist/index.html` can be opened in a normal browser. Without
the Wails bindings `app.js` switches to a small mock, so every screen (setup,
progress, success, error) is reachable for design review.

## Release build

```bash
wails build -platform windows/amd64 -ldflags "-s -w"
```

Stripping symbols takes the binary from roughly 12 MB to 9 MB. If you host the
manifest somewhere other than the default, inject it at build time instead of
editing the source:

```bash
wails build -platform windows/amd64 \
  -ldflags "-s -w -X github.com/nebula-client/installer/internal/config.ManifestURL=https://cdn.example.net/stable/manifest.json"
```

A development build, which may skip signature verification and read a public key
from the environment, is built with the `dev` tag:

```bash
wails build -tags dev -ldflags "-X github.com/nebula-client/installer/internal/config.DevMode=true"
```

Never ship a `dev` build: `keys.Resolve` only honours `NEBULA_RELEASE_PUBKEY`
when the `dev` tag is present, and `SkipSignature` is refused otherwise.

## Logo and window icon

The interface uses one file, `frontend/dist/logo.svg`:

* title bar on the first two screens — 18 px high;
* installation screen — 104 px high, centred.

It is drawn with `object-fit: contain`, so it is never stretched or cropped.
The file is the product's vector mark on a transparent background, the same
mark Nebula-Launcher and Nebula Client draw; no raster copy is kept beside it.

`wails build` reads two Windows resources, both generated from that same SVG by
`cmd/nebula-icon`:

* `build/appicon.png` — the 256 px raster of the mark.
* `build/windows/icon.ico` — the sizes Windows asks for (16, 24, 32, 48, 64, 128,
  256), written by `cmd/nebula-icon`. Without it the EXE keeps the default Wails
  icon, which is why CI runs
  `go run ./cmd/nebula-brandicon -verify-pe build/bin/NebulaInstaller.exe` after
  the build and fails when the executable carries no icon resources.
* `build/windows/info.json` — product name, version and copyright shown in
  Explorer's file properties.

Generate both before a local build:

```bash
go run ./cmd/nebula-icon -src frontend/dist/logo.svg -out build/windows/icon.ico
go run ./cmd/nebula-icon -src frontend/dist/logo.svg -out build/appicon.png
```

## Code signing

An unsigned EXE triggers SmartScreen. With an Authenticode certificate:

```powershell
signtool sign /fd SHA256 /tr http://timestamp.digicert.com /td SHA256 `
  /f certificate.pfx /p $env:CERT_PASSWORD build\bin\NebulaInstaller.exe
```

In CI, store the certificate as a base64 secret and import it before the same
`signtool` call; keep the password in a separate secret. Add the step to
`.github/workflows/release.yml` between the build and the checksum step.

## Release preflight

`.github/workflows/release-preflight.yml` runs everything `release.yml` does
except publishing: the version agreed by `internal/config` and `wails.json`, the
production manifest address, `wails build` with the project's own icon, the
checksum, and the check that the icon inside the executable is the Nebula mark. It
runs on every pull request and carries read-only permissions, so it cannot create
a release, move a tag or read a signing key. Its last step prints what it skipped.

## Tests

```bash
go test ./internal/... ./cmd/...   # all packages
go test -race ./internal/...       # as CI runs it
go vet ./internal/... ./cmd/...
```

The root package is left out on purpose: it is the Wails GUI, and linking it on
Linux or macOS needs GTK/WebKit development headers. The Windows job compiles it
on every push, which is the platform that matters.

The tests need no network access: the HTTP and TLS servers they use are in
process (`net/http/httptest`). They do write into the OS temp directory, which is
what the installer does anyway.

Useful targets:

```bash
go test ./internal/archive -run TestSecureJoin -v
go test ./internal/installer -run TestInstallThenReinstall -v
go test ./internal/pack -run TestZipIsReproducible -v
```

## Frontend notes

* Everything is embedded with `//go:embed all:frontend/dist`, so adding a file
  needs a rebuild of the Go binary.
* No frameworks, no transpiler, no `node_modules`. `app.js` is an IIFE that
  talks to `window.go.main.App` and `window.runtime.EventsOn`.
* Strings live in the `I18N` object at the top of `app.js` (English and Russian,
  selected from `navigator.language`). Adding a language is one object.
* The Verification screen draws only what `verify:line`, `verify:step` and
  `verify:done` say. There is no second list of checks in JavaScript, and no
  chip is ever set without an event: a step that did not run stays unverified.
