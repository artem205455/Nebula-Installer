# Nebula Client — Windows Installer

The installer for Nebula Client: a small, self-contained Wails application that
installs the Minecraft 1.8.9 Forge based client safely.

It is a real installer, not a mock-up. It fetches a signed release manifest over
HTTPS, verifies the Ed25519 signature, downloads the package, checks its SHA-256,
unpacks it with zip-slip and zip-bomb protection, commits it into the chosen
folder, writes an installation record and creates a desktop shortcut. Every step
reports real progress and can be cancelled.

```
+--------------------- 430 x 520, frameless ---------------------+
|  [logo] NEBULA                                    -    x       |
|                                                                 |
|                                                                 |
|                                                    [ Далее ]    |
+-----------------------------------------------------------------+
```

Three screens, nothing else:

1. **welcome** — the Nebula mark in the top-left corner and a Next button.
2. **settings** — the install folder with Browse, one "Create a desktop
   shortcut" checkbox, and Start installation. The folder is resolved, created
   and write-probed before anything is downloaded.
3. **installing** — the mark centred, the progress bar and the percentage, both
   fed by the real installation progress; then a short "done" state, or a
   message with the log one click away.

## What works today

| Requirement | Where |
| --- | --- |
| Install folder selection, created on demand | `app.go`, `internal/paths` |
| Folder preflight (path, creation, write access) before the download | `internal/installer`, `app.go` |
| Download of the stable release with real progress | `internal/download` |
| SHA-256 verification of the downloaded bytes | `internal/verify`, `internal/installer` |
| Ed25519 signature verification of the manifest | `internal/manifest`, `internal/keys`, `internal/verify` |
| Safe extraction (traversal, devices, symlinks, bombs) | `internal/archive` |
| Network error handling with bounded retries | `internal/download` |
| Temp file cleanup, including leftovers from a crash | `internal/installer`, `internal/paths` |
| Desktop shortcut | `internal/shortcut` |
| Reinstall / repair over an existing installation | `internal/installer` |
| Optional AES-256-GCM sealed packages | `internal/cryptogcm` |
| Release packing, signing and verification tool | `cmd/nebula-release`, `internal/pack` |
| Payload checksum manifest over the whole installed tree | `internal/filemanifest`, `nebula-release filemanifest` |
| CI and release pipeline | `.github/workflows/` |

Nothing in the UI thread blocks: `Start` returns immediately and the work runs in
a goroutine that talks to the frontend through Wails events.

## The three repositories

Nebula is one product built from three independent repositories, and this one owns
the installation:

| Component | Owns |
| --- | --- |
| **Nebula Installer** (this repository) | folder selection and preflight, the signed manifest, the download, SHA-256, safe extraction, the commit, the installation record, the shortcut, reinstall and repair |
| **Nebula Launcher** | reading the installation, the file check, Java 8, preparing Minecraft 1.8.9 Forge, the argument list, starting and stopping the game, applying a signed update |
| **Nebula Client** | the game interface: main menu, ClickGUI, HUD, profiles, settings, and its own runtime file check |

