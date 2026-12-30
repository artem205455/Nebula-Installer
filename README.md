# Nebula Installer — Windows

## Supported and tested operating systems

**Supported:** Windows 10 x64, Windows 11 x64.

**Tested:** Windows 11 x64 only.

Windows 10 x86 (32-bit) is **not supported**. The installer and the launcher are
Wails v2 applications, and Wails v2 ships only `windows/amd64` and `windows/arm64`
targets — there is no `windows/386` build. Because the launcher is mandatory,
32-bit Windows cannot run the product. This is a technical limit, not a decision
to drop features; the installer refuses a 32-bit launcher package before writing
it to disk (`internal/pearch`, `internal/platform`). The precise reasoning is in
[docs/PLATFORMS.md](docs/PLATFORMS.md).

The installer for **Nebula Launcher**: a small, self-contained Wails application.
It puts `Nebula.exe` on disk, creates the shortcut and stops there.

It is a real installer, not a mock-up. It fetches the launcher's signed manifest
over HTTPS, verifies the Ed25519 signature, downloads the package, checks its
SHA-256, unpacks it with zip-slip and zip-bomb protection, commits it into the
chosen folder, writes an installation record and creates a desktop shortcut. Every
step reports real progress and can be cancelled.

It does **not** install the client, Java, Minecraft, Forge or a single game
library. The launcher does all of that, and updates the client itself.

```
+--------------------- 430 x 520, frameless ---------------------+
|  [logo] NEBULA                                    -    x       |
|                                                                 |
|                                                                 |
|                                                    [ Далее ]    |
+-----------------------------------------------------------------+
```

Five screens for the installation, and one for verification:

1. **splash** — the mark alone on the dark surface while the backend answers, then
   a fade into the first screen. It reports no progress, because none exists yet.
2. **welcome** — the product name, one line about what gets installed, Next.
3. **settings** — the install folder with Browse, one "Create a desktop
   shortcut" checkbox, and Start installation. The folder is resolved, created
   and write-probed before anything is downloaded.
4. **installing** — the mark centred, the current stage, the progress bar and the
   percentage, all fed by the real installation progress; Cancel stops the run.
5. **done / error** — "Готово" with Logs, Play (only when the backend confirms a
   launcher it can start) and Close; failures show a plain message with the log
   one click away and a way back to retry.
6. **verification** — `Проверка`: the repository's own checks, run from the
   window. The plan is `scripts/verify-locally.ps1 -Plan`, a run is the script
   itself, and every step shows the script's own PASS, FAIL or SKIP. A step that
   did not run is never drawn as passed.

## What works today

| Requirement | Where |
| --- | --- |
| Install folder selection, created on demand | `app.go`, `internal/paths` |
| Folder preflight (path, creation, write access) before the download | `internal/installer`, `app.go` |
| Download of the stable release with real progress | `internal/download` |
| Resumed downloads (`Range`, `ETag`, `Last-Modified`) | `internal/download` |
| SHA-256 verification of the downloaded bytes | `internal/verify`, `internal/installer` |
| Ed25519 signature verification of the manifest | `internal/manifest`, `internal/keys`, `internal/verify` |
| Safe extraction (traversal, devices, symlinks, bombs) | `internal/archive` |
| Network error handling with bounded retries | `internal/download` |
| Free space checked on both volumes before the download | `internal/paths`, `internal/installer` |
| Temp file cleanup, including leftovers from a crash | `internal/installer`, `internal/paths` |
| Desktop **and** Start menu shortcuts | `internal/shortcut`, `internal/installer` |
| Smart detection of an existing installation | `internal/installer`, `internal/paths` |
| Inspection, diagnostics and repair | `internal/installer` |
| Removal, the Apps & features entry, deferred self-deletion | `internal/installer`, `internal/uninstall` |
| Installer self-update with a verified download | `internal/selfupdate`, `internal/releaseserve` |
| The repository's checks, run from the window | `scripts/verify-locally.ps1`, `internal/localcheck` |
| The Windows icon, generated from the mark and verified inside the EXE | `cmd/nebula-brandicon`, `internal/brandicon` |
| Optional AES-256-GCM sealed packages | `internal/cryptogcm` |
| Release packing, signing and verification tool | `cmd/nebula-release`, `internal/pack` |
| CI and release pipeline | `.github/workflows/` |

