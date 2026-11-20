# keys/ — release signing keys

This directory is where `nebula-release keygen` writes the key pair:

```
keys/
├── nebula-release-1.key   # base64 Ed25519 seed — NEVER commit
└── nebula-release-1.pub   # base64 public key — paste into internal/keys/keys.go
```

`.gitignore` excludes `*.key`, so the private key cannot be committed by accident.
Keep an offline backup: if it is lost, already published installers can never
verify another release, and the only way forward is a new key id shipped inside a
new installer.

Full procedure: `docs/RELEASE.md`.
