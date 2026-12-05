# Updating the production deployment

This file is the operator's runbook for the one deployment that serves the whole
product on `installer.nebula.xyz.ci` (`server/PLUGGED-HOST.md`): the distribution
API on `:39079`, the website on `:39082`, and the Nebula Skins API on
`127.0.0.1:39083` behind the distribution listener.

Nothing in this file has been executed. It was written from the outside: every
answer quoted in §1 is a real response from the live host on 2026-11-30, and the
commands are the ones an operator runs on the server. No step claims to be done.

## 1. What the live host answers today

| Request | Answer | What it means |
| --- | --- | --- |
| `GET https://installer.nebula.xyz.ci:39079/healthz` | `{"component":"nebula-distribution","status":"ok"}` | the distribution server runs, and it is an **older build**: this source answers with `"version"` and `"serveComponent"` as well |
| `GET https://installer.nebula.xyz.ci:39079/` | the installer EXE (`application/vnd.microsoft.portable-executable`) | the old build maps `/` to the installer asset; this source serves the website at `/` |
| `GET /installer/stable/NebulaInstaller.exe` | 200, PE | the installer release is streamed from the private `installer-stable` release |
| `GET /installer/stable/NebulaInstaller.exe.sha256` | `f0b0f441…3028  build/bin/NebulaInstaller.exe` | the checksum asset is published beside it |
| `GET /launcher/stable/launcher-manifest.json` | 200, signed, package `https://installer.nebula.xyz.ci:39079/launcher/stable/nebula-launcher-1.0.0.zip` | the launcher release is published with the gateway port |
| `GET /client/stable/client-manifest.json` | 200, signed, `format: jar`, package `https://installer.nebula.xyz.ci:39079/client/stable/1.8.9.jar`, `size` `180489`, `sha256` `b7b72fae…b4e0` | the client release publishes the jar itself, and its package URL names the gateway port |
| `GET /client/stable/1.8.9.jar` | 404, Go's own body | the old build has no `1.8.9.jar` in its allowlist, so the launcher's direct install cannot download the file the manifest names |
| `GET /client/stable/nebula-client-1.0.0.zip` | 200, `application/zip` | the ZIP of the release is served, as the old build already did |
| `GET https://installer.nebula.xyz.ci/client/stable/nebula-client-1.0.0.zip` (443) | `application/zip`, 200 | the package is reachable over TLS on the standard port |
| `GET https://installer.nebula.xyz.ci:39079/api` | 404 | the old build has no `/api` route |
| `GET https://installer.nebula.xyz.ci:39079/api/skins` | 404 | the old build has no Skins proxy at all |
| `GET https://installer.nebula.xyz.ci:39079/api/skins/healthz` | 404 | neither the prefix nor the service is reachable through it |
| `GET https://nebula.xyz.ci/` | 200, the site | the website is served on its own hostname |
| `GET https://nebula.xyz.ci/healthz` | 404, Go's own body | the site answers from a Go process, not from the distribution listener |
| `GET https://panel.nebula.xyz.ci/api/health` | `{"status":"ok"}` | the account panel is a separate application with its own API |
| `GET https://151.115.90.150/` | connection refused | that address no longer serves HTTPS |

Two conclusions, both from the answers above and not from code:

1. **The 404s are the binary.** `/api`, `/api/skins` and `/api/skins/healthz`
   answer Go's `404 page not found`. This source registers `GET /api`, every
   method under `/api/skins/`, and proxies that prefix to `SKINS_URL`. A build of
   this source therefore cannot answer 404 on those paths; the process serving
   `:39079` predates them. The Skins service is not deployed either: even with no
   `SKINS_URL` the prefix would answer `503 skins_not_configured`, never 404.
2. **443 is not broken.** `installer.nebula.xyz.ci` answers over TLS on 443
   (health, both manifests, the client ZIP), so the terminator in front of
   `:39079` works. `151.115.90.150` refuses because that address is not the one
   the name resolves to any more, and some networks are refused outright: two
   third-party fetchers got `ERR_CONNECTION_REFUSED` from the same host while a
   direct request answered 200/401. That is a firewall or an allow-list in front
   of the host, not the application.

## 2. The one blocker to clear before the update

The two signed manifests disagree about the public base:

| Manifest | Package URL |
| --- | --- |
| launcher | `https://installer.nebula.xyz.ci:39079/launcher/stable/nebula-launcher-1.0.0.zip` |
| client | `https://installer.nebula.xyz.ci/client/stable/nebula-client-1.0.0.zip` |

