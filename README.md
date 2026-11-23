# Nebula Installer — Windows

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

Five screens, nothing else:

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
| CI and release pipeline | `.github/workflows/` |

Nothing in the UI thread blocks: `Start` returns immediately and the work runs in
a goroutine that talks to the frontend through Wails events.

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
│   ├── index.html               Splash, welcome, settings, installing, done, error
│   ├── styles.css               Dark surface, the mark's violet accent (#8B5CF6)
│   ├── app.js                   Bindings, events, i18n (ru/en), design mock
│   └── logo.svg                 The Nebula mark, byte for byte the project's own
├── internal/
│   ├── archive/                 Safe zip extraction
│   ├── config/                  Constants and build-time overridable defaults
│   ├── cryptogcm/               AES-256-GCM container (chunked, streaming)
│   ├── download/                HTTPS download, retries, progress
│   ├── installer/               Orchestration, install record, error codes
│   ├── keys/                    Embedded Ed25519 public keyring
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
