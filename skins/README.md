# Nebula Skins — the backend

The API behind Nebula Skins: one Go process, MySQL for the identities and the
tokens, and the PNG files on disk. It is the service described by
[`docs/CONTRACT-SKINS.md`](../docs/CONTRACT-SKINS.md) of the launcher
repository.

It is a **separate process** inside this repository, with its own MySQL and its
own skin files, and it is published **behind** `nebula-server`: that server
already owns the product's public address, so the API answers as a path on it —
`<PUBLIC_BASE_URL>/api/skins/...` — and `nebula-server` passes the request to
`127.0.0.1:39083` with the prefix removed. No host, no port and no certificate
is added for it, and no DNS record changes.

```
skins/
├── cmd/nebula-skins/        the service's main
├── internal/
│   ├── config/              SKINS_* environment variables, validation
│   ├── httpapi/             every route of §6, JSON errors, the request log, rate limits
│   ├── health/              the /healthz body and its status code
│   ├── id/                  Nebula UUIDs, opaque tokens, families, states, codes
│   ├── logx/                slog on stdout, with every credential removed
│   ├── ratelimit/           the fixed windows of §5
│   ├── siteauth/            the site session verifier, and its refusal
│   ├── skinfile/            PNG validation and the canonical re-encode
│   ├── storage/             the skin files, content-addressed and atomic
│   └── store/               the MySQL pool, the migrations, the rows
├── deploy/mysql/init.sql    the local container's database and user
├── docker-compose.yml       a local MySQL for development and tests
└── skins.env.example        every variable, with no real secret
```

## What it does

| Route | Where | What happens |
| --- | --- | --- |
| `GET /healthz` | `internal/health`, `httpapi` | `{"status","version","db","storage"}`, 200 or 503 |
| `POST /v1/link/start` | `httpapi/link.go`, `store` | one attempt, one state, one `NBL-XXXX-XXXX` code; `409 already_linked` with the Nebula UUID a reinstall needs |
| `GET /v1/link/{state}` | `httpapi/link.go`, `store` | `pending`, or `confirmed` with the pair **once**, or `410 expired` |
| `POST /v1/link/confirm` | `httpapi/link.go`, `siteauth`, `store` | the site's own session proves a Minecraft UUID, and the attempt becomes one user; `404`, `409`, `410` |
| `GET /v1/me` | `httpapi/account.go` | the caller's profile and the life of its token |
| `POST /v1/tokens/refresh` | `httpapi/account.go`, `store` | rotation in one transaction; `401 refresh_reused` and the family revoked |
| `POST /v1/logout` | `httpapi/account.go`, `store` | 204, and the whole family of the token revoked |
| `POST /v1/me/skin?model=` | `httpapi/skins.go`, `skinfile`, `storage` | one canonical PNG, one digest, one current skin |
| `DELETE /v1/me/skin` | `httpapi/skins.go`, `store` | the pointer cleared, every file kept |
| `GET /v1/me/skins` | `httpapi/account.go`, `store` | the caller's last 20 skins, newest first, the current one marked (additive to §6) |
| `GET /v1/capes` | `httpapi/capes.go`, `store` | the catalog a member may choose from: the available entries only |
| `GET /v1/capes/{id}/image.png` | `httpapi/capes.go`, `storage` | the file with `ETag` = its digest, `304`, `max-age=60` |
| `POST /v1/me/cape` | `httpapi/capes.go`, `store` | the chosen entry; an entry the owner took out answers `400 cape_not_available` |
| `DELETE /v1/me/cape` | `httpapi/capes.go`, `store` | the choice cleared, every entry kept |
| `GET /v1/admin/capes` | `httpapi/capes.go`, `store` | every entry, available or not — the owner only |
| `POST /v1/admin/capes?slug=&name=&kind=` | `httpapi/capes.go`, `skinfile`, `storage` | one 64×32 PNG published in the catalog — the owner only |
| `PATCH /v1/admin/capes/{id}` | `httpapi/capes.go`, `store` | name, kind and availability — the owner only |
| `DELETE /v1/admin/capes/{id}` | `httpapi/capes.go`, `store` | the entry removed and cleared from every user — the owner only |
| `GET /v1/users/{uuid}` | `httpapi/public.go` | the profile, `ETag` from `updatedAt`, `max-age=60` |
| `GET /v1/users/{uuid}/skin.png` | `httpapi/public.go`, `storage` | the file with `ETag` `<sha256>`, `immutable`, `304` |
| `GET /v1/lookup/minecraft/{uuid}` | `httpapi/public.go`, `store` | `nebulaUuid` and the skin, or `404 not_linked` |
| `POST /v1/lookup/minecraft` | `httpapi/public.go`, `store` | up to 64 UUIDs, the results in the request's order |
| `GET /v1/gallery` | — | not in this release (§11.9) |

