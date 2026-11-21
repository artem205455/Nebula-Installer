# Release pipeline and GitHub Actions setup

The pipeline is two workflows:

* `.github/workflows/ci.yml` — `test` (vet, unit and integration tests, and a
  release-tool self-test signed with a throwaway key that is never published) and
  `build` (the Windows installer), on every push and pull request.
* `.github/workflows/release.yml` — on a `v*` tag (or manual dispatch): tests,
  builds the installer, builds the launcher and the client **from their own
  repositories**, assembles the payload, writes the payload checksum manifest over
  the whole tree, packs, signs, re-verifies and publishes everything.

## 1. Generate the signing key (once)

```bash
go run ./cmd/nebula-release keygen -out keys -key-id nebula-release-1
```

This writes:

* `keys/nebula-release-1.key` — base64 Ed25519 seed. **Never commit it.**
  `.gitignore` already excludes `*.key`.
* `keys/nebula-release-1.pub` — the public key to embed.

Back the private key up somewhere offline. If it is lost, every installer that is
already in the wild can no longer verify new releases, and you have to ship a new
key id (the keyring supports several at once for exactly this case).

## 2. Embed the public key

Edit `internal/keys/keys.go`:

```go
var Keyring = map[string]string{
	"nebula-release-1": "mB0Zq…the base64 from keys/nebula-release-1.pub…",
}
```

Commit that change. The private key never enters the repository.

The same public key goes into `Nebula-Launcher/internal/keys/keys.go`, because
the launcher verifies the same manifests. Both keyrings ship empty, and a build
with an empty keyring refuses to install or update anything — that is the
intended behaviour, not a missing feature.

## 3. Configure the repository

Settings → Secrets and variables → Actions:

| Kind | Name | Value |
| --- | --- | --- |
| Secret | `NEBULA_SIGNING_KEY` | contents of `keys/nebula-release-1.key` (the whole line) |
| Variable | `NEBULA_RELEASE_PUBKEY` | contents of `keys/nebula-release-1.pub` |
| Variable | `MANIFEST_URL` | public https URL of `stable/manifest.json`, e.g. `https://github.com/artem205455/Nebula-Installer/releases/latest/download/manifest.json` |
| Secret | `NEBULA_SOURCE_TOKEN` | a PAT that can read `Nebula-Client` and `Nebula-Launcher` |
| Variable | `RELEASES_REPO` | optional, e.g. `nebula-client/releases` |
| Secret | `RELEASES_TOKEN` | optional PAT with `contents: write` on `RELEASES_REPO` |

`NEBULA_SOURCE_TOKEN` exists because the three repositories stay separate and both
of the others are private: the release builds their real sources rather than
trusting prebuilt binaries. A fine-grained token with **read** access to those two
repositories is enough. Without it the release job stops with a message saying so
— it does not fall back to a fabricated payload.

`RELEASES_REPO` exists because the source repository is private while installers
need public HTTPS. The usual arrangement is a small public repository that holds
nothing but releases. Leave both unset to publish into the current repository —
that only works if it is public.

`NEBULA_RELEASE_PUBKEY` is **required**: the release is re-verified against the
public half and is not published if it does not verify.

## 4. Point the installer at the manifest

`internal/config/config.go` carries the default:

```go
var ManifestURL = "https://github.com/artem205455/Nebula-Installer/releases/latest/download/manifest.json"
```

The `build` step of both workflows overrides it from the `MANIFEST_URL` variable
with `-ldflags`, so a release build always carries the URL it was published to and
the source stays readable.

Two workable hosting options:

* **GitHub releases** (no CDN, no server):
  `https://github.com/<owner>/<releases-repo>/releases/latest/download/manifest.json`
  — always resolves to the newest release's manifest asset.
* **Your own CDN**: upload `manifest.json` to a fixed `stable/` path each release.
  Keep its cache lifetime short (a minute or two) so clients see releases quickly.

## 5. The payload, and the order it is built in

`payload/` is the installed layout. The release workflow assembles it from the
three repositories, **in this order**, and the order is what makes the checksum
manifest correct:

