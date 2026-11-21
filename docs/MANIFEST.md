# Release manifest

`launcher-manifest.json` and `client-manifest.json` are the two documents the
Nebula components trust. They share one format, and each names the component it
belongs to inside the signed bytes.

A real one looks like this (`nebula-release build` writes it, see
`manifest.example.json` in this folder):

```json
{
  "schema": 2,
  "component": "launcher",
  "channel": "stable",
  "version": "1.0.0",
  "released_at": "2025-03-01T12:00:00Z",
  "notes": "Nebula Launcher: first stable release",
  "entrypoint": "Nebula.exe",
  "required_installer": "1.0.0",
  "package": {
    "url": "https://github.com/nebula-client/releases/releases/download/launcher-stable/nebula-launcher-1.0.0.zip",
    "size": 9449984,
    "sha256": "9f2c…64 hex characters…",
    "format": "zip",
    "compression": "deflate",
    "encrypted": false
  },
  "signature": "base64 Ed25519 signature over the canonical payload",
  "key_id": "launcher-release-1"
}
```

## Fields

`schema` (integer, required) — manifest format version. This tool writes and both
readers accept `2`; anything else is refused, because a newer schema may mean
fields they would ignore.

`component` (string, required, **signed**) — `launcher` or `client`.

* The installer accepts only `launcher`: it installs the launcher and nothing
  else, and refusing here happens before a byte is downloaded.
* The launcher accepts `launcher` for its own update and `client` for the mod,
  each with its own key id. A client release can never be applied to the launcher
  and the other way round.

`channel` (string, required) — release channel. Each reader only accepts the
channel it was built for (`stable`), which stops a correctly signed beta manifest
from being served to stable users.

`version` (string, required) — the component's version, semver. The launcher and
the client move independently.

`released_at` (string, required) — RFC 3339 timestamp, normalised to UTC when
signed.

`notes` (string, optional) — one line, shown at most as a tooltip.

`entrypoint` (string, required for `launcher`, **must be absent** for `client`) —
the executable inside the archive that the shortcut and the launcher point at.
Must be a plain file name: no separators, no drive letter, and it must end in
`.exe`, so a manifest cannot name `..\..\evil.exe`. A client package is a mod jar
and has nothing to execute.

`required_installer` (string, optional) — minimum installer version that may
install this launcher release.

`package.url` (string, required) — absolute `https://` URL of the archive. No
credentials in the URL. Plain `http` is rejected by the manifest validator *and*
by the downloader.


`package.size` (integer, required) — exact byte length of the archive. Used to
detect a truncated download and to show a real total before the server has spoken.

`package.sha256` (string, required) — 64 hex characters, lowercase for signing.
Computed over the file as downloaded (ciphertext, if encrypted).

`package.format` (string, optional) — `zip`. Defaults to `zip` when omitted. Any
other value is rejected; nothing else is implemented.

`package.compression` (string, optional) — informational: `deflate` or `store`.

`package.encrypted` (boolean, optional, default `false`) — the archive is sealed
with AES-256-GCM (`internal/cryptogcm`). The client needs the AES key; see below.

`package.key_id` (string, optional) — which AES key sealed the package.

`signature` (string, required) — base64 Ed25519 signature over the canonical
payload, exactly 64 bytes once decoded. See `docs/SIGNING.md`.

`key_id` (string, optional) — which Ed25519 key signed the manifest. Defaults to
`launcher-release-1`. Not part of the signed payload, so rotating the id does not
invalidate anything.

## Producing one

```bash
# the launcher release: archive + manifest in one step
go run ./cmd/nebula-release build \
  -src payload -out dist -component launcher -version 1.0.0 -channel stable \
  -entrypoint Nebula.exe \
  -base-url https://example.invalid/releases/download/launcher-stable \
  -key-env LAUNCHER_SIGNING_KEY -key-id launcher-release-1 \
  -notes "Nebula Launcher 1.0.0"

# the client release: the client's own workflow signs an archive it built
go run ./cmd/nebula-release manifest \
  -component client -version 1.0.0 \
  -package dist/nebula-client-1.0.0.zip \
  -url https://example.invalid/releases/download/client-stable/nebula-client-1.0.0.zip \
  -key-env CLIENT_SIGNING_KEY -key-id client-release-1 \
  -out dist/client-manifest.json
```

Both refuse to write a manifest that would not validate — including one whose
component does not match the flags — and both print the `sha256` of the signed
payload so it can be recorded in the release log.

## Encrypted packages (optional)

```bash
export NEBULA_PACKAGE_KEY=$(openssl rand -base64 32)
go run ./cmd/nebula-release manifest -component launcher -version 1.0.0 \
  -package dist/nebula-launcher-1.0.0.zip \
  -url https://example.invalid/nebula-launcher-1.0.0.zip \
  -key-env LAUNCHER_SIGNING_KEY \
  -encrypted -package-key-id pkg-2025-03 \
  -out dist/launcher-manifest.json
```

The container format is: magic `NBLA`, version byte, key id, random 8-byte nonce
prefix, then a series of `uint32 length + ciphertext` chunks, each sealed with
AES-256-GCM using `nonce = prefix || counter` and the whole header as additional
authenticated data. Streaming, so a 300 MB package never sits in memory.

The installer resolves the key from `NEBULA_PACKAGE_KEY` or from a value embedded
at build time. Be honest about the scope: the key has to reach the installer, so
this protects the package on a mirror and in transit, not from a user inspecting
the binary. HTTPS remains the primary protection.

## Serving it

* Cache lifetime for `manifest.json`: a minute or two. It is the pointer to "the
  current stable release".
* Cache lifetime for the archive: immutable, one year, it never changes.
* The `Content-Length` of the archive must be accurate; a CDN that rewrites the
  body (transcoding, transparent gzip) will break the digest and the installer
  will correctly refuse the download.

## The client package's checksum manifest

There is a second, unsigned document, and it belongs to the **client package**:
`nebula-files.json`, written by the client's own build next to the jar it
describes. The installer neither writes nor reads it.

```json
{
  "schema": 1,
  "client": "1.0.0",
  "channel": "stable",
  "generatedAt": "2026-11-21T12:00:00Z",
  "files": [
    { "path": "mods/NebulaClient-1.0.0.jar", "size": 184320, "sha256": "…64 hex…" }
  ]
}
```

It is produced by `gradle nebulaClientPackage` in `Nebula-Client` and checked there
by `nebulaVerifyClientPackage`. The launcher verifies the package's SHA-256 against
the signed client manifest, unpacks it into `<gamedir>/.nebula-client-staging`,
verifies every entry against this document **before** moving anything, and keeps a
copy at `<gamedir>/.nebula/client-files.json` so the installed jar can be re-checked
without the network.

Three things about it matter:

1. **It is written last.** The jar is copied into `build/client` first and hashed
  after; a manifest written before the file it describes records the wrong digest,
  which the launcher refuses.
2. **It is not part of the trust chain.** The signature over the client manifest and
   the SHA-256 of the archive are what authenticate the release. This document
   answers a different question — "are the files on this disk still the files that
   were installed?" — which is what quarantine, a half-finished update and a
   hand-edited installation make worth asking.
3. **Its own file is not listed.** The digest of a document cannot contain itself,
   so the writer skips its output path.

Both readers resolve every path inside the game directory and refuse an entry that
escapes it, so the document cannot be used to make them read `..\..\file`.

