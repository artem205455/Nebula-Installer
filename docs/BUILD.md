# Building

## Requirements

| Tool | Version | Notes |
| --- | --- | --- |
| Go | 1.22 or newer | the module targets 1.22 |
| Wails CLI | v2.9.2 | `go install github.com/wailsapp/wails/v2/cmd/wails@v2.9.2` |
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

The interface uses one file, `frontend/dist/logo.png`:

* title bar on the first two screens — 18 px high;
* installation screen — 104 px high, centred.

It is drawn with `object-fit: contain`, so it is never stretched or cropped
whatever its aspect ratio. The file is the project's own PNG on a transparent
background; `logo.svg` no longer exists in the repository.

`wails build` reads two Windows resources, both taken from that same PNG:

* `build/appicon.png` — the original PNG, copied unchanged by the build.
* `build/windows/icon.ico` — the sizes Windows asks for (16, 24, 32, 48, 64, 128,
  256), written by `cmd/nebula-icon`. Without it the EXE keeps the default Wails
  icon, which is why CI runs
  `go run ./cmd/nebula-brandicon -verify-pe build/bin/NebulaInstaller.exe` after
  the build and fails when the executable carries no icon resources.
* `build/windows/info.json` — product name, version and copyright shown in
  Explorer's file properties.

Generate both before a local build:

```bash
go run ./cmd/nebula-icon -src frontend/dist/logo.png -out build/windows/icon.ico
cp frontend/dist/logo.png build/appicon.png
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
