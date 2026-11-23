# Nebula distribution server

One Go process serves the public website and all downloadable components. The
GitHub source repositories remain private. A read-only PAT is used only by this
server and is never returned to a client.

## Public architecture

```text
https://nebula.xyz.ci/                         -> website listener :39082
https://installer.nebula.xyz.ci/installer/...  -> distribution listener :39079
https://installer.nebula.xyz.ci/launcher/...   -> distribution listener :39079
https://installer.nebula.xyz.ci/client/...     -> distribution listener :39079

                         one Go process
                               |
                     private GitHub Releases
              Nebula-Installer / Nebula-Launcher / Nebula-Client
```

The website is embedded from `internal/web/site`. It does not need a separate
web host or filesystem deployment.

## Routes on the distribution listener

| Method | Path | Source |
| --- | --- | --- |
| GET/HEAD | `/healthz` | Health and repository configuration |
| GET | `/` | JSON route index |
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
| `WEB_LISTEN` | `:39082` |
| `PUBLIC_BASE_URL` | `https://installer.nebula.xyz.ci` |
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

Assign TCP ports 39079 and 39082 to the application. Configure the variables
above in the panel. No shell console, Node.js, Python, Docker or systemd is
required if the panel's Go runtime builds the selected package.

Deployment details and smoke checks: [PLUGGED-HOST.md](PLUGGED-HOST.md).

## HTTPS and DNS

The Go listeners speak HTTP on their assigned ports. A TLS-capable reverse
proxy or tunnel must terminate HTTPS and route by hostname:

- `nebula.xyz.ci` to port 39082.
- `installer.nebula.xyz.ci` to port 39079.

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

- `GET https://installer.nebula.xyz.ci/healthz` reports
  `tokenConfigured: true` and all three repository/tag pairs.
- `GET https://nebula.xyz.ci/` returns the website.
- `GET https://installer.nebula.xyz.ci/` returns the JSON route index.
- Download the installer EXE and compare it with the adjacent SHA-256 file.
- Fetch both manifests and verify their Ed25519 signatures and package hashes
  using the public keys embedded in the installer/launcher.
