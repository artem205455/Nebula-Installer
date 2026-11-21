# Plugged.host: native Go deployment

Use the **Go** application/runtime in the panel. This deployment uses Go only:
no Node.js, Python bootstrap, Docker, or shell console commands.

## Panel configuration

- Runtime: Go
- Project root / working directory: repository root (the directory containing
  `go.mod`)
- Main package / entry point: `./cmd/nebula-host`
- If the panel asks for a Go source file, select `cmd/nebula-host/main.go`.
- Do not select the repository-root `main.go`: that is the Windows Wails GUI
  installer, not the distribution server.

The panel must build the package from the repository root so it can resolve
`go.mod` and the existing `internal/releaseserve` package.

## Ports

Assign both TCP ports to this Plugged.host server:

| Port | Purpose |
| --- | --- |
| 39080 | Client distribution endpoint |
| 39081 | Launcher distribution endpoint |

Port **39079 is reserved** for the existing installer service. This Go program
does not bind, inspect, stop, or modify it.

## GitHub token file (for panels without environment variables)

If the panel has no environment-variable section, create this file using its file manager or SFTP:

`secrets/github-token.txt`

Paste the fine-grained GitHub token as the file's only contents. Do not add quotes, `GITHUB_TOKEN=`, or other text. Save the file and restart the server. The `secrets/` directory is already excluded by `.gitignore`, so the token must never be committed or included in a ZIP.

The server reads `GITHUB_TOKEN` from the process environment when present; otherwise it reads `secrets/github-token.txt` relative to the project root. Keep the file private and restrict its permissions if the panel supports that.

## Optional environment variables

These settings are optional. The Go entry point has defaults for both ports and public URLs, so they do not need to be created in the panel.

| Variable | Value |
| --- | --- |
| `GITHUB_TOKEN` | Fine-grained GitHub token with Contents: Read-only access to only `Nebula-Launcher` and `Nebula-Client` |
| `NEBULA_PORT_CLIENT` | `39080` |
| `NEBULA_PORT_LAUNCHER` | `39081` |
| `PUBLIC_BASE_URL_CLIENT` | `http://151.115.98.31:39080` |
| `PUBLIC_BASE_URL_LAUNCHER` | `http://151.115.98.31:39081` |
| `NEBULA_LOG` | `info` |

Replace the example public IP with the actual public address shown by the panel.
The two public URLs must agree with the `PUBLIC_BASE_URL` repository variables
used when the client and launcher release manifests are signed.

The token is read from the environment and is never embedded in the Go binary,
printed in logs, or sent to players.

## Runtime behavior

One Go process starts two independent HTTP servers:

- `/client/stable/...` on the client port
- `/launcher/stable/...` on the launcher port

Each server only serves its own component. The existing release proxy streams
the signed manifest and package assets from the private GitHub repositories,
supports resumed downloads, and does not store the release files.

The process handles SIGTERM/SIGINT and gracefully shuts down both listeners.
Configure the panel to restart the application if the process exits.

## Health checks

- `GET /healthz` on either port returns JSON status.
- The client endpoint reports `serveComponent: client`.
- The launcher endpoint reports `serveComponent: launcher`.
- The wrong component route returns `404 component_not_served`.

No shell access or manual compilation is required when the panel can build and
run Go packages itself.