Nothing above is a stub: every route is registered in `httpapi.New`, reads or
writes the real store, and has a test. A request that no pattern claims answers
the contract's JSON `404`, a method a route does not serve answers its JSON
`405` with `Allow`, and a panic answers `500` without the request in the log.

An attempt that expired is pruned a day later, not at once, so a launcher that
polls late is told the attempt is over rather than that it never existed.

## Behind the reverse proxy

The API binds `127.0.0.1:39083` and `nebula-server` publishes it, so the peer
of every request is the proxy and not the client. That server appends the
client's own address to `X-Forwarded-For`, so the chain is `client, 127.0.0.1`,
and the client is what a limit is counted against. A rate limit is counted
against the address in `X-Forwarded-For` or `X-Real-IP` **only** when that
peer is on `SKINS_TRUSTED_PROXIES`:

```
SKINS_TRUSTED_PROXIES=127.0.0.0/8,::1/128     # the default: the proxy on this machine
SKINS_TRUSTED_PROXIES=10.1.2.0/24,127.0.0.1    # a proxy on another host, and the local one
SKINS_TRUSTED_PROXIES=none                    # no proxy: the peer is the client
```

The chain is followed from the closest hop to the client, and the first hop
that is not a proxy is the answer: everything to its left was written by the
client and is not believed, so a forged header cannot choose the window it is
counted in. A header from a peer that is not a proxy is not read at all. A
range that would trust every address (`0.0.0.0/0`, `::/0`, and the mapped
`::ffff:0:0/96`, which is every IPv4 address) is refused at startup, because
it would believe a header anyone can write. A range written in the mapped form
(`::ffff:10.0.0.0/104`) is read as the four-byte range it is, `10.0.0.0/8`,
because a request's address is always read in four bytes.

## The launcher's return address

`POST /v1/link/start` carries the launcher's loopback callback, and only a
loopback address is accepted: `localhost`, an address in `127.0.0.0/8` or
`::1`, with a port it may listen on and a plain path. A public name or
address, userinfo, a missing or unusable port, a fragment and a path that
climbs out of the callback are all refused with `400 invalid_request`,
because a linking code must not be able to send a person to a machine of
someone else's.

## The batch lookup

`POST /v1/lookup/minecraft` carries up to 64 UUIDs. §5 of the contract says
"lookup 60/min per IP; batch counts as 64", which cannot both hold: a batch of
64 never fits a budget of 60, so every batch would be refused. The rule is
therefore written as two rules, and the contract says so:

| Request | Budget |
| --- | --- |
| `GET /v1/lookup/minecraft/{uuid}` | 60 per minute per address |
| `POST /v1/lookup/minecraft` | 1 batch per minute per address, which is its 64 spent at once, and at most 64 UUIDs in it |

The two budgets are separate keys of one limiter, so a batch never eats the
sixty single lookups of a tab list, and the other way round.

A batch spends its window before its body is read, so a client that sends an
empty batch, one of 65 UUIDs or a body that is not JSON cannot flood this
service: it waits for its own window, and the sixty single lookups of a tab
list are never touched by it.

## Two things the contract leaves open

Both are implemented the safe way and reported, not hidden:

1. **The code cannot be looked up (§3).** §6.2 gives the user a code and §6.3
   receives only that code, but `link_codes` has no column for it. Migration
   `0002_link_code_hash.sql` adds `code_hash BINARY(32)` and a unique key,
   additively: no table of `0001` is dropped, retyped or rewritten. Only the
   SHA-256 is stored, exactly like `tokens.token_hash`.
