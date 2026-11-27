# Free CI on Windows 11 (self-hosted runner)

This guide sets up a GitHub Actions self-hosted runner on the owner's Windows 11
PC. It costs nothing: the runner application is free, and every job in the three
workflows added on branches `ci/self-hosted-windows-option` starts **only when
you press "Run workflow"**. No token, API key or password is ever sent to me or
copied into a repository file.

## What is and is not installed

Nothing is installed by me. These are the steps you perform yourself. The
runner software and the toolchains come from their official sources.

## 1. Which repository first

Start with **Nebula-Launcher** (or Nebula-Client, if you want to validate the Java
changes first). All three private repositories are yours; add the runner to the
**repository**, not to an organization. A repository-level runner cannot be used
by another repository, which is the smallest possible blast radius. When you
want self-hosted CI in the other two repositories, repeat steps 2 and 4 there
with **a separate runner directory** (`C:\actions-runner-launcher`,
`C:\actions-runner-client`, `C:\actions-runner-installer`). Do not register one
runner to three repositories: that widens what code can reach your PC.

## 2. Add the runner in GitHub

1. In the chosen repository, open **Settings → Actions → Runners**.
2. Click **New self-hosted runner**.
3. Select **Windows** and **x64**.
4. GitHub shows a one-time registration command containing a temporary token.
   **You run that command yourself on your PC.** Never paste the token into
   this chat, a file, a screenshot or a report. It expires after one hour.
5. At the label prompt, add the custom label `nebula-win11` alongside the
   defaults (`self-hosted`, `windows`, `x64`). Alternatively, pass it in the
   registration command: `.\config.cmd --url <the URL GitHub shows> --token <the token GitHub shows> --labels nebula-win11`.
   The workflows require `[self-hosted, nebula-win11]`: a runner without that
   custom label will not be picked, so a stray runner cannot receive these jobs.
   If you already registered without the label, remove and re-add the runner
   from the same GitHub page with the label this time.

## 3. Install the toolchains

Use an administrator PowerShell for the shared installs. Versions here match
the repositories' pins. Do not place any of this inside a repository folder.

```powershell
# Go 1.25.13 — https://go.dev/dl/
# Install to C:\Program Files\Go, then verify:
go version

# Wails CLI, matching go.mod in Launcher and Installer:
go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.1

# Git for Windows (needed by the workflows) and Python 3 (Installer's ZIP step):
git --version
python --version

# Build Tools for Visual Studio with the "Desktop development with C++"
# workload — required by Go's -race on Windows.
```

For **Nebula-Client** you also need Temurin **JDK 8** and Gradle **2.14.1**:

```powershell
$env:JAVA_HOME = "C:\Program Files\Eclipse Adoptium\jdk-8.0.xxx-hotspot"
$env:PATH += ";$env:JAVA_HOME\bin;C:\gradle-2.14.1\bin"
java -version
gradle --version
```

Set those two environment variables permanently for the runner account via
Windows System Settings, so every job sees them.

For the optional full `skins` check, install MySQL 8 locally and set
`SKINS_TEST_DSN` in the runner environment using a throwaway database and
throwaway credentials. **Do not use your real API keys or your production DSN.**

## 4. Install the runner as a Windows service

During `config.cmd`, answer **yes** to "Install as service". If you skipped it:

1. In GitHub, remove the runner and add it again (a service setting cannot be
   changed in place).
2. In an administrator PowerShell from `C:\actions-runner`:

   ```powershell
   .\config.cmd
   # answer the prompts, then "yes" to install as a service
   Start-Service "actions.runner.*"
   Get-Service "actions.runner.*"
   ```

The runner page in GitHub must show a **green Idle** dot. That is the check
that it is connected. Idle means ready; Running means a job is active.

## 5. What the workflows do and do not do

| Repository | Workflow | Checks | Where |
| --- | --- | --- | --- |
| Launcher | `self-hosted.yml` | `test` + `build` with the same assertions as `ci.yml` | Windows |
| Client | `self-hosted.yml` | `test` (`nebulaVerify`, `checkBrandVersion`, `nebulaCosmeticsCheck`) and `build` (jar + package) | Windows, JDK 8 |
| Installer | `self-hosted.yml` | `test`, `build`, `gitleaks` (checked-out files), `govulncheck`; explicit failure for `skins` if requested | Windows |

The original workflows are untouched. Release workflows are untouched. No job
publishes, pushes, merges or deploys.

Guardrails in the added workflows:

* `on: workflow_dispatch` only — nothing runs when you push a commit.
* Custom label `nebula-win11` — only your runner matches.
* Shared `concurrency.group: nebula-self-hosted` across all three repos — one
  heavy job at a time, so 8 GB of RAM is enough.
* `timeout-minutes` on every job — a hung toolchain cannot block the PC all day.
* Checkouts use `persist-credentials: false`.
* No release job, no release environment, no repository secret is referenced.

## 6. Run the checks for the three open PRs

The self-hosted workflows only run on the branch where they are committed. To
validate the existing PRs (#21 Launcher, #11 Client, #22 Installer):

1. In each repository, open **Actions → CI on Windows (self-hosted)**.
2. Use the branch selector: `fix/skins-public-origin-consistency`.
3. Click **Run workflow**.
4. Do them **one at a time** — the shared concurrency group queues the rest.
5. Read the job log. A `FAIL` from a compiler, a test or a scanner is a real
   result. A `FAIL` saying the runner is offline means step 2–4 was not done.

Alternative without any runner: in PowerShell, from the Installer repo, run the
existing local verifier (it prints PASS / FAIL / SKIP and never marks a missing
tool as a pass):

```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\verify-locally.ps1 -Root ..
```

## 7. Linux-only check (`skins`)

The `skins` job uses a MySQL Docker service and builds a Linux binary. Windows
cannot run it as written. Free options, in order of preference:

1. An existing Linux machine with Docker, running the unchanged `ci.yml`.
2. A free local Linux VM (VirtualBox/WSL2 + Docker) running the same `skins`
   job via `act` or plain `go test` with a throwaway MySQL database.
3. Leave the hosted `skins` job in `ci.yml` for a future date when billing is
   restored. It is never deleted or marked as passing by these changes.

On Windows you can still compile the Skins API for Linux: the Installer's
`self-hosted.yml` does `GOOS=linux CGO_ENABLED=0 go build` for the distribution
server, and `go vet ./skins/...` / `go test ./skins/...` run natively with a
local MySQL if you configure one. That is not the same as the service-container
integration check and must be reported as such.

## 8. Safety notes

* Never run a workflow from a fork or an untrusted branch on this runner. The
  three repositories are private and the new workflows are dispatch-only, but
  you should still check the branch name in the Actions UI before pressing Run.
* Keep the runner account a normal Windows user without administrator rights
  beyond the service install; do not store API keys in C:\actions-runner.
* If you ever remove the runner: Settings → Actions → Runners → the runner →
  Remove, then `Stop-Service "actions.runner.*"` and `.\config.cmd remove`.
* The full-history gitleaks scan stays in the hosted security workflow. The
  local variant checks only the checked-out files; that difference is stated
  in the workflow and must be reflected in any report.
