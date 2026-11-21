# Releases

Three components, three independent releases, one public place to get them:

| Release | Workflow | Tag in the public repo | Assets |
| --- | --- | --- | --- |
| Launcher | `Nebula-Launcher/.github/workflows/release.yml` | `launcher-stable` | `nebula-launcher-<v>.zip`, `launcher-manifest.json` |
| Client | `Nebula-Client/.github/workflows/release.yml` | `client-stable` | `nebula-client-<v>.zip`, `client-manifest.json` |
| Installer | `Nebula-Installer/.github/workflows/release.yml` (this repository) | `installer-stable` | `NebulaInstaller.exe`, `.sha256` |

Each tag is stable and is updated in place (`--clobber`), so the URLs never
change and "the latest release" is never ambiguous between components:

```
https://github.com/<RELEASES_REPO>/releases/download/launcher-stable/launcher-manifest.json
https://github.com/<RELEASES_REPO>/releases/download/client-stable/client-manifest.json
https://github.com/<RELEASES_REPO>/releases/download/installer-stable/NebulaInstaller.exe
```

`RELEASES_REPO` must be **public**: the three source repositories are private, and
a player cannot authenticate to GitHub from the installer or the launcher.

The manifests are produced by this repository's `cmd/nebula-release`, which the
launcher's and the client's workflows check out with `NEBULA_SOURCE_TOKEN`. One
implementation of the format means the two readers cannot drift from the writer.

## 1. Generate the two signing keys (once)

```bash
go run ./cmd/nebula-release keygen -out keys -key-id launcher-release-1
go run ./cmd/nebula-release keygen -out keys -key-id client-release-1
```

Each writes a `.key` (base64 Ed25519 seed — never commit it; `.gitignore` already
excludes `*.key`) and a `.pub`.

Back both up offline. Losing a private key means the installed base can no longer
verify that component's new releases, and you have to ship a new key id; both
keyrings support several ids at once for exactly this case.

## 2. Embed the public keys

| Key | Goes into |
| --- | --- |
| `launcher-release-1` | `Nebula-Installer/internal/keys/keys.go` and `Nebula-Launcher/internal/keys/keys.go` |
| `client-release-1` | `Nebula-Launcher/internal/keys/keys.go` only |

Both keyrings ship empty, and a build with an empty entry refuses that component's
releases with a clear message instead of trusting an unsigned manifest. That is
the intended behaviour, not a missing feature.

## 3. Configure the repositories

**Nebula-Installer** (Settings → Secrets and variables → Actions):

| Kind | Name | Value |
| --- | --- | --- |
| Variable | `LAUNCHER_MANIFEST_URL` | public URL of `launcher-manifest.json` |
| Variable | `RELEASES_REPO` | the public releases repository |
| Secret | `RELEASES_TOKEN` | PAT with `contents: write` on it |

**Nebula-Launcher:**

| Kind | Name | Value |
| --- | --- | --- |
| Secret | `LAUNCHER_SIGNING_KEY` | `keys/launcher-release-1.key` |
| Variable | `LAUNCHER_PUBKEY` | `keys/launcher-release-1.pub` |
| Secret | `NEBULA_SOURCE_TOKEN` | PAT that can read this repository |
| Secret | `RELEASES_TOKEN` | as above |
| Variable | `RELEASES_REPO` | as above |
| Variable | `LAUNCHER_MANIFEST_URL` | as above |
| Variable | `CLIENT_MANIFEST_URL` | public URL of `client-manifest.json` |

**Nebula-Client:**

| Kind | Name | Value |
| --- | --- | --- |
| Secret | `CLIENT_SIGNING_KEY` | `keys/client-release-1.key` |
| Variable | `CLIENT_PUBKEY` | `keys/client-release-1.pub` |
| Secret | `NEBULA_SOURCE_TOKEN` | PAT that can read this repository |
| Secret | `RELEASES_TOKEN` | as above |
| Variable | `RELEASES_REPO` | as above |

`NEBULA_SOURCE_TOKEN` is needed because the signing tool lives here. A
fine-grained token with **read** access to `Nebula-Installer` is enough.

## 4. Cut a release

```bash
# launcher (in Nebula-Launcher; the tag must match internal/config)
git tag launcher-v1.0.0 && git push origin launcher-v1.0.0

# client (in Nebula-Client; the tag must match gradle.properties)
git tag client-v1.0.0 && git push origin client-v1.0.0

# installer (in this repository)
git tag v1.0.0 && git push origin v1.0.0
```

Each workflow refuses to publish when its version does not match the source, when
a secret is missing, or when the signature does not re-verify against the public
key. None of them builds another component: the launcher is built in the
launcher's repository, the client in the client's, the installer here.

## 5. What a release contains

* **launcher** — `Nebula.exe` in a zip, plus `launcher-manifest.json`
  (`component: launcher`, `entrypoint: Nebula.exe`, `key_id: launcher-release-1`).
* **client** — `mods/NebulaClient-<v>.jar` and `nebula-files.json` in a zip, plus
  `client-manifest.json` (`component: client`, no entrypoint,
  `key_id: client-release-1`).
* **installer** — the installer executable and its `.sha256`. It has no manifest:
  it does not update itself.

## 6. Verify a release by hand

```bash
go run ./cmd/nebula-release verify \
  -manifest launcher-manifest.json \
  -package nebula-launcher-1.0.0.zip \
  -pubkey keys/launcher-release-1.pub
```

Anyone can do this with only the public key; `docs/SIGNING.md` describes the
exact bytes that are signed.

## Key rotation

1. `nebula-release keygen -key-id launcher-release-2` (or `client-release-2`).
2. Embed the new public key **and keep the old one** in the readers.
3. Ship an installer and a launcher that know both.
4. Start signing with the new id.
5. Remove the old id once nothing supported depends on it.

## Forbidden by design

* A token, key or password inside the source or the executables.
* Signing on a laptop with an unbacked-up key: CI is the only place the key is
  decrypted, from a secret.
* Publishing when the public key does not re-verify, or when the component field
  does not match what the release claims to be.