```bash
# 1. launcher: Nebula.exe and the Forge profile
cd ../Nebula-Launcher
wails build -clean -platform windows/amd64
go run ./cmd/nebula-payload -exe build/bin/Nebula.exe -out <installer>/payload
#    -> payload/Nebula.exe
#    -> payload/versions/1.8.9-forge/1.8.9-forge.json

# 2. client: the release jar
cd ../Nebula-Client
gradle build && gradle nebulaPayload
cp build/payload/mods/NebulaClient-<version>.jar <installer>/payload/mods/

# 3. checksums over everything that is now in place
cd ../Nebula-Installer
go run ./cmd/nebula-release filemanifest \
  -src payload -client <version> -channel stable \
  -require "Nebula.exe,mods/NebulaClient-<version>.jar,versions/1.8.9-forge/1.8.9-forge.json"
#    -> payload/nebula-files.json

# 4. pack, sign, verify
go run ./cmd/nebula-release build -src payload -out dist -version <version> \
  -channel stable -base-url https://…/v<version> -key-env NEBULA_SIGNING_KEY
```

`filemanifest` fails when a required path is missing, so a release cannot be
signed with a payload that has no launcher or no client jar. Writing the manifest
before the launcher's files are in place is the mistake the ordering above exists
to prevent: it would describe an installation that never existed, and both the
client and the launcher would then report a correct installation as damaged.

Constraints: no symlinks, no `.git`, no logs; `Nebula.exe` (or whatever the
manifest's `entrypoint` names) must sit at the archive root.

## 6. Cut a release

```bash
git tag v1.0.0
git push origin v1.0.0
```

or run the workflow manually with the version and notes filled in. The version
must match the client's `gradle.properties`; the workflow checks that the jar the
client built is `NebulaClient-<version>.jar` and stops if it is not.

The workflow then:

1. runs the installer's tests,
2. builds `NebulaInstaller.exe`,
3. builds the launcher (Wails) and the client (JDK 8, Gradle 2.14.1),
4. assembles `payload/` and writes `nebula-files.json` over all of it,
5. packs `payload/` into `dist/nebula-client-<version>.zip` (reproducible: pinned
   timestamps, lexical order),
6. writes and signs `dist/manifest.json` with `NEBULA_SIGNING_KEY`,
7. re-verifies the signature with `NEBULA_RELEASE_PUBKEY` and checks that the
   archive really contains the launcher, the jar, the Forge profile and the
   checksum manifest,
8. publishes the archive, the manifest, the installer and its `.sha256`.

## 7. Verify a release by hand

```bash
go run ./cmd/nebula-release verify \
  -manifest dist/manifest.json \
  -package dist/nebula-client-1.0.0.zip \
  -pubkey keys/nebula-release-1.pub
```

Anyone can do this with only the public key. That is the point of signing the
canonical payload rather than the file on disk: the bytes that are signed are
fully described in `docs/SIGNING.md`.

## Key rotation

1. `nebula-release keygen -key-id nebula-release-2`, keeping the old key.
2. Embed the new public key **and keep the old one** in the installer's and the
   launcher's `keys` packages.
3. Ship an installer and a launcher that know both keys.
4. Start signing new manifests with `key_id: nebula-release-2`.
5. Remove the old id once no supported installer or launcher depends on it.

## Forbidden by design

* A GitHub token, PAT or any credential inside the source or the EXE. The
  installer performs anonymous GETs over public HTTPS and has no other identity.
  The one token the pipeline uses lives in Actions secrets and only ever reads the
  two source repositories.
* Signing on a developer laptop with an unbacked-up key: CI is the only place the
  key is decrypted, from a secret.
* Publishing a `dev`-tagged build. `SkipSignature` is refused outside dev builds,
  so such a build is only a hazard to its builder.
* Publishing an unsigned release. The release job stops when the key is missing;
  the throwaway key in the `test` workflow signs a fixture archive that is thrown
  away with the runner, and is clearly labelled as a self-test.

