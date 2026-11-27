# Free CI on the owner's Windows 11 machine

No GitHub-hosted minutes, no Docker, no WSL2, no virtual machine, no paid plan.
A repository-scoped self-hosted runner on the owner's own PC.

## Three mistakes the first attempt made

1. **`concurrency` groups are scoped to one repository.** The first draft gave
   all three repositories `group: nebula-self-hosted` and claimed that queued
   them. It does not: GitHub waits for other runs *in the same repository*.
2. **`workflow_dispatch` needs its workflow on the default branch.** A file that
   lives only in a feature branch cannot be started from the Run workflow button.
3. **The repositories are private.** The first draft also had one workflow in
   Nebula-Installer check out Nebula-Launcher and Nebula-Client. A token scoped
   to one repository cannot read another private repository, so that step would
   have failed with 404. Fixing it with a personal access token is exactly what
   must not be stored, so it is not done.

## What the three workflows do instead

Each repository has its own `.github/workflows/self-hosted.yml`, and each one
checks out and tests **only itself**. They share one mechanism that is genuinely
machine-wide:

```
Global\NebulaSelfHostedCI        a named Windows Mutex
```

* `.github/scripts/nebula-ci-lock.ps1 -Action acquire` starts
  `.github/scripts/nebula-ci-lock-worker.ps1` in a hidden process, which takes
  the Mutex and holds it for the whole job. A Mutex owned by a step that has
  exited would be released with that step, which is why the holder is a separate
  process.
* `-Action release` runs in an `always()` step and stops that worker.
* Windows releases a Mutex when its owning process dies, so a cancelled job does
  not leave the machine locked. The worker's own `-Seconds` sleep is the last
  resort for a process that stays alive; it is set to 240 minutes, longer than
  every job's `timeout-minutes`, so the lock cannot expire under a build.

This is a backstop, not a queue: one self-hosted runner also runs one job at a
time, so a second dispatch waits in the runner's own queue. The Mutex is what
protects the machine from a leftover worker or a manually started second
invocation.

| Repository | Workflow runs | Mutex |
| --- | --- | --- |
| Nebula-Installer | `go vet`, `go test`, `go test -race`, Wails build, icon check, govulncheck, gitleaks | same |
| Nebula-Launcher | `go vet`, `go test`, `go test -race`, Wails build, client-ID check, govulncheck, gitleaks | same |
| Nebula-Client | `gradle build`, `checkBrandVersion`, `nebulaCosmeticsCheck`, `nebulaVerify`, package checks | same |

## Running it before anything is merged

`workflow_dispatch` is only offered for a workflow on the default branch, so
each of these workflows also has:

```yaml
push:
  branches: ["ci/**"]
```

GitHub reads the workflow from the branch that was pushed, which means pushing
the `ci/` branch runs the checks without merging anything. After the
infrastructure PR of a repository is merged, the Run workflow button works for
any branch of that repository.

There is no `pull_request` and no `pull_request_target` trigger: a self-hosted
runner must never execute code from a fork. Only the owner's own pushes start
it.

## What Windows cannot run

| Check | Where it stays | Why |
| --- | --- | --- |
| Installer `skins` | `ci.yml`, `ubuntu-latest` + MySQL service | Linux binary, bash and a MySQL container |
| Release / deployment | `release.yml`, untouched | never started by this workflow |

The `skins` option in the dispatch form exists so that asking for it here fails
with an explanation instead of a green run in which it silently did not happen.
It is not deleted and not replaced.

## Toolchain to install once

| Tool | Version | Why exactly this |
| --- | --- | --- |
| Go | 1.22 or newer (what `go.mod` states) | `go.mod` says `go 1.22` |
| Wails CLI | **v2.9.2** — `go install github.com/wailsapp/wails/v2/cmd/wails@v2.9.2` | `go.mod` pins `wails/v2 v2.9.2`; a newer CLI refuses a project pinned to an older library |
| mingw-w64 `gcc` | any recent | `go test -race` needs cgo, and cgo on Windows needs gcc — MSVC does not work for this |
| Git for Windows | any | `actions/checkout` uses it |
| Temurin JDK 8 + Gradle 2.14.1 | 1.8.x and 2.14.1 | ForgeGradle 2.1 cannot run on anything newer |

The earlier draft asked for Go 1.25.13 and Wails v2.17.1. Neither is what the
repositories state, and a Wails CLI newer than the library in `go.mod` is
refused by `wails build`.

`go test -race` is **not skipped** when gcc is missing: the workflow fails and
says what to install, because a skipped check that reports green is how a report
ends up claiming a check that never ran.

## Installing the runner (you, manually)

1. Pick **Nebula-Installer** first: Settings → Actions → Runners → New
   self-hosted runner → Windows x64.
2. Run the commands GitHub shows, in an administrator PowerShell, in
   `C:\actions-runner`. The registration token is temporary and shown only to
   you. Do not paste it into a chat, a file, an issue or a pull request, and do
   not commit it.
3. At the labels prompt add **`nebula-win11`** next to the default `self-hosted`,
   `Windows`, `X64`. The workflows target `[self-hosted, nebula-win11]`, so a
   runner without the custom label runs nothing.
4. Answer yes to "install as a service", then check:

   ```powershell
   Get-Service "actions.runner.*"
   ```

   GitHub's Runners page must show it as Idle.
5. Repeat for Nebula-Launcher and Nebula-Client, each in its own directory
   (`C:\actions-runner-launcher`, `C:\actions-runner-client`). One runner is
   registered to one repository only.

## Running the checks

1. Push the `ci/` branch (or merge its infrastructure PR, then use Run
   workflow and pick any branch).
2. Read the log. A compiler, test or scanner failure is a real result. A
   "no runner matching the labels" message means the runner is not registered
   with `nebula-win11`.
3. After the run, confirm the machine is free:

   ```powershell
   ./.github/scripts/nebula-ci-lock.ps1 -Action probe
   ```

   `nebula-ci-lock: available` is the expected answer. If it says `held`, look
   for a stray `powershell.exe` running `nebula-ci-lock-worker.ps1` and stop
   only that process.

## Without a runner at all

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\verify-locally.ps1
```

It runs the same commands in the current tree, prints `PASS`/`FAIL`/`SKIP` per
check, never counts a `SKIP` as a pass, and exits non-zero if anything failed.
It reads no secret and needs no GitHub account.

## What is still unverified

* None of these workflows has ever run: no runner is installed.
* The PowerShell scripts were reviewed, not executed.
* `go test -race` needs gcc on the machine; that is checked, not assumed.
* GitHub-hosted checks remain blocked by billing; this is an additional way to
  get real results, not a replacement for them.