Nothing in the UI thread blocks: `Start` returns immediately and the work runs in
a goroutine that talks to the frontend through Wails events.

## Maintaining an installation

The welcome screen has an **Installation** button that opens the maintenance
screen. Everything there calls the same backend the installation does; there is
no button without a handler.

| Action | What it does |
| --- | --- |
| Detection | `installer.DetectExisting` lists the folder a previous run recorded, the default one and `Program Files`, and ranks them: a launchable installation first, then a folder that only has a record, then folders that were merely considered. |
| Diagnostics | `installer.Inspect` reports what is wrong — a missing launcher, fewer files than the record names, another channel, no write access — together with the folder, the version, the file counts and the free space. It never fails because of what it finds: that state is what repair is for. |
| Repair | `installer.Repair` runs the installation again with one precondition: the folder must already hold something that belongs to Nebula. Progress, cancellation and errors are the installation's own. |
| Remove | `installer.Uninstall` deletes the shortcuts, the Apps & features entry and the files, and refuses a folder with no trace of Nebula so a mistyped path cannot empty a drive. The dialog offers to keep the installation files; the launcher's settings live outside that folder and are never touched either way. |
| Installer update | `selfupdate.Check` reads `/installer/stable/installer-info.json` from the distribution server; the update button downloads the published installer, verifies its SHA-256 and starts it. |
| Verification | `scripts/verify-locally.ps1` runs what the workflows run without spending Actions minutes — `go mod tidy`, `go vet`, `go test`, the server build, the Wails builds, the skins tests when `SKINS_TEST_DSN` is set, `govulncheck` and `gitleaks`. The window asks the script for its plan, runs the script and streams its output; a step that did not run is shown as skipped, never as passed. |

The installer never replaces its own running executable: Windows refuses that,
and a half-written installer is worse than an old one. The verified file is
started as a new process, so a failed download or a failed start leaves the
existing installation untouched. A partial download resumes where it stopped,
because the downloader keeps `<file>.part` next to its ETag and `Last-Modified`.

`--uninstall` performs the same removal without a window. That is the command the
Apps & features entry points at, which is why no second uninstaller binary has to
ship; when a file inside the folder cannot be deleted (the running installer was
copied there), a hidden helper waits for this process to exit and finishes the
job.

## The icon in the executable

`frontend/dist/logo.svg` is the mark, and it is the only source of the artwork.
Its curves, gradient stops and strokes are the product's own vector, the same
mark Nebula-Launcher and Nebula Client draw. `cmd/nebula-icon` reads it — the
raster is the SVG itself, never a redrawn copy — and writes:

* `build/appicon.png`, the 256 px raster of the mark, which is the Wails
  application icon;
* `build/windows/icon.ico` with 16, 24, 32, 48, 64, 128 and 256 px frames, scaled
  from that raster with an area filter that keeps the proportions and the
  transparency. That is where `wails build` picks up the Windows icon used by
  the EXE, Explorer, the taskbar, the window title and every shortcut.

CI generates both before the build, and after the build runs
`go run ./cmd/nebula-brandicon -verify-pe build/bin/NebulaInstaller.exe`. That
command parses the PE resource directory and fails unless the executable carries
an icon group and its images, so a build that only shows the mark inside the
window cannot pass. The release workflow does the same before publishing.

## The three repositories

Nebula is one product built from three independent repositories, and this one owns
only the first step:

| Component | Owns |
| --- | --- |
| **Nebula Installer** (this repository) | folder selection and preflight, the launcher's signed manifest, the download, SHA-256, safe extraction, the commit, the installation record, the shortcut, reinstall and repair |
| **Nebula Launcher** | installing and updating the client from its own signed manifest, the file check, Java 8, preparing Minecraft 1.8.9 Forge, the argument list, starting and stopping the game, its own updates |
| **Nebula Client** | the game interface: main menu, ClickGUI, HUD, profiles, settings, and its own file check |

