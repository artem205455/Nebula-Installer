# Installing nebula-server on Debian 13

One static binary, run as two instances. The client instance listens on **39080**
and serves only `/client/...`; the launcher instance listens on **39081** and
serves only `/launcher/...`.

Port **39079** belongs to the existing installer server. Nothing here reads,
reconfigures or restarts it.

```
                    ┌───────────────────────────────────────────────┐
 player's installer │ http://151.115.98.31:39081/launcher/stable/…   │  launcher only
                    │ http://151.115.98.31:39080/client/stable/…     │  client only
                    └───────────────────────────────────────────────┘
 39079  installer server    — existing process, untouched
 39080  nebula-server       — SERVE_COMPONENT=client
 39081  nebula-server       — SERVE_COMPONENT=launcher
```

Both instances stream from the private GitHub releases with the same
fine-grained token. Neither keeps a copy of anything.

## 1. Build the binary

On any machine with Go 1.22 or newer:

```bash
git clone https://github.com/artem205455/Nebula-Installer.git
cd Nebula-Installer
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" \
  -o nebula-server ./cmd/nebula-server
```

CI's `build` job runs the same build for Linux and for Windows
(`GOOS=windows`), so a broken build is caught before a release; it uploads no
binaries to Actions Artifacts, so build the one you install with the command
above.

## 2. Install it

```bash
sudo useradd --system --no-create-home --shell /usr/sbin/nologin nebula
sudo install -d -m 0755 /opt/nebula-server
sudo install -m 0755 nebula-server /opt/nebula-server/nebula-server
sudo install -d -m 0750 -o root -g nebula /etc/nebula
```

The binary is static (`CGO_ENABLED=0`) and writes nothing to disk, so it needs no
state directory and no writable path.

## 3. The two environment files

Each instance reads its own file. Copy the examples and fill in the token:

```bash
sudo install -m 0640 -o root -g nebula \
  server/env/client.env.example /etc/nebula/client.env
sudo install -m 0640 -o root -g nebula \
  server/env/launcher.env.example /etc/nebula/launcher.env
sudo nano /etc/nebula/client.env      # GITHUB_TOKEN=github_pat_…
sudo nano /etc/nebula/launcher.env    # GITHUB_TOKEN=github_pat_…
```

The token is a GitHub **fine-grained** PAT:

- Repository access: **only** `artem205455/Nebula-Launcher` and
  `artem205455/Nebula-Client`
- Permissions: **Contents — Read-only**
- Nothing else: no Actions, no Metadata write, no access to `Nebula-Installer`

Both files must be readable by the `nebula` user and by nobody else:

```bash
sudo chown root:nebula /etc/nebula/client.env /etc/nebula/launcher.env
sudo chmod 640 /etc/nebula/client.env /etc/nebula/launcher.env
ls -l /etc/nebula
```

The token must not appear in the unit files, in the repository, in a shell
history that is shared, or in anything that ends up in `journalctl`. The server
never logs it: `/healthz` and `-print-config` report only whether it is
configured and how long it is.

Check the values each instance resolved before starting it:

```bash
sudo -u nebula env $(sudo cat /etc/nebula/client.env | grep -v '^#') \
  /opt/nebula-server/nebula-server -print-config
```

## 4. The two systemd units

```bash
sudo cp server/systemd/nebula-client-server.service /etc/systemd/system/
sudo cp server/systemd/nebula-launcher-server.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now nebula-client-server nebula-launcher-server
systemctl status nebula-client-server nebula-launcher-server --no-pager
```

Both units:

- start at boot (`WantedBy=multi-user.target`) and are enabled by `enable --now`
- restart on failure (`Restart=always`, `RestartSec=5s`)
- run as the unprivileged `nebula` user with `NoNewPrivileges`,
  `ProtectSystem=strict`, `ProtectHome`, `PrivateTmp`, `PrivateDevices`,
  a system-call filter and `MemoryDenyWriteExecute`
- carry no secrets: the token comes from the environment file
- stop within 25 seconds, draining a download in flight

