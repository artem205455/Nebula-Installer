# Nebula distribution server

One Go process serves the public website and all downloadable components. The
GitHub source repositories remain private. A read-only PAT is used only by this
server and is never returned to a client.

## Public architecture

```text
https://nebula.xyz.ci/                         -> the website
https://installer.nebula.xyz.ci/               -> the website, /api, /healthz
https://installer.nebula.xyz.ci/installer/...  -> the Windows installer
https://installer.nebula.xyz.ci/launcher/...   -> the launcher
https://installer.nebula.xyz.ci/client/...     -> the client

                         one Go process
                               |
                     private GitHub Releases
              Nebula-Installer / Nebula-Launcher / Nebula-Client
```

Both names reach the same handler on `LISTEN`, so one listener serves the page
and every download. `WEB_LISTEN` is optional and only adds a second local
address for a proxy that wants the site separately.

The Nebula Skins API is **not a host of its own**. One instance — the one at the
product's public address — passes `/api/skins/...` to the Skins service in
`SKINS_URL` with the prefix removed, so the API is a path on an address this
product already has. The service keeps its own MySQL, its own files and its own
loopback listener; no port, no certificate and no DNS record is added for it,
and every route above keeps answering as before. An instance without
`SKINS_URL` answers 503 `skins_not_configured` under that prefix, which is what
the client and launcher instances do.

The website is embedded from `internal/web/site`. It does not need a separate
web host or filesystem deployment.

## Routes

| Method | Path | Source |
| --- | --- | --- |
| GET/HEAD | `/` | The embedded website |
| GET/HEAD | `/assets/...` | The site's stylesheet, script and logo |
| GET/HEAD | `/healthz` | Health, public addresses and repository configuration |
| GET | `/api` | JSON route index |
| GET/HEAD, POST, DELETE | `/api/skins/...` | The Nebula Skins API, passed to the service in `SKINS_URL` with the prefix removed |
| GET/HEAD | `/installer/stable/NebulaInstaller.exe` | `Nebula-Installer@installer-stable` |
| GET/HEAD | `/installer/stable/NebulaInstaller.exe.sha256` | Installer checksum |
| GET/HEAD | `/launcher/stable/launcher-manifest.json` | Signed launcher manifest |
| GET/HEAD | `/launcher/stable/nebula-launcher-<version>.zip` | Launcher package |
| GET/HEAD | `/client/stable/client-manifest.json` | Signed client manifest |
| GET/HEAD | `/client/stable/nebula-client-<version>.zip` | Client package |

Only these exact installer assets and the component's manifest/package patterns
are exposed. GitHub asset bytes are streamed; the server does not store or
re-sign packages. Manifest bytes are served unchanged. Package requests preserve
Range and support resumed downloads.

## Environment

See `server/plugged-host.env.example`. Required values:

| Variable | Value |
| --- | --- |
| `GITHUB_TOKEN` | Fine-grained PAT, Contents: Read-only on all three private repos |
| `LISTEN` | `:39079` |
| `WEB_LISTEN` | Empty by default; set it only to bind the site on a second local port |
| `SKINS_URL` | Empty by default; the Skins service's own address (`http://127.0.0.1:39082`) on the instance that publishes `/api/skins/...` |
| `PUBLIC_BASE_URL` | `https://installer.nebula.xyz.ci` (also the default) |
| `SITE_URL` | `https://nebula.xyz.ci` (also the default) |
| `SERVE_COMPONENT` | Empty |
| `INSTALLER_REPO` | `artem205455/Nebula-Installer` |
| `INSTALLER_TAG` | `installer-stable` |
| `LAUNCHER_REPO` | `artem205455/Nebula-Launcher` |
| `LAUNCHER_TAG` | `launcher-stable` |
| `CLIENT_REPO` | `artem205455/Nebula-Client` |
| `CLIENT_TAG` | `client-stable` |

The PAT needs Contents: Read-only access to `Nebula-Installer`,
`Nebula-Launcher`, and `Nebula-Client`. It must never be committed or placed
in a public file.

## Plugged.host

Use the Go runtime, repository root as the working directory, and
`./cmd/nebula-server` as the main package. Do not select the repository-root
`main.go`: that is the Wails Windows installer.

Assign one TCP port to the application (`LISTEN`, 39079 in this deployment).
Configure the variables
above in the panel. No shell console, Node.js, Python, Docker or systemd is
required if the panel's Go runtime builds the selected package.

Deployment details and smoke checks: [PLUGGED-HOST.md](PLUGGED-HOST.md).

## HTTPS and DNS

The Go listeners speak HTTP on their assigned ports. A TLS-capable reverse
proxy or tunnel must terminate HTTPS and route by hostname:

- `nebula.xyz.ci` to that port.
- `installer.nebula.xyz.ci` to that port.

DNS records by themselves do not issue TLS certificates or map hostnames to
nonstandard ports. Keep response streaming enabled and preserve the Range,
Content-Range, Content-Length and Host headers on the distribution route.

## Release URL contract

Both launcher and client workflows sign package URLs under
`https://installer.nebula.xyz.ci`:

- `https://installer.nebula.xyz.ci/launcher/stable/nebula-launcher-<version>.zip`
- `https://installer.nebula.xyz.ci/client/stable/nebula-client-<version>.zip`

The installer workflow publishes `NebulaInstaller.exe` and its SHA-256 file
to the private `installer-stable` release in `Nebula-Installer`.

## Verification

- `GET https://installer.nebula.xyz.ci/healthz` reports `"status": "ok"` and
  `"serveComponent"`, and nothing about the token or the repositories: a token
  is configured when a release route does not answer 503
  `server_not_configured`, and `nebula-server -print-config` on the host says
  the rest.
- `GET https://nebula.xyz.ci/` returns the website.
- `GET https://installer.nebula.xyz.ci/` returns the JSON route index.
- Download the installer EXE and compare it with the adjacent SHA-256 file.
- Fetch both manifests and verify their Ed25519 signatures and package hashes
  using the public keys embedded in the installer/launcher.
