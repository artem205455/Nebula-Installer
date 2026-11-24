# Nebula Skins — the backend

The API behind Nebula Skins: one Go process, MySQL for the identities and the
tokens, and the PNG files on disk. It is the service described by
[`docs/CONTRACT-SKINS.md`](../docs/CONTRACT-SKINS.md) of the launcher
repository, and at this stage it serves the service's health only.

It is a **separate process** inside this repository: it does not touch
`nebula-server`, its ports (39079, 39080, 39081) or its routes.

```
skins/
├── cmd/nebula-skins/        the service's main
├── internal/
│   ├── config/              SKINS_* environment variables, validation
│   ├── httpapi/             the HTTP surface: GET /healthz, JSON errors, the request log
│   ├── health/              the /healthz body and its status code
│   ├── logx/                slog on stdout, with every credential removed
│   ├── storage/             the skin directory, and the proof it is writable
│   └── store/               the MySQL pool, the migrations and their SQL
├── deploy/mysql/init.sql    the local container's database and user
├── docker-compose.yml       a local MySQL for development and tests
└── .env.example             every variable, with no real secret
```

## What it does today

| Piece | State |
| --- | --- |
| Configuration from the environment | done: `SKINS_*`, validated, with the password redacted in `-print-config` and in the log |
| MySQL connection | done: one pool, bounded, proven with a ping at startup |
| Migrations | done: embedded `0001_init.sql`, applied in order under an advisory lock, recorded in `schema_migrations` |
| Schema | done: the contract's six tables, no image bytes, only digests |
| `/healthz` | done: `{"status","version","db","storage"}`, 200 or 503 |
| Graceful shutdown | done: `SIGINT`/`SIGTERM`, a bounded drain, the pool closed |
| Structured log | done: `slog`, `token`/`cookie`/`password`/`dsn`/`code`/`state` removed, headers and bodies dropped |
| Linking, OAuth, uploads, public reads | **next stages**, not in this service yet |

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

Stop it with `Ctrl+C`: the process drains the requests in flight, closes the
pool and exits.

## Configuration

Every variable is in [`.env.example`](.env.example). The only secret is the
password inside `SKINS_DSN`; nothing else is one, and no secret is committed.

`-print-config` and the startup log print the DSN as `nebula:***@tcp(…)`, so a
report or a log never carries the password.

## Tests

```bash
go test ./skins/...                 # unit tests only
SKINS_TEST_DSN='nebula:change-me@tcp(127.0.0.1:3306)/nebula_skins?parseTime=true' \
  go test -count=1 ./skins/...      # with the integration test
SKINS_REQUIRE_DB=1 SKINS_TEST_DSN='…' \
  go test -count=1 ./skins/...      # the integration test must not be skipped
```

The integration test asks MySQL which tables and columns it has, and fails if
the schema is not the contract's. CI sets `SKINS_TEST_DSN` and
`SKINS_REQUIRE_DB=1` against a MySQL service container, so a run without a
database cannot be green.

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
