# nebula-server — the distribution server

One small Go binary that serves the two signed manifests and the two packages to
players, streaming them out of the **private** GitHub release repositories with a
token nothing else ever sees.

```
player ──► https://<PUBLIC_BASE_URL>/launcher/stable/launcher-manifest.json
                                         │  (streamed verbatim from GitHub)
                                         ▼
player ──► https://<PUBLIC_BASE_URL>/launcher/stable/nebula-launcher-1.0.0.zip
launcher ─► https://<PUBLIC_BASE_URL>/client/stable/client-manifest.json
launcher ─► https://<PUBLIC_BASE_URL>/client/stable/nebula-client-1.0.0.zip
```

Nothing is stored on the server and nothing is re-signed: the manifest bytes are
copied exactly as GitHub holds them, and packages are streamed with a fixed 128 KiB
buffer (memory per download is flat, the speed is the player's line).

## Routes

| Method | Path | Serves |
| --- | --- | --- |
| GET/HEAD | `/healthz` | JSON status: version, configured repos and tags, whether a token is set |
| GET | `/` | JSON index of the two routes below |
| GET/HEAD | `/launcher/stable/launcher-manifest.json` | the signed launcher manifest, byte for byte |
| GET/HEAD | `/launcher/stable/nebula-launcher-<version>.zip` | the launcher package |
| GET/HEAD | `/client/stable/client-manifest.json` | the signed client manifest, byte for byte |
| GET/HEAD | `/client/stable/nebula-client-<version>.zip` | the client package |

Only those names are served: a request for anything else is answered with 404
without asking GitHub, so the proxy cannot be used to read arbitrary assets from
the private repositories.

`HEAD` answers with the size, `Accept-Ranges: bytes` and `Content-Disposition`.
`Range` is forwarded to GitHub, so a download resumes with a 206 and the same
`Content-Range` GitHub sent.

## Configuration

Environment only — no flags, no config file.

| Variable | Required | Default | Meaning |
| --- | --- | --- | --- |
| `GITHUB_TOKEN` | yes | — | PAT that can read the two private repositories. Fine-grained: Repository access → only `Nebula-Launcher` and `Nebula-Client`, Permissions → Contents: **Read-only**. Never leaves this process. |
| `PUBLIC_BASE_URL` | recommended | — | The HTTPS origin players use, e.g. `https://releases.nebula-client.net`. Used to check that a published manifest points at this server, and reported by `/healthz`. |
| `LISTEN` | no | `:8080` | Bind address. Keep it on the loopback or the container network and let the reverse proxy terminate TLS. |
| `LAUNCHER_REPO` | no | `artem205455/Nebula-Launcher` | `owner/name` of the launcher repository. |
| `LAUNCHER_TAG` | no | `launcher-stable` | The release tag the server reads. |
| `CLIENT_REPO` | no | `artem205455/Nebula-Client` | `owner/name` of the client repository. |
| `CLIENT_TAG` | no | `client-stable` | The release tag the server reads. |
| `ASSET_CACHE_TTL` | no | `60s` | How long a resolved asset id is reused. Assets are replaced in place, so a new upload becomes visible within this window. |
| `GITHUB_TIMEOUT` | no | `30s` | Timeout for the JSON API calls. Streaming has no total timeout. |
| `STRICT_MANIFEST_URL` | no | `false` | When true, a manifest whose `package.url` is not under `PUBLIC_BASE_URL` is refused instead of logged. |
| `GITHUB_API` | no | `https://api.github.com` | For GitHub Enterprise or a test double. |
| `NEBULA_LOG` | no | `info` | Set to `debug` for per-request detail. |

The token is only sent to the GitHub API host: `net/http` drops the
`Authorization` header when the asset request is redirected to the pre-signed
storage host, which is what makes streaming from a private release work without
ever handing the token to a CDN.

## Install on a container

The binary is static (`CGO_ENABLED=0`) and needs nothing else in the image.

```bash
docker build -t nebula-server ./server
docker run -d --name nebula-server \
  -p 127.0.0.1:8080:8080 \
  -e GITHUB_TOKEN=... \
  -e PUBLIC_BASE_URL=https://releases.nebula-client.net \
  --restart unless-stopped \
  nebula-server
```

Or with compose, from the repository root:

```bash
docker compose -f server/docker-compose.yml up -d
```

The container health check runs `nebula-server -healthcheck http://127.0.0.1:8080/healthz`,
so no `curl` is needed in the image.

### Behind nginx (TLS termination)

```nginx
location /launcher/ {
    proxy_pass http://127.0.0.1:8080;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_buffering off;          # stream, do not hold the package in nginx
    proxy_request_buffering off;
    proxy_read_timeout 1h;        # a slow line is not an error
    client_max_body_size 1m;
}

location /client/ {
    proxy_pass http://127.0.0.1:8080;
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
| `github_auth` | 502 | the token cannot read that repository |
| `github_rate_limited` | 502 | the token's hourly limit is exhausted; the message says when it resets |
| `github_unreachable` | 504 | GitHub could not be reached or timed out |
| `github_error` | 502 | GitHub answered something unexpected |
| `manifest_invalid` | 502 | the published manifest is not valid JSON or not schema 2 |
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
curl -s https://releases.nebula-client.net/healthz | jq
curl -sI https://releases.nebula-client.net/launcher/stable/launcher-manifest.json
curl -s  https://releases.nebula-client.net/launcher/stable/launcher-manifest.json | head -c 400

# Range support: the second call must answer 206 and Content-Range
curl -sI -H "Range: bytes=0-99" https://releases.nebula-client.net/client/stable/nebula-client-1.0.0.zip
```
