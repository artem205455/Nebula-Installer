# CI without a machine of your own

The checks this repository needs are the jobs in `.github/workflows/ci.yml`:
`test`, `skins` and `build`. They do not run today — every job answers *"The
job was not started because recent account payments have failed or your spending
limit needs to be increased"* — and **no self-hosted runner is part of this
repository**. A home PC is not a build server: no workflow here waits for one,
nothing is installed on it, and no job depends on it.

## What was checked, and what it costs

| Service | Free tier for a private repository | Windows runner | Linux runner | Verdict |
| --- | --- | --- | --- | --- |
| GitHub Actions | GitHub Free includes $12 of compute a month — about 2,000 Linux minutes or 1,200 Windows minutes at $0.006 / $0.010 per minute. Standard runners in **public** repositories are free and do not draw from it | yes | yes | blocked at the account level, not by minutes |
| GitLab.com CI | 400 compute minutes a month on the Free plan; cost factor 1 for a small Linux runner and 1 for the Windows fleet (`saas-windows-medium-amd64`, beta) | yes, beta, ~5 min to provision | yes | **chosen**: private projects, no card, no runner to register |
| Azure Pipelines | 1,800 minutes a month and one parallel job — but the free grant applies only after the organization is linked to an Azure subscription (a card), and public projects are retired in 2027 | yes | yes | not zero-cost in practice |
| AppVeyor | 14-day trial; there is no free tier for a private repository | yes | yes | not usable |
| Travis CI, Cirrus CI | free for public repositories only | — | — | not usable |

Sources: docs.github.com *GitHub Actions billing*; docs.gitlab.com *Compute
minutes* and *Hosted runners on Windows*; learn.microsoft.com *Configure and pay
for parallel jobs*; appveyor.com/pricing.

## What is in this branch

`.gitlab-ci.yml` mirrors the GitHub jobs, command for command:

| GitLab job | GitHub job | What it runs |
| --- | --- | --- |
| `test` | `test` | `go vet`, `go test -race`, and the release tool's self-test against throwaway keys |
| `skins` | `skins` | `gofmt`, `go vet`, `go test -race` against a MySQL service container, the Linux binary, and a real `/healthz` probe |
| `build` | `build` | the Windows-only packages, `wails build`, the size check, the icon inside the EXE, both server binaries and the checksum |

The file changes nothing in the GitHub pipeline: that one stays the reference.

## How to run it

1. Create a GitLab account. Nothing in this repository creates one for you.
2. Import the GitHub repository: **New project → Import project → GitHub**, or
   **Settings → Repository → Mirroring repositories** with the HTTPS URL. A
   private GitHub repository needs a read-only GitHub token, which GitLab stores;
   it is not put in this repository.
3. Keep **Settings → CI/CD → Runners → Instance runners** enabled. The Windows
   job selects the fleet by its tag `saas-windows-medium-amd64`, so nothing is
   installed on any machine.
4. Push a branch or open a merge request; the pipeline starts by itself.

## What is not verified

* No pipeline in this file has run: there is no GitLab account, so every job is
  **NOT RUN**, and no result here is claimed as passing.
* The Windows fleet is beta: a job can stay pending, and the first run may need
  fixes in this file rather than in the product.
* 400 minutes a month is a real budget: one `build` job is roughly 8–12 minutes
  of Windows time, so the plan covers about 25–40 runs a month.

## Storage

* The included compute is consumed only by jobs that actually run on an instance
  runner.
* Artifacts expire after two weeks (`expire_in`), and the cache holds the Go
  module cache between runs instead of downloading it again.
