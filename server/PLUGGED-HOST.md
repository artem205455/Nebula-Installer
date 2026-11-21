# Plugged.host deployment

This deployment uses Plugged.host's **Python generic** runtime only as a small
bootstrapper and process supervisor. The actual HTTP distribution service is
the existing Go program in cmd/nebula-server.

Plugged.host currently documents Node.js and Python generic runtimes, not a
native Go runtime. This folder therefore avoids changing an existing Node.js
server: the Python entry point downloads the official Go toolchain into the
project directory only when no suitable Go compiler is already available,
checks the archive against the SHA-256 published by go.dev, builds the Go
server, and supervises two Go processes.

## What runs

- main.py — panel entry point, standard library only.
- cmd/nebula-server — actual Go HTTP server.
- .nebula-runtime/ — local Go compiler, Go build caches and compiled server.
  It is generated at runtime and must not be committed.
- .env — private runtime configuration, not committed.

The launcher and client run as separate Go processes:

| Component | Port | Route prefix |
| --- | ---: | --- |
| Client | 39080 | /client/stable/ |
| Launcher | 39081 | /launcher/stable/ |

Port **39079 is not used or changed**.

## Panel setup

1. Use a separate **Python generic** server for Nebula. Do not change the runtime
   or startup file of an existing Node.js server.
2. Make sure ports 39080 and 39081 are assigned to this server in the panel.
   If either port is already assigned to another server, do not change that
   server; use two free ports and update the matching public URLs instead.
3. Upload the repository files, or clone this repository through the panel's
   Startup page. For a private repository, use a fine-grained GitHub token with
   read-only access to this repository. Do not put that token in a committed file.
4. On the Startup page set **App py file** to main.py and **Requirements file**
   to requirements.txt. Python 3.10 or newer is recommended.
5. Copy server/plugged-host.env.example to .env in the repository root and
   fill in GITHUB_TOKEN. Check both public URLs and ports against the values
   shown by the panel.
6. Start the Python server. On the first start, main.py may take a while:
   it verifies/downloads the Go toolchain if needed, compiles the Go service,
   then starts both Go instances. Later starts reuse the local compiler and
   Go build cache.

No shell commands are required in the panel console. The panel starts main.py.

## Environment

main.py reads panel environment variables first, then fills missing values
from the untracked root .env file.

| Variable | Default | Meaning |
| --- | --- | --- |
| GITHUB_TOKEN | required | Fine-grained PAT with Contents read-only on the two private release repositories |
| PUBLIC_BASE_URL_CLIENT | http://151.115.98.31:39080 | Public base URL signed into client releases |
| PUBLIC_BASE_URL_LAUNCHER | http://151.115.98.31:39081 | Public base URL signed into launcher releases |
| NEBULA_PORT_CLIENT | 39080 | Assigned client TCP port |
| NEBULA_PORT_LAUNCHER | 39081 | Assigned launcher TCP port |
| NEBULA_RESTART_DELAY | 5 | Delay before restarting a failed Go process, 2–60 seconds |
| NEBULA_LOG | info | Go server log level |
| STRICT_MANIFEST_URL | 0 | Set to 1 after release URLs are confirmed |

The PUBLIC_BASE_URL_* values must agree with the PUBLIC_BASE_URL repository
variables used by the two release workflows. A mismatch can make the server
refuse a manifest when strict checking is enabled.

## Security and lifecycle

- The Go archive is downloaded from go.dev and checked against its published
  SHA-256 before extraction.
- The GitHub token is passed only to the Go server process. It is not printed,
  included in the binary, or returned by the health endpoint.
- The server streams private GitHub release assets; it does not store or rewrite
  the signed manifests or packages.
- The Python supervisor restarts either Go process independently if it exits.
- On panel stop/restart, Python handles SIGTERM/SIGINT and gives the Go processes
  time to shut down cleanly.
- The current Node.js server is not edited by this deployment.
