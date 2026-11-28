# CI without a machine of your own

The checks this repository needs are the jobs in `.github/workflows/ci.yml`:
`test`, `skins` and `build`. They do not run today — every job answers *"The
job was not started because recent account payments have failed or your spending
limit needs to be increased"* — and **no self-hosted runner is part of this
repository**. A home PC is not a build server: no workflow here waits for one.

## What was checked, and what it costs

| Service | Free tier for a **private** repository | Windows runner | Linux runner | Verdict |
| --- | --- | --- | --- | --- |
| GitHub Actions | GitHub Free includes $12 of compute a month — about 2,000 Linux or 1,200 Windows minutes at $0.006 / $0.010 per minute. Standard runners in **public** repositories are free and draw nothing from it | yes | yes | blocked at the account level, not by minutes |
| GitLab.com CI | 400 compute minutes a month on Free; cost factor 1 for a small Linux runner and 1 for the Windows fleet (`saas-windows-medium-amd64`, beta) | yes, beta | yes | **chosen**: private projects, no card, no runner to register |
| Azure Pipelines | 1,800 minutes and one parallel job, but the grant applies only after the organization is linked to an Azure subscription (a card); public projects are retired in 2027 | yes | yes | not zero-cost in practice |
| AppVeyor | 14-day trial; no free tier for a private repository | yes | yes | not usable |
| Travis CI, Cirrus CI | public repositories only | — | — | not usable |

Sources: docs.github.com *GitHub Actions billing*; docs.gitlab.com *Compute
minutes*, *Hosted runners on Windows*, *Repository mirroring*;
learn.microsoft.com *Configure and pay for parallel jobs*; appveyor.com/pricing.

## What is in this branch

| GitLab job | GitHub job | What it runs |
| --- | --- | --- |
| `test` | `test` | `go vet`, `go test -race`, and the release tool's self-test against throwaway keys |
| `skins` | `skins` | `gofmt`, `go vet`, `go test -race` against a MySQL service container, the Linux binary, and a real `/healthz` probe |
| `build` | `build` | the Windows-only packages, `wails build`, the size check, the icon inside the EXE, both server binaries and the checksum |

## It tests the merged repository, not an older one

Three things in this file would have pinned the state of `main` and gone stale
after the open fixes are merged. None of them is pinned:

* **The Go toolchain** is the image's `golang:1.25`, which builds both a `go
  1.22` module and a `go 1.25` one; the version is not written into this file.
* **The Wails CLI** is read from `go.mod`
  (`go list -m -f '{{.Version}}' github.com/wailsapp/wails/v2`) and installed
  as exactly that release. A CLI newer than the library refuses the project and
  the other way round, so a merge that moves the library moves the CLI with it.
* **The Skins listen address** is read from the service itself
  (`-print-config` → `listen=`), and the probe uses that address. The pipeline
  therefore does not name `39082` or `39083`, and a default that moves cannot
  leave it probing a port nothing listens on.

The address and the port themselves are asserted where they belong, in code that
the `test` job runs: `skins/internal/config` pins the public base
`https://installer.nebula.xyz.ci:39079/api/skins`, its prefix and the listen
port, and `skins/internal/httpapi/origin_test.go` pins every rendered skin and
cape address to that origin. This file does not repeat those assertions.

## How to import the repositories and run it

GitLab's **pull mirroring is a Premium feature** (docs.gitlab.com *Repository
mirroring*: pull is "Premium and Ultimate"), so on Free the way in is the GitHub
importer, which copies every branch once:

1. Sign in to gitlab.com and create a free account. Nothing in this repository
   creates one, and no card is asked for.
2. **New project → Import project → GitHub**. Authorize GitLab for the account
   and grant it the private repository (a private repository needs that access,
   otherwise the importer sees nothing).
3. Choose `artem205455/Nebula-Installer`, keep the project private, and import.
   Repeat for `Nebula-Launcher` and `Nebula-Client`.
4. In the project: **Settings → CI/CD → General** — *Instance runners* must be
   on (the default). Do not register a runner and do not install anything.
5. **Build → Pipelines → Run pipeline**, choose the branch (`ci/gitlab-pipeline`
   first, then `main` after the fixes are merged), and run.
6. The `build` job selects the Windows fleet by its tag
   (`saas-windows-medium-amd64`); the Linux jobs use the shared Linux fleet.

The import is a snapshot: a later commit on GitHub is not pulled in on Free. To
run the pipeline on a newer state, import again into a new project, or push the
branch to the GitLab project as a second remote.

## What is not verified

* No pipeline in this file has run: there is no GitLab account, so every job is
  **NOT RUN**. No build, test or YAML result is claimed as passing.
* The Windows fleet is beta: a job can stay pending for minutes, and the first
  run may need fixes in this file rather than in the product.
* 400 minutes a month is a real budget: one `build` job is roughly 8–12 minutes
  of Windows time, so the plan covers about 25–40 runs a month.
* The artefact exists only in GitLab (2 weeks, `expire_in`); nothing is
  published anywhere.
