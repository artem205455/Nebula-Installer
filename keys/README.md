# keys/ — signing material (never committed)

`nebula-release keygen` writes the pair here. `.gitignore` excludes `*.key`, and
nothing in this directory except this README is ever committed.

```
keys/
├── launcher-release-1.key   # base64 Ed25519 seed — NEVER commit, back it up offline
└── launcher-release-1.pub   # base64 public key — paste into internal/keys/keys.go
```

The launcher's pair is the one this repository needs: its manifest is the only
document the installer verifies. The client's pair (`client-release-1`) belongs to
the launcher, which installs the client — see `docs/RELEASE.md`.

Losing a private key means every copy of the component already installed can no
longer verify new releases. Back both up offline; rotating to a new key id is the
documented recovery, and both keyrings accept several ids at once.