2. **The batch budget (§5).** Resolved as the two rules above, and the
   contract's own wording is updated to match.

## The account verifier

The site's own chain, and not this service, is what proves a Minecraft UUID
(§2.2). That chain does not exist yet, so the deployment starts with
`siteauth.Unconfigured{}`: `POST /v1/link/confirm` answers
`503 site_auth_unavailable` and creates nothing. It is a refusal, not a bypass —
no test double is reachable from the service, and no UUID a caller states is
ever believed. The tests use a mock that lives in a `_test.go` file only.

## Run it locally

```bash
cp skins/skins.env.example skins/.env    # fill in SKINS_DSN; nothing else is a secret
docker compose -f skins/docker-compose.yml up -d mysql
go run ./skins/cmd/nebula-skins -print-config   # what the service resolved, without the password
go run ./skins/cmd/nebula-skins
curl -s http://127.0.0.1:39083/healthz | python3 -m json.tool
```

`http://` on the loopback is the local case; a deployed service publishes
`https://installer.nebula.xyz.ci:39079/api/skins` through `nebula-server`,
which answers that path on the address the product already has, and the API itself
binds `127.0.0.1:39083` and never a public interface (`SKINS_ALLOW_NON_LOOPBACK`
exists only for a container reached by its own proxy).

Stop it with `Ctrl+C`: the process drains the requests in flight, stops the
prune of the expired attempts, closes the pool and exits.

## Configuration

Every variable is in [`skins.env.example`](skins.env.example). The only secret is
the password inside `SKINS_DSN`; nothing else is one, and no secret is committed.
The example is not named `.env.example`, because `.gitignore` ignores every
`.env.*` — the repository's own convention for an example is `NAME.env.example`,
as in `server/env/client.env.example`, so the file a fresh clone needs is the
file Git keeps.

`-print-config` and the startup log print the DSN as `nebula:***@tcp(…)`, so a
report or a log never carries the password.

## Tests

```bash
go test ./skins/...                 # unit tests only
SKINS_TEST_DSN='nebula:change-me@tcp(127.0.0.1:3306)/nebula_skins?parseTime=true' \
  go test -count=1 ./skins/...      # with the integration tests
SKINS_REQUIRE_DB=1 SKINS_TEST_DSN='…' \
  go test -race -count=1 ./skins/...  # the integration tests must not be skipped
```

| Package | What is checked without a database |
| --- | --- |
| `id` | UUID v4 bits, parse and format, the digest is SHA-256, token prefixes and uniqueness, the code's shape |
| `ratelimit` | a window, a cost, a retry, separate keys and rules, concurrency |
| `skinfile` | 64×64, 64×32, the slim strip, a JPEG, a truncated PNG, 65536 bytes, the canonical re-encode and its digest |
| `storage` | the content-addressed path, an atomic write, a second write, a path outside the directory |
| `siteauth` | `Unconfigured` refuses everything |
| `httpapi` (proxy) | a trusted proxy, an untrusted one, a forged header, a chain of hops |
| `httpapi` (return URL) | the loopback addresses the launcher uses, and every address that would send a person elsewhere |
| `store`, `httpapi` | **need MySQL**: they skip locally and CI sets `SKINS_REQUIRE_DB=1`, so a run without a database cannot be green |

The MySQL tests apply the real migrations to a real server and then assert what
the server answers: the contract's tables and columns, one user for one
Minecraft UUID under concurrent confirmations, one pair for one attempt, the
rotation of a refresh token and the revocation of its family on reuse, the
slim strip refused, the digest of the served file, `ETag` and `304`, the batch
in the request's order, two clients behind one trusted proxy with two windows,
and that no token, code, state or session reaches the log.

The HTTP tests drive the real handler over a real MySQL with a mock site
verifier, so a route that is not wired fails them. What they cannot cover is a
real site sign-in, because the site does not exist; that is the one manual step,
and it is not claimed.

## Build

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" \
  -o nebula-skins ./skins/cmd/nebula-skins
```

The binary is static and single-process. Its container healthcheck can use the
binary itself, without `curl`:

```bash
nebula-skins -healthcheck http://127.0.0.1:39083/healthz
```
