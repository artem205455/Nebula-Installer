# Nebula unified deployment on Plugged.host

Use the Go runtime with the repository root as the working directory and
`./cmd/nebula-server` as the main package. Do not run the Wails GUI package at
the repository root.

## Ports

- `:39079` — one distribution API for installer, launcher and client.
- `:39082` — website embedded from `internal/web/site`.
- `127.0.0.1:39083` — the Nebula Skins API, loopback only. It is not
  published on a port of its own: this server answers it under
  `/api/skins/...` on 39079 and passes each request on with the prefix
  removed (`SKINS_URL=http://127.0.0.1:39083`).

Set the environment variables from `server/plugged-host.env.example`. The
`GITHUB_TOKEN` must be a fine-grained PAT with **Contents: Read-only** access
to all three private repositories: `Nebula-Installer`, `Nebula-Launcher`,
and `Nebula-Client`. Do not put the token in source files, commits or logs.

Leave `SERVE_COMPONENT` empty. The server will then serve all three release
components from the same listener.

## Public addresses and HTTPS

- `https://nebula.xyz.ci` → website listener `:39082`.
- `https://installer.nebula.xyz.ci` → distribution listener `:39079`.
- `https://installer.nebula.xyz.ci:39079/api/skins` → the Skins API, a path
  on the distribution listener. No host, port or DNS record is added for it,
  and the service's own `127.0.0.1:39083` is never advertised.

The application itself speaks HTTP on the two assigned ports. A TLS-capable
reverse proxy or tunnel must terminate HTTPS and route by hostname to the
corresponding local port. DNS A records alone do not provide TLS or map a
hostname to a nonstandard port. Preserve streaming and Range headers on the
distribution route; do not buffer complete package responses.

## Release URL contract

All signed launcher and client manifests must use the single distribution
origin `https://installer.nebula.xyz.ci`:

- `/launcher/stable/launcher-manifest.json`
- `/client/stable/client-manifest.json`

The installer binary is served at
`/installer/stable/NebulaInstaller.exe`, with its checksum alongside it.
The installer release is the private `installer-stable` release in
`Nebula-Installer`.

## Health and smoke checks

- `GET /healthz` on the distribution host answers `"status": "ok"` and
  `"serveComponent"`; a token is configured when a release route does **not**
  answer 503 `server_not_configured` — the probe itself says nothing about it.
- `GET /api` on port 39079 returns the route index; it names `/api/skins`
  as a prefix and never the service's own address.
- `GET /api/skins` on port 39079 answers the prefix itself, and
  `/api/skins/healthz` answers from the service when `SKINS_URL` is set;
  without it the prefix answers 503 `skins_not_configured`.
- `GET /` on port 39082 returns the website.
- Test the installer EXE, its SHA-256, and both component manifests before
  publishing the website download link.
