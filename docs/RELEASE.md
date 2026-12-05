# Releases and the distribution server

Players never touch GitHub. Every component is published to a **private**
repository release, and `nebula-server` (in this repository) streams those assets
to the installer and the launcher with a token only the server holds.

```
Nebula-Client   @ client-stable    ──► nebula-server (port 39080) ──► /client/stable/…
Nebula-Launcher @ launcher-stable  ──► nebula-server (port 39081) ──► /launcher/stable/…
Nebula-Installer@ installer-stable ──► its own server (port 39079, unchanged)
```

| Release | Workflow | Private tag | Assets |
| --- | --- | --- | --- |
| Client | `Nebula-Client/.github/workflows/release.yml` | `client-stable` | `nebula-client-<v>.zip`, `client-manifest.json` |
| Launcher | `Nebula-Launcher/.github/workflows/release.yml` | `launcher-stable` | `nebula-launcher-<v>.zip`, `launcher-manifest.json` |
| Installer | `.github/workflows/release.yml` (this repository) | `installer-stable` | `NebulaInstaller.exe`, `.sha256` |

Every release workflow has a **preflight** beside it — here it is
[`.github/workflows/release-preflight.yml`](../.github/workflows/release-preflight.yml),
and the launcher and client repositories carry the same file. It runs on a pull
request and on `workflow_dispatch`, on the repository's own runner, and does
everything the release does except publishing: the configuration check, the
toolchain, the tests, the build, the packaging, the manifest and the signature —
the last with a key generated for that run only, never a release key. Its
permissions are read-only, so it cannot create a release, move a tag or overwrite
an asset even by accident. It is the check to look at before a tag is pushed.

`nebula-server` runs as two instances of the same binary. Each serves one
component and refuses the other:

```
http://151.115.98.31:39080/client/stable/client-manifest.json
http://151.115.98.31:39080/client/stable/nebula-client-<v>.zip
http://151.115.98.31:39081/launcher/stable/launcher-manifest.json
http://151.115.98.31:39081/launcher/stable/nebula-launcher-<v>.zip
```

See [server/README.md](../server/README.md) for the routes, configuration and
error codes, and [server/DEPLOY-DEBIAN.md](../server/DEPLOY-DEBIAN.md) for the
two-instance installation (systemd, ports, environment files).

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
| Variable | `LAUNCHER_MANIFEST_URL` | `http://151.115.98.31:39081/launcher/stable/launcher-manifest.json` |

**Nebula-Launcher**

| Kind | Name | Value |
| --- | --- | --- |
| Secret | `LAUNCHER_SIGNING_KEY` | contents of `keys/launcher-release-1.key` |
| Variable | `LAUNCHER_PUBKEY` | contents of `keys/launcher-release-1.pub` |
| Secret | `NEBULA_SOURCE_TOKEN` | PAT that can read `Nebula-Installer` (the signing tool) |
| Variable | `PUBLIC_BASE_URL` | `http://151.115.98.31:39081` |
| Variable | `LAUNCHER_MANIFEST_URL` | `http://151.115.98.31:39081/launcher/stable/launcher-manifest.json` |
| Variable | `CLIENT_MANIFEST_URL` | `http://151.115.98.31:39080/client/stable/client-manifest.json` |

**Nebula-Client**

| Kind | Name | Value |
| --- | --- | --- |
| Secret | `CLIENT_SIGNING_KEY` | contents of `keys/client-release-1.key` |
| Variable | `CLIENT_PUBKEY` | contents of `keys/client-release-1.pub` |
| Secret | `NEBULA_SOURCE_TOKEN` | PAT that can read `Nebula-Installer` |
| Variable | `PUBLIC_BASE_URL` | `http://151.115.98.31:39080` |

`PUBLIC_BASE_URL` is what makes the manifests point at the server: the release
workflows sign `package.url` as `${PUBLIC_BASE_URL}/<component>/stable/<file>`,
so it must be the address of **that component's** instance. Publishing a manifest
with a different base URL is the one mistake the server can detect for you
(`STRICT_MANIFEST_URL=1`).

The server itself needs one secret of its own, in the container's environment (not
in GitHub): `GITHUB_TOKEN` — a fine-grained PAT, **Contents: Read-only** on
`Nebula-Launcher` and `Nebula-Client`.

### Plain http deployments

The addresses above are plain `http://`, and both applications accept that only
for the exact host their own manifest URL names — a value compiled into the
binary from the variables in the tables above. A signed manifest that points at
any other http host is refused, signature or not. Same for the server: it accepts
an http `package.url` only under its own `PUBLIC_BASE_URL`.

Signing such a manifest needs the flag, which the launcher and client workflows
pass automatically when `PUBLIC_BASE_URL` starts with `http://`:

```bash
go run ./cmd/nebula-release build … -allow-plain-http     # build, for -base-url's host
go run ./cmd/nebula-release manifest … -allow-plain-http  # manifest, for -url's host
go run ./cmd/nebula-release verify … -allow-plain-http    # read back what was signed
```

Moving to TLS later needs no code change: point the three `PUBLIC_BASE_URL`
variables (and `LAUNCHER_MANIFEST_URL` / `CLIENT_MANIFEST_URL`) at `https://…`,
rebuild the installer and the launcher, and a build that carries https URLs
refuses plain http entirely.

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

### Asset names must be exact

The server finds an asset by its name, and the names it serves are fixed:

```
launcher: launcher-manifest.json   nebula-launcher-<version>.zip
client:   client-manifest.json     1.8.9.jar   nebula-client-<version>.zip
```

`1.8.9.jar` is the Nebula Client's mod jar under the game's own name: the file
the launcher installs as `.nebula/client/1.8.9.jar`, named by the signed client
manifest's `package.url`. It is not a vanilla Minecraft jar, and it is the client's
name alone — the launcher publishes a zip, and the installer two fixed files, so a
jar requested for either of them is refused.

`gh release create/upload` uses the file's base name, and `nebula-release` writes
those names itself, so a CI release is correct by construction. Two things can
still put an invisible character into a name: renaming or uploading an asset by
hand in the GitHub UI, and pasting the URL into a repository variable
(`LAUNCHER_MANIFEST_URL`, `CLIENT_MANIFEST_URL`, `PUBLIC_BASE_URL`) with a
zero-width character attached.

The server removes exactly those characters (word joiner, zero width space and
joiners, BOM, bidi marks, soft hyphen, whitespace) from an asset name — on both
sides — before comparing, and logs the codepoint it removed:

```
level=WARN msg="release asset name contains characters that cannot be part of it"
  published="launcher-manifest.json\u2060" cleaned="launcher-manifest.json" removed=U+2060
```

The asset is served, so nothing breaks for a player, but the published name should
be renamed. The installer and the launcher clean the same characters out of their
configured manifest URL, so a variable pasted with one still works. A 404 escapes
every published name and names the removed codepoints, which is how such a
character becomes visible in the first place.

Check a variable without a character being able to hide in it:

```bash
printf '%s' "$LAUNCHER_MANIFEST_URL" | od -c | tail -3
```

## 6. Verify a release by hand

```bash
go run ./cmd/nebula-release verify \
  -manifest launcher-manifest.json \
  -package nebula-launcher-1.0.0.zip \
  -pubkey keys/launcher-release-1.pub
```

And through the server:

```bash
curl -s  http://151.115.98.31:39081/launcher/stable/launcher-manifest.json | head -c 300
curl -sI http://151.115.98.31:39081/launcher/stable/nebula-launcher-1.0.0.zip
curl -sI -H "Range: bytes=0-99" http://151.115.98.31:39080/client/stable/nebula-client-1.0.0.zip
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