A failure to start is visible at once:

```bash
sudo journalctl -u nebula-client-server -n 50 --no-pager
```

## 5. Open the two ports

```bash
sudo apt-get install -y ufw        # if it is not installed yet
sudo ufw allow 39080/tcp comment 'nebula client releases'
sudo ufw allow 39081/tcp comment 'nebula launcher releases'
sudo ufw status numbered
```

Do not touch the rule that already allows 39079.

## 5a. The Skins API, placed behind the installer instance (optional)

The Skins service keeps its own MySQL, its own files and its own loopback
listener; it is published **behind** the instance that already owns the public
address, as a path. It needs no port, no certificate and no DNS record of its
own:

1. run `nebula-skins` from `skins/` as usual, bound to `127.0.0.1:39083`
   (`skins/skins.env.example`); its `SKINS_PUBLIC_BASE_URL` is that instance's
   `PUBLIC_BASE_URL` plus `/api/skins`;
2. in that instance's environment file, set
   `SKINS_URL=http://127.0.0.1:39083` and restart it;
3. `<that PUBLIC_BASE_URL>/api/skins/healthz` now answers from the service,
   and `<that PUBLIC_BASE_URL>/api` lists it next to the routes.

Nothing is opened in the firewall: 39083 stays on the loopback. Every existing
route — `/`, `/api`, `/healthz`, `/installer/...`, `/client/...`,
`/launcher/...` — answers exactly as before, and an instance without
`SKINS_URL` answers 503 `skins_not_configured` under the prefix. The launcher is
built with `-X …config.SkinsBaseURL=<that PUBLIC_BASE_URL>/api/skins`; a build
without it carries the same form of the address.

## 6. Verify the deployment

From the server itself:

```bash
curl -s http://127.0.0.1:39080/healthz | python3 -m json.tool
curl -s http://127.0.0.1:39081/healthz | python3 -m json.tool
```

`/healthz` is the public probe and says only what is safe: `"status": "ok"` and
`"serveComponent": "client"` on 39080, `"serveComponent": "launcher"` on 39081.
Whether a token is configured is checked by a release route (503
`server_not_configured` means it is not) and by `nebula-server -print-config` on
the host, never by the public probe.

From anywhere:

```bash
# the client port serves the client and refuses the launcher
curl -sI  http://151.115.98.31:39080/client/stable/client-manifest.json
curl -s   http://151.115.98.31:39081/launcher/stable/launcher-manifest.json | head -c 300
curl -si  http://151.115.98.31:39080/launcher/stable/launcher-manifest.json | head -5
#   ^ 404 with "error": "component_not_served"

# Range: the second call must be 206 with Content-Range
curl -sI -H 'Range: bytes=0-99' \
  http://151.115.98.31:39080/client/stable/nebula-client-1.0.0.zip

# HEAD: the manifest's size without the body
curl -sI http://151.115.98.31:39081/launcher/stable/nebula-launcher-1.0.0.zip
```

## 7. Updating the server

```bash
systemctl stop nebula-client-server nebula-launcher-server
sudo install -m 0755 nebula-server /opt/nebula-server/nebula-server
systemctl start nebula-client-server nebula-launcher-server
```

A restart interrupts downloads in flight; the chain in this product resumes
them with a `Range` request, and both instances forward it to GitHub.

## 8. Publishing a new release

The server holds no copy: a new release is visible as soon as GitHub has it, at
most `ASSET_CACHE_TTL` (60 s) later. The order is in
[`docs/RELEASE.md`](../docs/RELEASE.md):

1. client release → tag `client-stable` in `Nebula-Client`
2. launcher release → tag `launcher-stable` in `Nebula-Launcher`
3. installer release → tag `installer-stable` in `Nebula-Installer`

The signed package URL a release carries is
`${PUBLIC_BASE_URL}/<component>/stable/nebula-<component>-<version>.zip`, so the
repository variable `PUBLIC_BASE_URL` of each repository must be the address of
that component's instance:

