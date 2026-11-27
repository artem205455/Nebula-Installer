# Free self-hosted CI on Windows 11 — corrected design

## Two mistakes in the earlier proposal

1. **GitHub concurrency groups are repository-scoped.** Using the same
   `nebula-self-hosted` name in three repositories does not serialize them.
   Confirmation: GitHub's workflow syntax says a queued run waits for another
   run "in the repository" in the same group.
2. **`workflow_dispatch` is only offered by GitHub when the workflow file is
   on the default branch.** A file living only in a feature branch cannot be
   started with the Run workflow button.

## What this PR actually does

It adds ONE dispatchable workflow in **Nebula-Installer**:
`.github/workflows/self-hosted.yml`. It is infrastructure-only: no product
code, no cosmetics change, no release job and no secret. Merge only that PR to
make the Run workflow button appear. The cosmetics PRs stay open and unmerged.

That single job:

* checks out the three repositories into the runner's own temporary folder;
* acquires a **named Windows Mutex** (`Global\NebulaSelfHostedCI`) through
  `.github/scripts/nebula-ci-lock.ps1` before any build;
* runs the checks of all three repositories sequentially, one after another;
* releases the Mutex in an `always()` step.

Because there is only one self-hosted trigger and one job, nothing else on the
PC can start a Nebula build concurrently. The Mutex is an actual OS-level
mechanism, not a claim about GitHub concurrency. It is released automatically
by Windows if the job or the runner process dies.

This PR does **not** leave independent self-hosted workflows in the Launcher
and Client. Those files from the closed PRs were not merged anywhere. Do not
re-create them: a second trigger would defeat the serialization.

## Supported checks

| Check | Where it runs here | Notes |
| --- | --- | --- |
| Installer `test`, `build`, `govulncheck` | Windows | `go vet`, `go test -race`, Windows-only packages, Wails installer build, EXE size/hash, vulnerability scan |
| Launcher `test`, `build`, `govulncheck` | Windows | `go vet`, `go test -race`, Wails launcher build, EXE size, vulnerability scan |
| Client `test`, `build` | Windows | JDK 8 + Gradle 2.14.1, `nebulaVerify`, `nebulaCosmeticsCheck`, package verification |
| `gitleaks` (full history) | NOT on Windows | Kept in each `security.yml`; use a free Linux VM or wait for hosted CI |
| Installer `skins` (MySQL container, Linux binary) | NOT on Windows | Kept in `ci.yml`; use a free Linux VM or existing Linux host |
| Release / deployment | NEVER | No release workflow is called or modified |

The Windows workflow is not a replacement for the untouched hosted workflows;
it is an additional, manual way to get real results with zero Actions spend.

## Toolchain to install once

* Go 1.25.13 (`go version` must report go1.25.13).
* Wails CLI v2.17.1: `go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.1`.
* Git for Windows, Python 3 and Visual Studio Build Tools with the
  "Desktop development with C++" workload (`go test -race` needs cgo).
* Temurin JDK 8 and Gradle 2.14.1, with `JAVA_HOME` and Gradle on `PATH`.

## Runner setup (manual, by you)

1. Merge ONLY the infrastructure PR in Nebula-Installer. Do not merge the
   cosmetics PRs.
2. In Nebula-Installer open Settings → Actions → Runners → New self-hosted
   runner → Windows x64.
3. Run the commands GitHub shows on your PC, in an administrator PowerShell,
   using `C:\actions-runner` as the directory. The registration token is
   temporary and shown only to you: never paste it anywhere else.
4. Add the custom label `nebula-win11` at the label prompt (alongside the
   default labels). The workflow targets `[self-hosted, nebula-win11]`.
5. Answer yes when asked to install the runner as a Windows service. Check:

   ```powershell
   Get-Service "actions.runner.*"
   ```

6. GitHub's Runners page must show the runner as Idle.

No runner, token or tool was installed or touched by me.

## Running the checks safely

1. Actions → Nebula CI on Windows (self-hosted) → Run workflow.
2. Pick `all` (default), or one of `installer`, `launcher`, `client`.
3. Do not press Run twice. The orchestrator's own repository-scoped
   concurrency group cancels a pending second run within this repository; the
   Mutex protects the machine itself.
4. Read the job log. A failure from a compiler, test or scanner is a real
   result; a failure saying the runner is offline means setup is incomplete.
5. After the run, check that the lock was released:

   ```powershell
   powershell -NoProfile -ExecutionPolicy Bypass -File \
     .github/scripts/nebula-ci-lock.ps1 -Action probe
   ```

   `nebula-ci-lock: available` is expected. If it reports `held`, find the
   leftover worker with `Get-Process powershell` and stop only that process.

## What remains unverified

* The workflow has never run: the runner is not installed yet.
* The lock script's PowerShell syntax was reviewed but not executed here.
* GitHub-hosted checks remain blocked by billing; this PR's own checks cannot
  validate a self-hosted workflow.
* The full-history `gitleaks` and Linux `skins` checks still need a free Linux
  environment. They are not claimed as passing.