`server/plugged-host.env.example` sets `STRICT_MANIFEST_URL=1`, and this source
refuses a manifest whose package URL is not under `PUBLIC_BASE_URL`
(`manifest_url`). With `PUBLIC_BASE_URL=https://installer.nebula.xyz.ci:39079`
the client manifest would be refused; with the base set to
`https://installer.nebula.xyz.ci` the launcher manifest would be.

**Resolved for the client on 2026-12-04**: the `1.0.0` client release names
`https://installer.nebula.xyz.ci:39079/client/stable/1.8.9.jar`, so this source
accepts it with `PUBLIC_BASE_URL=https://installer.nebula.xyz.ci:39079`
(`Nebula-Client`'s `release.yml` sets that base). The launcher's manifest is not
published at all today, and it has to be signed with the same base the day it is.

## 3. Backups, before anything else

```bash
sudo install -d -m 0700 /root/nebula-backup-$(date +%F)
sudo cp -a /etc/nebula /root/nebula-backup-$(date +%F)/
sudo cp -a /etc/systemd/system/nebula-*.service /root/nebula-backup-$(date +%F)/
sudo cp -a /opt/nebula-server/nebula-server /root/nebula-backup-$(date +%F)/nebula-server.old
sudo systemctl show -p ExecStart nebula-server > /root/nebula-backup-$(date +%F)/execstart.txt 2>/dev/null || true
```

The proxy or tunnel that terminates TLS on 443 is **not** in this repository.
Back up its configuration before touching it, and do not change it for this
update: the hostname-to-port mapping stays exactly as it is.

If the two-instance deployment of `server/DEPLOY-DEBIAN.md` is the one running
instead of the single process, the same backup applies to `client.env`,
`launcher.env` and both `nebula-client-server` / `nebula-launcher-server` units.

## 4. The new distribution binary

Build it on the server or copy the CI artefact (`nebula-server.zip` of the
`build` job, which holds the Linux and the Windows binary):

```bash
sudo install -d -m 0755 /opt/nebula-server
sudo install -m 0755 nebula-server /opt/nebula-server/nebula-server.new
sudo /opt/nebula-server/nebula-server.new -print-config   # no token, no password
```

`-print-config` prints the addresses and the ports, and never the token or the
DSN password. Check that it reports `listen` `:39079`, `public base`
`https://installer.nebula.xyz.ci:39079` and `SERVE_COMPONENT` empty (or `all`).

## 5. The Skins service

```bash
# 1. the database and its user (once)
sudo mysql --protocol=socket <<'SQL'
CREATE DATABASE IF NOT EXISTS nebula_skins
  CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci;
CREATE USER IF NOT EXISTS 'nebula'@'127.0.0.1' IDENTIFIED BY 'REPLACE_WITH_A_LONG_PASSWORD';
GRANT SELECT, INSERT, UPDATE, DELETE, CREATE, ALTER, INDEX, REFERENCES
  ON nebula_skins.* TO 'nebula'@'127.0.0.1';
FLUSH PRIVILEGES;
SQL

# 2. the binary
sudo install -d -m 0755 /opt/nebula-skins
sudo install -m 0755 nebula-skins /opt/nebula-skins/nebula-skins

# 3. the environment file — the only secret is the DSN password
sudo install -d -m 0750 -o root -g nebula /etc/nebula
sudo install -m 0640 -o root -g nebula \
  Nebula-Installer/skins/skins.env.example /etc/nebula/skins.env
sudo nano /etc/nebula/skins.env
#   SKINS_DSN=nebula:THE_SAME_PASSWORD@tcp(127.0.0.1:3306)/nebula_skins?parseTime=true&loc=UTC&charset=utf8mb4
#   SKINS_STORAGE_DIR=/var/lib/nebula-skins
#   SKINS_LISTEN=127.0.0.1:39083
#   SKINS_PUBLIC_BASE_URL=https://installer.nebula.xyz.ci:39079/api/skins
#   SKINS_SITE_URL=https://nebula.xyz.ci
#   SKINS_TRUSTED_PROXIES=127.0.0.0/8,::1/128
#   SKINS_OWNER_NEBULA_UUID=<the owner's Nebula UUID, or empty>

# 4. the unit, which creates /var/lib/nebula-skins
sudo cp Nebula-Installer/skins/deploy/systemd/nebula-skins.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo -u nebula env $(sudo grep -v '^#' /etc/nebula/skins.env | xargs) \
  /opt/nebula-skins/nebula-skins -print-config
sudo systemctl enable --now nebula-skins
sudo systemctl status nebula-skins --no-pager
sudo -u nebula /opt/nebula-skins/nebula-skins -healthcheck http://127.0.0.1:39083/healthz
```

`SKINS_OWNER_NEBULA_UUID` is the only source of the administrative role: with
it empty the cape catalog cannot be changed (`401`/`403`, never `404`), and no
client can send the role itself.

No firewall rule is added: the service binds the loopback, and
`/etc/nebula/skins.env` keeps `SKINS_ALLOW_NON_LOOPBACK=0`.

## 6. Point the distribution listener at the service

In the single-process deployment, add one line to the environment file the unit
reads:

```bash
sudo cp -a /etc/nebula/plugged-host.env /root/nebula-backup-$(date +%F)/plugged-host.env
sudo sed -i 's|^SKINS_URL=.*|SKINS_URL=http://127.0.0.1:39083|' /etc/nebula/plugged-host.env
sudo grep -c '^SKINS_URL=http://127.0.0.1:39083$' /etc/nebula/plugged-host.env
```

In the two-instance deployment only the instance that should publish the API gets
the line (one publishing listener is enough; leave the other one empty, and its
prefix keeps answering `503 skins_not_configured`).

## 7. Restart and verify

```bash
sudo install -m 0755 /opt/nebula-server/nebula-server.new /opt/nebula-server/nebula-server
sudo systemctl restart nebula-server          # or nebula-client-server + nebula-launcher-server
```

Then, from any machine — every line below states the answer that proves the
step, and a different answer is the finding:

```bash
curl -fsS https://installer.nebula.xyz.ci:39079/healthz
# {"status": "ok", "version": "<the new commit>", "serveComponent": "all"}

curl -fsS https://installer.nebula.xyz.ci:39079/api
# the route index: it names /api/skins and never 127.0.0.1:39083

curl -fsS https://installer.nebula.xyz.ci:39079/api/skins
# {"name": "Nebula Skins", "prefix": "/api/skins"}

curl -fsS https://installer.nebula.xyz.ci:39079/api/skins/healthz
# 200 from the service: status ok and the database reachable

curl -sS -o /dev/null -w '%{http_code}\n' -X PATCH \
  https://installer.nebula.xyz.ci:39079/api/skins/v1/admin/capes/1
# 401 or 403 — a 404 would mean the prefix is not wired

curl -fsS https://installer.nebula.xyz.ci:39079/client/stable/client-manifest.json
curl -fsS https://installer.nebula.xyz.ci:39079/launcher/stable/launcher-manifest.json
# both 200, both signed, and both package URLs now under :39079

curl -fsS -o /dev/null -w '%{http_code} %{size_download}\n' \
  https://installer.nebula.xyz.ci:39079/client/stable/1.8.9.jar
# 200 180489 — the jar the client manifest names is streamed at its own size;
# a 404 here is the old build's allowlist, and the launcher's direct install
# cannot work until this answers

curl -fsS https://installer.nebula.xyz.ci:39079/installer/stable/NebulaInstaller.exe.sha256
# the same checksum as before the update

curl -fsS -o /dev/null -w '%{http_code}\n' https://nebula.xyz.ci/
# 200, and the page is the one that was there before the update
```

## 8. Rollback

```bash
sudo install -m 0755 /root/nebula-backup-<date>/nebula-server.old /opt/nebula-server/nebula-server
sudo systemctl restart nebula-server           # or both component units
sudo systemctl disable --now nebula-skins
```

The skin files in `/var/lib/nebula-skins` and the `nebula_skins` database are
left in place: they are the service's data, and a rollback of the distribution
server does not touch them.

## 9. What must not be changed by this update

* `PUBLIC_BASE_URL` — the product's public address stays
  `https://installer.nebula.xyz.ci:39079`; no new hostname, no `skins.` record.
* The TLS terminator's hostname-to-port mapping and its configuration files.
* The GitHub PATs in `/etc/nebula/*.env`: Contents read-only on the three
  private repositories, nothing else.
* `STRICT_MANIFEST_URL=1`, once the client manifest is re-signed.

## 10. Two things to decide before the binary is replaced

1. **The website.** The live site (`nebula.xyz.ci`) has `download.html`; the site
   embedded in this repository is `internal/web/site` with `index.html` only, and
   this source serves it at `/`. Replacing the binary therefore changes both
   `https://nebula.xyz.ci/` and `https://installer.nebula.xyz.ci/` (which today
   downloads the installer). Bring the live site into `internal/web/site` first,
   or accept the change knowingly.
2. **The account panel.** `panel.nebula.xyz.ci` is a separate application with
   its own accounts (`/api/auth/*`) and its own cosmetics (`/api/cosmetics/*`);
   it is not the Skins API of this repository. Deploying `nebula-skins` does not
   change the panel and does not replace it.

## What this file does not claim

No step above was run: there is no access to the server from where this was
written. Every answer in §1 is a real response from the live host; every command
in §3–§8 is the operator's, and each one states the answer that proves it.