The contract between them — versions, the install tree, `install.json`,
`nebula-files.json`, the release manifest, the signature and the update rules — is
written down in [Nebula-Launcher/docs/CONTRACT.md](https://github.com/artem205455/Nebula-Launcher/blob/main/docs/CONTRACT.md)
and, for the install folder specifically, in
[Nebula-Client/docs/INSTALL-LAYOUT.md](https://github.com/artem205455/Nebula-Client/blob/main/docs/INSTALL-LAYOUT.md).
This repository's copy of the pieces it produces is
[docs/MANIFEST.md](docs/MANIFEST.md) and [docs/SIGNING.md](docs/SIGNING.md).


## What still needs external infrastructure

These are integration points, deliberately isolated:

1. **Release host.** `internal/config/config.go` has `ManifestURL`, defaulting to
   this repository's newest GitHub release. The workflows override it from the
   `MANIFEST_URL` repository variable with `-ldflags`, so point that at your CDN or
   at `https://github.com/<owner>/<repo>/releases/latest/download/manifest.json`.
   Nothing else changes.
2. **Signing key.** `internal/keys/keys.go` ships an empty keyring on purpose.
   Generate a key pair with `nebula-release keygen` and paste the public key in —
   into this repository **and** into the launcher, which verifies the same
   manifests. Until then neither installs nor updates anything, with a clear
   message. This is the one requirement that cannot be worked around: a release
   without a real key is not a release.
3. **Source access token.** The release workflow builds the launcher and the
   client from their own repositories, so it needs `NEBULA_SOURCE_TOKEN` — a PAT
   with read access to those two private repositories. Without it the release job
   stops and says so; it never substitutes a placeholder payload.
4. **Code signing certificate.** The EXE is unsigned, so Windows SmartScreen will
   warn on first run. Buy a certificate and sign `NebulaInstaller.exe` in the
   release workflow (see `docs/BUILD.md`).


## Layout

```
.
├── main.go                      Wails bootstrap, window and asset embedding
├── app.go                       UI boundary: bound methods, events, state
├── wails.json                   Wails project config (no Node build step)
├── frontend/dist/               Hand written HTML/CSS/JS, embedded as is
│   ├── index.html               Three screens: welcome, settings, installing
│   ├── styles.css               Dark surface, blue accent from the mark
│   ├── app.js                   Bindings, events, i18n (ru/en), design mock
│   ├── logo.png                 The Nebula mark (add the exported file here)
│   └── logo.svg                 Fallback mark, used until logo.png exists
├── internal/
│   ├── archive/                 Safe zip extraction
│   ├── config/                  Constants and build-time overridable defaults
│   ├── cryptogcm/               AES-256-GCM container (chunked, streaming)
│   ├── download/                HTTPS download, retries, progress
│   ├── filemanifest/            nebula-files.json over an assembled payload
│   ├── installer/               Orchestration, install record, error codes
│   ├── keys/                    Embedded Ed25519 public keyring
│   ├── logx/                    Rotated log file
│   ├── manifest/                Manifest model, validation, canonical payload
│   ├── pack/                    Reproducible release archive
│   ├── paths/                   Folders, path normalisation, temp sweeping
│   ├── shell/                   Open folder / launch client
│   ├── shortcut/                Desktop .lnk via WScript.Shell
│   ├── signing/                 Ed25519 key parsing and signing
│   ├── verify/                  SHA-256 and Ed25519 verification
│   └── version/                 Semver parsing and comparison
├── cmd/nebula-release/          keygen / filemanifest / pack / manifest / build / verify
├── docs/                        Build, release, signing, manifest docs
├── payload/                     Input for the release archive
└── .github/workflows/           CI and release pipelines
```

## Build

Requirements: Go 1.22+, the Wails v2 CLI, WebView2 runtime on the target machine.
No Node.js: the frontend is plain files in `frontend/dist`, already embedded.

```bash
go install github.com/wailsapp/wails/v2/cmd/wails@v2.9.2
go mod tidy

go test ./internal/... ./cmd/...   # unit + integration tests, no network needed
wails dev                          # live development window
wails build -platform windows/amd64
# -> build/bin/NebulaInstaller.exe
```

The root package is the Wails GUI itself, so it is compiled on Windows (or on
Linux/macOS with GTK/WebKit development headers installed). Everything under
`internal/` and `cmd/` builds and tests anywhere.

Details, including how to produce a signed release build, are in
[docs/BUILD.md](docs/BUILD.md).

## Release

```bash
# one-time
go run ./cmd/nebula-release keygen -out keys -key-id nebula-release-1
# paste the printed public key into internal/keys/keys.go (and into the launcher), then

# every release: assemble the payload first, checksums second
go run ./cmd/nebula-release filemanifest -src payload -client 1.0.0 \
  -require "Nebula.exe,mods/NebulaClient-1.0.0.jar"
go run ./cmd/nebula-release build \
  -src payload -out dist -version 1.0.0 -channel stable \
  -base-url https://example.invalid/releases/download/v1.0.0 \
  -key-env NEBULA_SIGNING_KEY
```

That produces `dist/nebula-client-1.0.0.zip` and a signed `dist/manifest.json`.
Serve the zip and the manifest; the installer does the rest. `filemanifest` runs
**after** the launcher's and the client's files are in `payload/`, because it
describes the installed tree and would otherwise leave the launcher out. See
[docs/RELEASE.md](docs/RELEASE.md) for the GitHub Actions setup and
[docs/MANIFEST.md](docs/MANIFEST.md) for both manifest formats.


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
