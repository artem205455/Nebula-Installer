# Signing

Two different signatures are involved and it matters which is which:

* **Manifest signature** — Ed25519, produced by us, verified by every installer.
  This is the security boundary.
* **Code signature** — Authenticode on `NebulaInstaller.exe`, produced with a
  purchased certificate, checked by Windows SmartScreen. This is a UX boundary.

This document covers the first, and the second only enough to keep them apart.

## Keys

```bash
go run ./cmd/nebula-release keygen -out keys -key-id launcher-release-1
```

* Private key: 32-byte Ed25519 seed, base64, mode `0600`, never committed.
* Public key: base64, embedded in `internal/keys/keys.go`.

Only one key id is used at a time, but the keyring is a map so a new installer can
carry the old and the new key during a rotation. The id travels in the manifest as
`key_id`; an empty value means `launcher-release-1`.

## What exactly is signed

The manifest is signed over a **canonical re-serialisation** of every field except
`signature` and `key_id`. Signing the fields rather than the file on disk means
the pretty-printed JSON can be reformatted, re-indented, have its key order
changed or gain trailing whitespace without breaking the signature, while any
attempt to change a value breaks it immediately.

The canonical form is defined by `manifest.SigningPayload()`:

1. Field order is fixed: `schema`, `component`, `channel`, `version`,
   `released_at`, `notes`, `entrypoint`, `required_installer`, `package`.
2. `package` expands to `url`, `size`, `sha256`, `format`, `compression`,
   `encrypted`, `key_id` in that order.
3. `component` is part of the signed bytes: a client package cannot be re-signed
   or replayed as a launcher update, and the two documents never sign to the same
   payload.
4. `notes`, `entrypoint`, `required_installer`, `compression`, `encrypted` and the
   package `key_id` are omitted when empty/false (`omitempty`) — which is why a
   client manifest, which must not name an entrypoint, differs from a launcher one
   by that field alone when everything else matches.
5. `released_at` is normalised to UTC and encoded as RFC 3339.
6. `package.sha256` is lowercased hex.
7. The result is compact JSON: no indentation, no newlines, UTF-8, and with Go's
   default HTML escaping, i.e. the characters `<`, `>` and `&` inside strings
   appear as `\u003c`, `\u003e`, `\u0026`.

Point 7 is the one non-obvious rule. A third-party verifier that re-serialises
the payload with a different JSON library should either match that escaping or,
more simply, hash nothing itself and instead compare the values by using the Go
implementation:

```go
payload, err := m.SigningPayload()
err = verify.Ed25519(pub, payload, m.Signature)
```

The signature is `base64(ed25519.Sign(privateKey, payload))` — no pre-hashing. The
release tool prints `signed payload sha256` so a release log records exactly which
bytes were signed; anyone can recompute it with `nebula-release verify`.

## Verification in the installer

`internal/installer/verifyManifest` does the following, in order, before a single
byte of the package is requested:

1. The manifest parses as JSON and satisfies `Validate()`: schema 2, a known
   `component` (a launcher release must name a plain `.exe` entrypoint, a client
   release must name none), a channel, a version, a release date, an `https`
   package URL without embedded credentials, a positive size, a 64-character hex
   digest, a supported format and a 64-byte signature.
2. The component is `launcher`: this installer installs the launcher and nothing
   else, and a client package is refused here rather than installed as an
   application.
3. The channel equals the one this build tracks (`stable`). A `beta` manifest
   cannot be replayed into a stable installer even if it is correctly signed.
4. `required_installer` is satisfied by the running installer version.
5. The Ed25519 signature verifies against the key `key_id` names.

Failure at any point is `ErrSignature` (or `ErrManifest`), the UI shows a
localised message and nothing is downloaded or written.

`SkipSignature` exists for tests only. It is refused unless the binary was built
with `-X ...config.DevMode=true` **and** the run passes `AllowInsecure`, and the
environment override for the public key is compiled out entirely unless the `dev`
build tag is present. A release build cannot be talked out of its key.

## Why the package digest is inside the signed manifest

The signature covers `package.sha256`, so the digest is authenticated even though
it is only checked later:

```
trusted public key → manifest signature → package.sha256 → downloaded bytes
```

If the package is AES-256-GCM sealed, the digest in the manifest is the digest of
the **ciphertext** (that is what is downloaded), and GCM then authenticates the
plaintext. The chain stays intact without trusting anything the server says.

## What is deliberately not done

* No custom KDF, no custom MAC, no "sign then encrypt" invention. Only
  `crypto/ed25519`, `crypto/sha256`, `crypto/aes` + `crypto/cipher`, `crypto/rand`.
* No key embedded in the EXE beyond the **public** key.
* No GitHub token anywhere: the installer is an anonymous HTTPS client.
