# nebula-server — the website and the distribution server

One small Go binary that serves the Nebula landing page and all three release
files — the Windows installer, the launcher and the client — streaming them out
of the **private** GitHub release repositories with a token nothing else ever
sees.

```
https://nebula.xyz.ci/               the landing page (embedded in the binary)
https://installer.nebula.xyz.ci/     the downloads
  /installer/stable/NebulaInstaller.exe        the Windows installer
  /launcher/stable/launcher-manifest.json      signed, read by the installer
  /launcher/stable/nebula-launcher-1.0.0.zip
  /client/stable/client-manifest.json          signed, read by the launcher
  /client/stable/nebula-client-1.0.0.zip
                                 │
                                 ▼
                        private GitHub releases
                        Nebula-Installer @ installer-stable
                        Nebula-Launcher  @ launcher-stable
                        Nebula-Client    @ client-stable
```

It can be deployed as one instance or as two of the same binary — one per
component, on two ports — with `SERVE_COMPONENT` deciding which routes each one
answers. The single-listener shape is what the two domains use: a reverse proxy
maps each public name to the same handler.

Nothing is stored on the server and nothing is re-signed: the manifest bytes are
copied exactly as GitHub holds them, and packages are streamed with a fixed 128 KiB
buffer (memory per download is flat, the speed is the player's line).

Port **39079** belongs to the installer's own legacy server. It is a different
process with its own configuration, and nothing here touches it.

## Routes

| Method | Path | Serves |
| --- | --- | --- |
| GET/HEAD | `/` | the landing page, rendered from the embedded site |
| GET/HEAD | `/styles.css`, `/logo.svg` | the page's own files, embedded |
| GET/HEAD | `/healthz` | JSON status: version, served component, addresses, token state |
| GET | `/api` | JSON list of every route this instance serves |
| GET/HEAD | `/installer/stable/NebulaInstaller.exe` | the Windows installer |
| GET/HEAD | `/installer/stable/NebulaInstaller.exe.sha256` | its checksum |
| GET/HEAD | `/launcher/stable/launcher-manifest.json` | the signed launcher manifest, byte for byte |
| GET/HEAD | `/launcher/stable/nebula-launcher-<version>.zip` | the launcher package |
| GET/HEAD | `/client/stable/client-manifest.json` | the signed client manifest, byte for byte |
| GET/HEAD | `/client/stable/nebula-client-<version>.zip` | the client package |

The download button on the page is generated from `PUBLIC_BASE_URL`, so a public
link can never name an internal host or port, and the page is served even when
the token is missing (a release problem is not a website problem).


Only those names are served: a request for anything else is answered with 404
without asking GitHub, so the proxy cannot be used to read arbitrary assets from
the private repositories.

### Asset names

An asset is addressed by its name, so the comparison against the release is exact —
with one narrow exception. Before comparing, the characters that cannot be part of
an asset name are removed on **both** sides: whitespace, and the invisible
formatting characters (U+2060 word joiner, U+200B zero width space, U+FEFF BOM, the
zero width joiners, the bidi marks, the soft hyphen). Nothing else is ever removed,
so two genuinely different names still compare as different.

When a published name had to be cleaned, the asset is still served and the server
says so:

```
level=WARN msg="release asset name contains characters that cannot be part of it"
  component=launcher published="launcher-manifest.json\u2060"
  cleaned="launcher-manifest.json" removed=U+2060
```

Renaming the asset in the release is the fix; the warning is how you find out. A
404 escapes every published name and names the codepoints that were removed, so an
invisible character shows up in the error body instead of making a correct name
look missing. The two manifest names the routes compare against are checked at
startup: a damaged literal stops the process instead of answering 404 forever.

`HEAD` answers with the size, `Accept-Ranges: bytes` and `Content-Disposition`.
`Range` is forwarded to GitHub, so a download resumes with a 206 and the same
`Content-Range` GitHub sent. A resumed download reassembles into exactly the bytes
the manifest's SHA-256 covers: the server never rewrites, re-compresses or buffers
the body.

## Configuration

Environment only — no flags, no config file.

| Variable | Required | Default | Meaning |
| --- | --- | --- | --- |
| `GITHUB_TOKEN` | yes | — | PAT that can read the two private repositories. Fine-grained: Repository access → only `Nebula-Launcher` and `Nebula-Client`, Permissions → Contents: **Read-only**. Never leaves this process. |
| `PUBLIC_BASE_URL` | yes | `https://installer.nebula.xyz.ci` | The public origin releases are served from. Clients are built with it, a manifest is accepted when its `package.url` is under it, and the website's download button is generated from it. |
| `SITE_URL` | no | `https://nebula.xyz.ci` | The public origin of the website, used for the page's canonical link. |
| `SERVE_COMPONENT` | no | — | `launcher`, `client` or `installer`. The instance serves that component only and answers `404 component_not_served` for the others. Empty serves all three. A value that names none stops the process at startup. |
| `LISTEN` | no | `:8080` | Bind address, e.g. `:8080` behind a proxy or `:39080` / `:39081` for the split deployment. |
| `WEB_LISTEN` | no | — | Optional second address the same handler is served on, for a proxy that maps the site domain to its own local port. Empty means "on `LISTEN` as well". |
| `WEB_ROOT` | no | — | Serve the site from this directory instead of the embedded copy, so the page can be updated without rebuilding the binary. |
| `LAUNCHER_REPO` | no | `artem205455/Nebula-Launcher` | `owner/name` of the launcher repository. |
| `LAUNCHER_TAG` | no | `launcher-stable` | The release tag the server reads. |
| `CLIENT_REPO` | no | `artem205455/Nebula-Client` | `owner/name` of the client repository. |
| `CLIENT_TAG` | no | `client-stable` | The release tag the server reads. |
| `INSTALLER_REPO` | no | `artem205455/Nebula-Installer` | `owner/name` of the installer's own repository. |
| `INSTALLER_TAG` | no | `installer-stable` | The tag holding `NebulaInstaller.exe` and its checksum. |
| `ASSET_CACHE_TTL` | no | `60s` | How long a resolved asset id is reused. Assets are replaced in place, so a new upload becomes visible within this window. |
| `GITHUB_TIMEOUT` | no | `30s` | Timeout for the JSON API calls. Streaming has no total timeout. |
| `STRICT_MANIFEST_URL` | no | `false` | When true, a manifest whose `package.url` is not under `PUBLIC_BASE_URL` is refused instead of logged. |
| `GITHUB_API` | no | `https://api.github.com` | For GitHub Enterprise or a test double. |
| `NEBULA_LOG` | no | `info` | Set to `debug` for per-request detail. |

`-print-config` prints the resolved values — never the token, only whether it is
configured and how long it is — so a unit can be checked before it is started:

```bash
set -a; . /etc/nebula/client.env; set +a
/opt/nebula-server/nebula-server -print-config
```

The token is only sent to the GitHub API host: `net/http` drops the
`Authorization` header when the asset request is redirected to the pre-signed
storage host, which is what makes streaming from a private release work without
ever handing the token to a CDN.

## The two-instance deployment

```
/etc/nebula/client.env      SERVE_COMPONENT=client    LISTEN=:39080  PUBLIC_BASE_URL=http://151.115.98.31:39080
/etc/nebula/launcher.env    SERVE_COMPONENT=launcher  LISTEN=:39081  PUBLIC_BASE_URL=http://151.115.98.31:39081
```

| File | Purpose |
| --- | --- |
| `env/client.env.example` | the client instance's environment file |
| `env/launcher.env.example` | the launcher instance's environment file |
| `systemd/nebula-client-server.service` | unit for port 39080 |
| `systemd/nebula-launcher-server.service` | unit for port 39081 |
| `DEPLOY-DEBIAN.md` | step-by-step installation on Debian 13 |

Full instructions, including the firewall rules and the update procedure, are in
`DEPLOY-DEBIAN.md`. The short version:

```bash
sudo useradd --system --no-create-home --shell /usr/sbin/nologin nebula
sudo install -d -m 0755 /opt/nebula-server
sudo install -m 0755 nebula-server /opt/nebula-server/nebula-server
sudo install -d -m 0750 -o root -g nebula /etc/nebula
sudo install -m 0640 -o root -g nebula server/env/client.env.example   /etc/nebula/client.env
sudo install -m 0640 -o root -g nebula server/env/launcher.env.example /etc/nebula/launcher.env
sudo nano /etc/nebula/client.env /etc/nebula/launcher.env     # GITHUB_TOKEN=…
sudo cp server/systemd/nebula-client-server.service server/systemd/nebula-launcher-server.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now nebula-client-server nebula-launcher-server
sudo ufw allow 39080/tcp && sudo ufw allow 39081/tcp
```

## Install on a container

The binary is static (`CGO_ENABLED=0`) and needs nothing else in the image.

```bash
cp server/env/client.env.example   server/env/client.env
cp server/env/launcher.env.example server/env/launcher.env
$EDITOR server/env/client.env server/env/launcher.env        # fill in the token
docker compose -f server/docker-compose.yml up -d --build
```

That runs both instances: `nebula-client-server` on 39080 and
`nebula-launcher-server` on 39081, each with its own environment file and health
check. A single container serving both components also works:

```bash
docker build -t nebula-server ./server
docker run -d --name nebula-server -p 8080:8080 \
  -e GITHUB_TOKEN=… -e PUBLIC_BASE_URL=http://151.115.98.31:8080 \
  --restart unless-stopped nebula-server
```

The health check runs `nebula-server -healthcheck http://127.0.0.1:<port>/healthz`,
so no `curl` is needed in the image.

### Plain http, or TLS termination

This deployment publishes plain http, because that is the address the installer and
the launcher are built with. The server accepts an http `package.url` only when it
is under its own `PUBLIC_BASE_URL`; any other http host is refused. See
`DEPLOY-DEBIAN.md`, section 9, for what that does and does not cost.

To terminate TLS in front of it instead, keep the instances on the loopback and
point `PUBLIC_BASE_URL` at the public https origin:

```nginx
location /client/ {
    proxy_pass http://127.0.0.1:39080;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_buffering off;          # stream, do not hold the package in nginx
    proxy_request_buffering off;
    proxy_read_timeout 1h;        # a slow line is not an error
}

location /launcher/ {
    proxy_pass http://127.0.0.1:39081;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_buffering off;
    proxy_read_timeout 1h;
}
```

`proxy_buffering off` is the one line that matters for speed: with buffering on,
nginx copies the whole package to a temporary file before the first byte reaches
the player, which halves the throughput and delays the start.

## Errors

Every failure is JSON with a stable code in the body and in `X-Nebula-Error`:

| Code | Status | Cause |
| --- | --- | --- |
| `server_not_configured` | 503 | `GITHUB_TOKEN` is missing |
| `not_published` | 404 | the tag, the asset or the route does not exist; the message names what does |
| `component_not_served` | 404 | the request named the other component; it belongs on that instance's port |
| `github_auth` | 502 | the token cannot read that repository |
| `github_rate_limited` | 502 | the token's hourly limit is exhausted; the message says when it resets |
| `github_unreachable` | 504 | GitHub could not be reached or timed out |
| `github_error` | 502 | GitHub answered something unexpected |
| `manifest_invalid` | 502 | the published manifest is not valid JSON, not schema 2, or names a plain http package URL that is not on this server |
| `manifest_component` | 502 | a client manifest is published where the launcher's belongs |
| `manifest_url_mismatch` | 502 | only with `STRICT_MANIFEST_URL=1`: the signed package URL is not on this server |

A release that was signed with a different `PUBLIC_BASE_URL` is the one mistake
this server can catch for you: the manifest is still valid and still verifies at
the client, but its `package.url` points elsewhere, so the client would download
from a host the server does not control. That is a warning by default and an
error with `STRICT_MANIFEST_URL=1`.

## Building the release ZIP yourself

CI publishes `build/server/nebula-server.zip` as an artifact (job `build`, artifact
`nebula-server`). To build it locally:

```bash
./server/scripts/build-zip.sh        # linux + macOS
```
```powershell
server\scripts\build-zip.ps1         # Windows
```

Both produce `dist/nebula-server-<version>.zip` containing `nebula-server` (Linux
amd64), `nebula-server.exe` (Windows amd64), this README and an example env file.

## Verifying a deployment

```bash
curl -s   http://151.115.98.31:39080/healthz | jq
curl -s   http://151.115.98.31:39081/healthz | jq
#   the client's /healthz says "serveComponent": "client", the launcher's "launcher"

curl -sI  http://151.115.98.31:39081/launcher/stable/launcher-manifest.json
curl -s   http://151.115.98.31:39080/client/stable/client-manifest.json | head -c 400

# the wrong port refuses the component instead of serving it
curl -si  http://151.115.98.31:39080/launcher/stable/launcher-manifest.json | head -3
#   HTTP/1.1 404 Not Found ... "error": "component_not_served"

# Range support: must answer 206 with Content-Range
curl -sI -H "Range: bytes=0-99" http://151.115.98.31:39080/client/stable/nebula-client-1.0.0.zip
```
