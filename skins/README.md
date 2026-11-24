# Nebula Skins — the backend

The API behind Nebula Skins: one Go process, MySQL for the identities and the
tokens, and the PNG files on disk. It is the service described by
[`docs/CONTRACT-SKINS.md`](../docs/CONTRACT-SKINS.md) of the launcher
repository.

It is a **separate process** inside this repository: it does not touch
`nebula-server`, its ports (39079, 39080, 39081) or its routes.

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
└── .env.example             every variable, with no real secret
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

## Two things the contract leaves open

Both are implemented the safe way and reported, not hidden:

1. **The code cannot be looked up (§3).** §6.2 gives the user a code and §6.3
   receives only that code, but `link_codes` has no column for it. Migration
   `0002_link_code_hash.sql` adds `code_hash BINARY(32)` and a unique key,
   additively: no table of `0001` is dropped, retyped or rewritten. Only the
   SHA-256 is stored, exactly like `tokens.token_hash`.
2. **The batch lookup budget (§5).** "lookup 60/min per IP; batch counts as 64"
   cannot both hold: a batch of 64 never fits 60, so every batch would be
   refused. The batch has its own rule of 64 per minute, which is one batch a
   minute, and says so in its own `429` message.

## The account verifier

The site's own chain, and not this service, is what proves a Minecraft UUID
(§2.2). That chain does not exist yet, so the deployment starts with
`siteauth.Unconfigured{}`: `POST /v1/link/confirm` answers
`503 site_auth_unavailable` and creates nothing. It is a refusal, not a bypass —
no test double is reachable from the service, and no UUID a caller states is
ever believed. The tests use a mock that lives in a `_test.go` file only.

## Run it locally

```bash
cp skins/.env.example skins/.env    # fill in SKINS_DSN; nothing else is a secret
docker compose -f skins/docker-compose.yml up -d mysql
go run ./skins/cmd/nebula-skins -print-config   # what the service resolved, without the password
go run ./skins/cmd/nebula-skins
curl -s http://127.0.0.1:39082/healthz | python3 -m json.tool
```

`http://` on the loopback is the local case; a deployed service publishes
`https://skins.nebula.xyz.ci` through a reverse proxy, and the API itself
binds `127.0.0.1:39082` and never a public interface (`SKINS_ALLOW_NON_LOOPBACK`
exists only for a container reached by its own proxy).

Stop it with `Ctrl+C`: the process drains the requests in flight, stops the
prune of the expired attempts, closes the pool and exits.

## Configuration

Every variable is in [`.env.example`](.env.example). The only secret is the
password inside `SKINS_DSN`; nothing else is one, and no secret is committed.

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
| `store`, `httpapi` | **need MySQL**: they skip locally and CI sets `SKINS_REQUIRE_DB=1`, so a run without a database cannot be green |

The MySQL tests apply the real migrations to a real server and then assert what
the server answers: the contract's tables and columns, one user for one
Minecraft UUID under concurrent confirmations, one pair for one attempt, the
rotation of a refresh token and the revocation of its family on reuse, the
slim strip refused, the digest of the served file, `ETag` and `304`, the batch
in the request's order, and that no token, code, state or session reaches the
log.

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
nebula-skins -healthcheck http://127.0.0.1:39082/healthz
```
