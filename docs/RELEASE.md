# Releases and the distribution server

Players never touch GitHub. Every component is published to a **private**
repository release, and `nebula-server` (in this repository) streams those assets
to the installer and the launcher with a token only the server holds.

```
Nebula-Client   @ client-stable    ─┐
Nebula-Launcher @ launcher-stable  ─┼─► nebula-server ──► https://<PUBLIC_BASE_URL>/…
Nebula-Installer@ installer-stable ─┘                        (installer download page)
```

| Release | Workflow | Private tag | Assets |
| --- | --- | --- | --- |
| Client | `Nebula-Client/.github/workflows/release.yml` | `client-stable` | `nebula-client-<v>.zip`, `client-manifest.json` |
| Launcher | `Nebula-Launcher/.github/workflows/release.yml` | `launcher-stable` | `nebula-launcher-<v>.zip`, `launcher-manifest.json` |
| Installer | `.github/workflows/release.yml` (this repository) | `installer-stable` | `NebulaInstaller.exe`, `.sha256` |

`nebula-server` exposes them as:

```
https://<PUBLIC_BASE_URL>/launcher/stable/launcher-manifest.json
https://<PUBLIC_BASE_URL>/launcher/stable/nebula-launcher-<v>.zip
https://<PUBLIC_BASE_URL>/client/stable/client-manifest.json
https://<PUBLIC_BASE_URL>/client/stable/nebula-client-<v>.zip
```

See [server/README.md](../server/README.md) for the server's configuration,
deployment and error codes.

## 1. Generate the two signing keys (once)

```bash
go run ./cmd/nebula-release keygen -out keys -key-id launcher-release-1
go run ./cmd/nebula-release keygen -out keys -key-id client-release-1
```

Each writes a `.key` (base64 Ed25519 seed — never commit it; `.gitignore` already
excludes `*.key`) and a `.pub`. Back both up offline: losing one means every
installed copy of that component can no longer verify new releases.

## 2. Embed the public keys

| Key | Goes into |
| --- | --- |
| `launcher-release-1` | `internal/keys/keys.go` here **and** `Nebula-Launcher/internal/keys/keys.go` |
| `client-release-1` | `Nebula-Launcher/internal/keys/keys.go` only |

An empty entry means that component's releases are refused with a clear message —
by design, not a bug.

## 3. Repository settings

Settings → Secrets and variables → Actions, per repository.

**Nebula-Installer**

| Kind | Name | Value |
| --- | --- | --- |
| Variable | `LAUNCHER_MANIFEST_URL` | `https://<PUBLIC_BASE_URL>/launcher/stable/launcher-manifest.json` |

**Nebula-Launcher**

| Kind | Name | Value |
| --- | --- | --- |
| Secret | `LAUNCHER_SIGNING_KEY` | contents of `keys/launcher-release-1.key` |
| Variable | `LAUNCHER_PUBKEY` | contents of `keys/launcher-release-1.pub` |
| Secret | `NEBULA_SOURCE_TOKEN` | PAT that can read `Nebula-Installer` (the signing tool) |
| Variable | `PUBLIC_BASE_URL` | `https://<PUBLIC_BASE_URL>` |
| Variable | `LAUNCHER_MANIFEST_URL` | `https://<PUBLIC_BASE_URL>/launcher/stable/launcher-manifest.json` |
| Variable | `CLIENT_MANIFEST_URL` | `https://<PUBLIC_BASE_URL>/client/stable/client-manifest.json` |

**Nebula-Client**

| Kind | Name | Value |
| --- | --- | --- |
| Secret | `CLIENT_SIGNING_KEY` | contents of `keys/client-release-1.key` |
| Variable | `CLIENT_PUBKEY` | contents of `keys/client-release-1.pub` |
| Secret | `NEBULA_SOURCE_TOKEN` | PAT that can read `Nebula-Installer` |
| Variable | `PUBLIC_BASE_URL` | `https://<PUBLIC_BASE_URL>` |

`PUBLIC_BASE_URL` is what makes the manifests point at the server: the release
workflows sign `package.url` as `${PUBLIC_BASE_URL}/<component>/stable/<file>`.
Publishing a manifest with a different base URL is the one mistake the server can
detect for you (`STRICT_MANIFEST_URL=1`).

The server itself needs one secret of its own, in the container's environment (not
in GitHub): `GITHUB_TOKEN` — a fine-grained PAT, **Contents: Read-only** on
`Nebula-Launcher` and `Nebula-Client`.

## 4. Cut a release

Order matters only for the first release: the launcher must be able to find a
published client, and the installer must be able to find a published launcher.

```bash
# 1. client (in Nebula-Client; the tag must match gradle.properties)
git tag client-v1.0.0 && git push origin client-v1.0.0

# 2. launcher (in Nebula-Launcher; the tag must match internal/config)
git tag launcher-v1.0.0 && git push origin launcher-v1.0.0

# 3. installer (in this repository)
git tag v1.0.0 && git push origin v1.0.0
```

Each workflow refuses to publish when the version does not match the source, when
a secret or variable is missing, or when the signature does not re-verify against
the public key. No component is built by another repository.

Within `ASSET_CACHE_TTL` (a minute by default) the server serves the new release.

## 5. What each release contains

* **launcher** — `Nebula.exe` in a zip, plus `launcher-manifest.json`
  (`component: launcher`, `entrypoint: Nebula.exe`, `key_id: launcher-release-1`,
  `package.url` on the server).
* **client** — `mods/NebulaClient-<v>.jar` and `nebula-files.json` in a zip, plus
  `client-manifest.json` (`component: client`, no entrypoint,
  `key_id: client-release-1`).
* **installer** — the executable and its `.sha256`. It has no manifest: it does
  not update itself.

## 6. Verify a release by hand

```bash
go run ./cmd/nebula-release verify \
  -manifest launcher-manifest.json \
  -package nebula-launcher-1.0.0.zip \
  -pubkey keys/launcher-release-1.pub
```

And through the server:

```bash
curl -s  https://<PUBLIC_BASE_URL>/launcher/stable/launcher-manifest.json | head -c 300
curl -sI https://<PUBLIC_BASE_URL>/launcher/stable/nebula-launcher-1.0.0.zip
curl -sI -H "Range: bytes=0-99" https://<PUBLIC_BASE_URL>/client/stable/nebula-client-1.0.0.zip
```

The second call must show the exact size from the manifest; the third must answer
`206` with a `Content-Range`.

## Key rotation

1. `nebula-release keygen -key-id launcher-release-2` (or `client-release-2`).
2. Embed the new public key **and keep the old one** in the readers.
3. Ship an installer and a launcher that know both.
4. Start signing with the new id.
5. Remove the old id once nothing supported depends on it.

## Forbidden by design

* A token, key or password inside the applications or the manifests. The only
  token is the server's, and it never reaches a client.
* Signing on a laptop with an unbacked-up key: CI is the only place a signing key
  is decrypted, from a secret.
* Publishing when the signature does not re-verify, when the component field is
  wrong, or when the client manifest names an entrypoint.
* Re-signing a manifest on the server: it proxies the bytes it was given.