| Repository | `PUBLIC_BASE_URL` |
| --- | --- |
| `Nebula-Client` | `http://151.115.98.31:39080` |
| `Nebula-Launcher` | `http://151.115.98.31:39081` |
| `Nebula-Installer` | `http://151.115.98.31:39081` |

With `STRICT_MANIFEST_URL=1` a release signed against the wrong instance is
refused by the server instead of merely logged. Turn it on once the first release
of each component has been verified.

## 9. Plain HTTP, and what it means

This deployment serves package manifests and downloads over plain HTTP, because
that is the address the product uses. What that costs:

- a network attacker can see which release a player downloads (both manifest and
  package URL are in the clear);
- a network attacker cannot make the client accept different code: the manifest
  signature is verified by the installer and by the launcher, and the package
  SHA-256 in it is checked after the download. A tampered manifest fails
  `ErrSignature`; tampered bytes fail the digest.

The plain-HTTP allowance is deliberately narrow, and it is compiled in, not
configurable at run time:

- the installer and the launcher accept `http://` only for the exact host of the
  manifest URL they were built with (`LAUNCHER_MANIFEST_URL`,
  `CLIENT_MANIFEST_URL`). Any other `http://` URL in a signed manifest is refused
  even though the signature is valid.
- the server accepts a manifest whose package URL is plain http only when that URL
  is under its own `PUBLIC_BASE_URL`. A plain-http URL on any other host is
  refused.
- `nebula-release` refuses to sign a plain-http package URL unless it is invoked
  with `-allow-plain-http`, and even then only for the host of `-base-url`.

To move to TLS later, change the three repository variables and rebuild: put the
server behind nginx or Caddy on the same host and point `PUBLIC_BASE_URL` at
`https://…`. No code change is needed, and a rebuilt installer/launcher pair with
`https` URLs refuses plain http entirely.

## 10. Without systemd (a container, or a small VPS image)

Both instances can run as containers instead. From the repository root:

```bash
cp server/env/client.env.example   server/env/client.env
cp server/env/launcher.env.example server/env/launcher.env
$EDITOR server/env/client.env server/env/launcher.env     # fill in the token
docker compose -f server/docker-compose.yml up -d --build
```

Or two plain containers:

```bash
docker build -t nebula-server -f server/Dockerfile .
docker run -d --name nebula-client-server --restart unless-stopped \
  --env-file server/env/client.env -p 39080:39080 \
  --read-only --security-opt no-new-privileges nebula-server
docker run -d --name nebula-launcher-server --restart unless-stopped \
  --env-file server/env/launcher.env -p 39081:39081 \
  --read-only --security-opt no-new-privileges nebula-server
```

On an image without systemd but with a shell, run the same two commands under
whatever supervisor that image does have (runit, s6, supervisord), keeping the
environment files out of the repository and world-readable by nobody.

## 11. Troubleshooting

| Symptom | Meaning |
| --- | --- |
| every release route answers `503 server_not_configured` | the environment file is not being read, or `GITHUB_TOKEN` is empty; `/healthz` says only that the instance answers, so the cause is read with `nebula-server -print-config` on the host and in `journalctl` |
| `404 component_not_served` on a route you expected | the request went to the other component's port |
| `404 not_published` | the tag, the asset or the release is missing; the message lists the assets that do exist |
| `502 github_auth` | the token cannot read that repository — check the repository selection and the Contents permission |
| `502 github_rate_limited` | the token's hourly limit is exhausted; the message says when it resets |
| `502 manifest_component` | the wrong component's manifest is published under that tag |
| `502 manifest_url_mismatch` | `STRICT_MANIFEST_URL=1` and the release was signed with a different `PUBLIC_BASE_URL` |
| a download stalls at a byte count | the client's `Range` request reached GitHub and the player's line dropped; the client retries and resumes |
| the unit restarts in a loop | `journalctl -u … ` shows why; a bad `SERVE_COMPONENT` stops the process at startup by design |