The contract between them — versions, the two manifests, the two key ids, the
install folder, the game directory, the client record and the update rules — is
written down in [Nebula-Launcher/docs/CONTRACT.md](https://github.com/artem205455/Nebula-Launcher/blob/main/docs/CONTRACT.md).
This repository's copy of the pieces it produces is
[docs/MANIFEST.md](docs/MANIFEST.md) and [docs/SIGNING.md](docs/SIGNING.md).


## What still needs external infrastructure

These are integration points, deliberately isolated:

1. **Distribution server and website.** One Go process serves the embedded site,
   the installer, the launcher and the client: `/` is the page, `/api` lists the
   routes, `/healthz` reports the configuration. The public addresses are
   `https://nebula.xyz.ci` and `https://installer.nebula.xyz.ci`; the process
   listens on one local port (`LISTEN`) and `WEB_LISTEN` is optional, for a proxy
   that wants the site on its own local address. The private GitHub PAT is
   read-only and remains on the server. See [server/README.md](server/README.md)
   and [server/PLUGGED-HOST.md](server/PLUGGED-HOST.md).
2. **Signing keys.** `internal/keys/keys.go` ships an empty keyring on purpose.
   Generate the launcher key with `nebula-release keygen -key-id launcher-release-1`
   and paste the public key in — here **and** in the launcher, which verifies the
   same document. Until then the installer refuses to install anything, with a
   clear message. A release without a real key is not a release.
3. **Code signing certificate.** The EXE is unsigned, so Windows SmartScreen will
   warn on first run. Buy a certificate and sign `NebulaInstaller.exe` in the
   release workflow (see `docs/BUILD.md`).


## Layout

```
.
├── main.go                      Wails bootstrap, window and asset embedding
├── app.go                       UI boundary: bound methods, events, state
├── wails.json                   Wails project config (no Node build step)
├── frontend/dist/               Hand written HTML/CSS/JS, embedded as is
│   ├── index.html               Splash, welcome, settings, installing, done, error, verification
│   ├── styles.css               Dark graphite surface, the site's blue accents
│   ├── app.js                   Bindings, events, i18n (ru/en), design mock
│   └── logo.svg                 The Nebula mark, the product's own vector
├── internal/
│   ├── archive/                 Safe zip extraction
│   ├── config/                  Constants and build-time overridable defaults
│   ├── cryptogcm/               AES-256-GCM container (chunked, streaming)
│   ├── download/                HTTPS download, retries, progress
│   ├── installer/               Orchestration, install record, error codes
│   ├── keys/                    Embedded Ed25519 public keyring
│   ├── localcheck/               The verification script, run from the window
│   ├── logx/                    Rotated log file
│   ├── manifest/                Manifest model, validation, canonical payload
│   ├── pack/                    Reproducible release archive
│   ├── paths/                   Folders, path normalisation, temp sweeping
│   ├── shell/                   Open folder / launch the launcher
│   ├── shortcut/                Desktop .lnk via WScript.Shell
│   ├── signing/                 Ed25519 key parsing and signing
│   ├── verify/                  SHA-256 and Ed25519 verification
│   └── version/                 Semver parsing and comparison
├── cmd/nebula-release/          keygen / pack / manifest / build / verify
├── docs/                        Build, release, signing, manifest docs
├── payload/                     Input for the launcher archive
├── scripts/verify-locally.ps1   The checks the Verification screen runs
└── .github/workflows/           CI and release pipelines
```

## Build

Requirements: Go 1.25.13+, the Wails v2 CLI (`v2.17.1`), WebView2 runtime on the
target machine. No Node.js: the frontend is plain files in `frontend/dist`,
already embedded.

```bash
go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.1
go mod tidy

go test ./internal/... ./cmd/...   # unit + integration tests, no network needed
wails dev                          # live development window

# The EXE icon comes from the mark; wails build reads it from build/.
go run ./cmd/nebula-icon -src frontend/dist/logo.svg -out build/windows/icon.ico
go run ./cmd/nebula-icon -src frontend/dist/logo.svg -out build/appicon.png
wails build -platform windows/amd64
# -> build/bin/NebulaInstaller.exe, with the Nebula icon inside the PE

go run ./cmd/nebula-brandicon -verify-pe build/bin/NebulaInstaller.exe
```

The root package is the Wails GUI itself, so it is compiled on Windows (or on
Linux/macOS with GTK/WebKit development headers installed). Everything under
`internal/` and `cmd/` builds and tests anywhere.

Details, including how to produce a signed release build, are in
[docs/BUILD.md](docs/BUILD.md).

## Release

This repository publishes the installer, and nothing else:

```bash
git tag v1.0.0 && git push origin v1.0.0
```

The workflow builds `NebulaInstaller.exe` with the launcher manifest URL baked in
(`LAUNCHER_MANIFEST_URL`, defaulting to the production address) and publishes it
with its `.sha256` into this repository's own private `installer-stable` release.
`nebula-server` serves that file at
`https://installer.nebula.xyz.ci/installer/stable/NebulaInstaller.exe`.

The launcher and the client are released by their own workflows in their own
repositories (tags `launcher-v*` and `client-v*`), so each component ships without
waiting for the others. `cmd/nebula-release` is still the tool they use to sign
their manifests, which is why one implementation of the format exists; see
[docs/RELEASE.md](docs/RELEASE.md) and [docs/MANIFEST.md](docs/MANIFEST.md).

To sign a release by hand:

```bash
go run ./cmd/nebula-release build \
  -src payload -out dist -component launcher -version 1.0.0 \
  -entrypoint Nebula.exe -base-url https://…/launcher-stable \
  -key-env LAUNCHER_SIGNING_KEY -key-id launcher-release-1
```


## Security model

The chain of trust is short and every link is a standard primitive:

```
embedded Ed25519 public key
        │  verifies
        ▼
manifest signature  ──►  package SHA-256  ──►  downloaded bytes
                                                  │ (optional)
                                                  ▼
                                      AES-256-GCM authentication
                                                  │
                                                  ▼
                                     sandboxed extraction into .nebula-staging
```

* No GitHub token, API key or secret exists anywhere in the source or the EXE.
  The installer only reads a public HTTPS URL.
* HTTPS is enforced by the downloader itself, not only by the manifest validator.
* Archive entries are validated before disk access: `..`, absolute paths, drive
  letters, UNC paths, NTFS alternate data streams, reserved device names,
  trailing dots/spaces, symlinks and over-long paths are all refused.
* Extraction also refuses to follow a symbolic link or junction that already
  exists inside the install folder, so a link planted there cannot redirect a
  package outside it.
* The downloader rejects a response whose announced length differs from the
  signed manifest, and any transfer encoding that would change the bytes it
  hashes, before the transfer starts.
* The installer will not commit into a folder that already holds files it did not
  install: a foreign folder has to be empty, and a Nebula installation is
  recognised by its record or by the launcher the record names.
* Signature checks cannot be disabled in a release build: `SkipSignature` only
  works with `-tags dev` or a test build, and `keys` reads an environment
  override only under the `dev` build tag.
* No invented cryptography: `crypto/ed25519`, `crypto/sha256`, `crypto/aes`,
  `crypto/cipher`, `crypto/rand` only.

## Tests

```bash
go test ./internal/... ./cmd/...   # everything
go test -race ./internal/...       # as CI runs it
go test ./internal/installer -run TestInstallThenReinstall -v
```

The integration tests spin up a TLS server that serves a real archive and a
really signed manifest, then install into a temporary folder — including
reinstall, tampered package, wrong key, wrong channel and cancellation.

CI also runs the release tool end-to-end on a fixture payload: it writes the
checksum manifest, packs, signs with a key generated for that run only, verifies
the result, and checks that a payload missing a required file is refused. The key
is a throwaway and nothing is published — it proves the pipeline, not a release.


## License

Apache License 2.0 — see [LICENSE](LICENSE).
