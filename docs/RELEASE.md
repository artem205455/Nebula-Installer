# Release pipeline and GitHub Actions setup

The pipeline is two workflows:

* `.github/workflows/ci.yml` — unit tests on Linux, a Windows build on every push
  and pull request.
* `.github/workflows/release.yml` — on a `v*` tag (or manual dispatch): tests,
  builds the installer, packs the payload, signs the manifest, re-verifies it and
  publishes everything.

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

## 3. Configure the repository

Settings → Secrets and variables → Actions:

| Kind | Name | Value |
| --- | --- | --- |
| Secret | `NEBULA_SIGNING_KEY` | contents of `keys/nebula-release-1.key` (the whole line) |
| Variable | `NEBULA_RELEASE_PUBKEY` | contents of `keys/nebula-release-1.pub` |
| Variable | `RELEASES_REPO` | optional, e.g. `nebula-client/releases` |
| Secret | `RELEASES_TOKEN` | optional PAT with `contents: write` on `RELEASES_REPO` |

`RELEASES_REPO` exists because the source repository is private while installers
need public HTTPS. The usual arrangement is a small public repository that holds
nothing but releases. Leave both unset to publish into the current repository —
that only works if it is public.

If `NEBULA_RELEASE_PUBKEY` is not set, the "verify" step prints a warning and
skips instead of failing the build.

## 4. Point the installer at the manifest

`internal/config/config.go`:

```go
var ManifestURL = "https://releases.nebula-client.net/stable/manifest.json"
```

Two workable hosting options:

* **GitHub releases** (no CDN, no server):
  `https://github.com/<owner>/<releases-repo>/releases/latest/download/manifest.json`
  — always resolves to the newest release's manifest asset.
* **Your own CDN**: upload `manifest.json` to a fixed `stable/` path each release.
  Keep its cache lifetime short (a minute or two) so clients see releases quickly.

Rebuild the installer whenever this URL changes.

## 5. Put the payload in place

`payload/` is what actually gets installed: the launcher executable plus the game
files. Options:

* a monorepo checkout where the client build writes into `payload/`,
* a `scripts/build-payload.sh` that is executed automatically by the workflow
  before packing,
* a separate client repository whose CI artifact is downloaded into `payload/`
  (replace the "Build payload" step with `actions/download-artifact`).

Constraints: no symlinks, no `.git`, no logs; `Nebula.exe` (or whatever the
manifest's `entrypoint` names) must sit at the archive root. See
`payload/README.md`.

## 6. Cut a release

```bash
git tag v1.4.2
git push origin v1.4.2
```

or run the workflow manually with the version and notes filled in.

The workflow then:

1. runs the tests,
2. builds `NebulaInstaller.exe`,
3. packs `payload/` into `dist/nebula-client-1.4.2.zip` (reproducible: pinned
   timestamps, lexical order),
4. writes and signs `dist/manifest.json` with `NEBULA_SIGNING_KEY`,
5. re-verifies signature and archive digest,
6. publishes the archive, the manifest, the installer and its `.sha256`.

## 7. Verify a release by hand

```bash
go run ./cmd/nebula-release verify \
  -manifest dist/manifest.json \
  -package dist/nebula-client-1.4.2.zip \
  -pubkey keys/nebula-release-1.pub
```

Anyone can do this with only the public key. That is the point of signing the
canonical payload rather than the file on disk: the bytes that are signed are
fully described in `docs/SIGNING.md`.

## Key rotation

1. `nebula-release keygen -key-id nebula-release-2`, keeping the old key.
2. Embed the new public key **and keep the old one** in `internal/keys/keys.go`.
3. Ship an installer with both keys.
4. Start signing new manifests with `key_id: nebula-release-2`.
5. Remove the old id once no supported installer depends on it.

## Forbidden by design

* A GitHub token, PAT or any credential inside the source or the EXE. The
  installer performs anonymous GETs over public HTTPS and has no other identity.
* Signing on a developer laptop with an unbacked-up key: CI is the only place the
  key is decrypted, from a secret.
* Publishing a `dev`-tagged build. `SkipSignature` is refused outside dev builds,
  so such a build is only a hazard to its builder.
