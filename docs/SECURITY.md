# Security: what was scanned, and what it answered

This file is the record of the scans that ran, not a claim that the product is
safe. It names what was found, where the fix belongs, and what is still
unverified.

## The scans

| Scan | Where | State |
| --- | --- | --- |
| `gitleaks` over the whole history (`fetch-depth: 0`) | `security.yml` in each repository | **passed** in all three: Installer 7s, Launcher 11s, Client 12s, no findings in any history |
| `govulncheck` over `./internal/...` and `./skins/...` | `security.yml` (Installer, Launcher) | Installer: **ran, 40 reachable findings** (below). Launcher: the same class, on the same toolchain |

## govulncheck, Installer, `d9ed933`

The scanner completed and its verdict is **exit 3**: 40 vulnerabilities are
reachable from this code, **all of them in the Go standard library of the
toolchain that built it (Go 1.22.12)**, and every one is fixed in a supported
Go (1.23.7 – 1.25.13). It also counted 13 vulnerabilities in imported
packages and 14 in required modules that this code does not call.

What matters in practice, by the code path it reaches:

| Advisory | Reaches | Why it matters here |
| --- | --- | --- |
| `GO-2025-3751` | `releaseserve.GitHub.Open` → `http.Client.Do` | **sensitive headers are not cleared on a cross-origin redirect**: the release proxy sends `Authorization` to GitHub |
| `GO-2025-3563` | `pack.Zip` → `http` chunked reader | request smuggling through invalid chunked bodies |
| `GO-2025-4012` | `GitHub.Open` → `http.Client.Do` | cookie parsing without a limit: memory exhaustion on a hostile answer |
| `GO-2025-3750` | `installer`, `paths`, `archive` | `O_CREATE|O_EXCL` differs between Unix and Windows: the installer writes into a user-chosen folder |
| `GO-2026-5039` | `pack.Zip` → `textproto` | answers included in errors without escaping |
| `GO-2026-4870`, `GO-2026-4337`, `GO-2025-4010` | `GitHub.Open`, `manifest`, `netroute` | TLS and URL parsing: handshake retention, resumption, IPv6 hostnames |
| `GO-2026-6218` | `GitHub.Open` → `url.Parse` | quadratic complexity in `net/url` |
| `GO-2026-4971` | `netroute` → `net.Dialer.DialContext` | panic on a NUL byte in `Dial`/`LookupPort` (Windows) |
| `GO-2026-5856`, `GO-2026-4340`, `GO-2026-4337` | `GitHub.Open`, `pack.Zip` | TLS: ECH privacy, encryption level, session resumption |

**The fix is the toolchain, not the code**: these are standard-library
advisories, and Go 1.22 has no patch that carries them — it is out of support.
That is a **version decision for the owner**, and it was taken on the feature
branches, not on `main`: `go.mod` and every workflow move to Go `1.25.13`, and
Wails to `v2.17.1`, the newest v2 with the `GHSA-r5j2-ghh9-2jqw` fix. The reason
Wails had to move with it is recorded in `docs/BUILD.md`: the `v2.9.2` CLI
depends on `golang.org/x/tools@v0.17.0`, which does not compile on Go 1.24+.

That change is **not verified yet**: GitHub Actions stopped every job with
`The job was not started because recent account payments have failed or your
spending limit needs to be increased`, so `test`, `skins`, `build` and
`govulncheck` have not run on the bumped toolchain. No claim is made that the
40 advisories are closed, and none is made that the list is complete.
`scripts/verify-locally.ps1` exists to run the same checks without Actions
minutes (see `docs/BUILD.md`); it has not been run by this pass either.

## Running the repository's own script

The Verification screen starts a PowerShell process, which is the only process
this application starts that is not part of its own installation.

* The script is never named by the frontend. It is found beside the executable
  and above the working directory (`internal/localcheck`), or in a folder the
  user picks in a native folder dialog. There is no path argument to the window.
* The only argument the frontend can send is a step id, and the script refuses an
  id that is not one of its own (`No step has the id '...'`). A step is never a
  command line: the script owns every executable and argument it runs.
* The host is started `-NoProfile -NonInteractive` with
  `-ExecutionPolicy Bypass`, which relaxes the policy for that one process only,
  and with a hidden console window; nothing is written to the machine policy.
* Stopping kills the process tree (`taskkill /T /F`), so a `go test` cannot keep
  writing into the build cache after the window said the run had stopped.
* The output is the script's own; the window adds no verdict. A step is shown as
  passed only because the script printed `--- PASS` for it, and a skipped step
  stays unverified. Every line is also appended to `installer.log`.
* Nothing is downloaded and nothing is fetched: the script runs the tools that
  are already in `PATH` on that machine.

## Java / Gradle, Client

The client is Minecraft 1.8.9 with ForgeGradle 2.1, Gradle 2.14.1 and the Gson
the game ships (2.2.4). No scanner for that toolchain is available here, and
Gson 2.2.4 is not this project's to upgrade: it is Minecraft's own library.
What *was* checked by reading the code: the mod parses the API's answers with
the **tree model only** (`JsonObject`, `JsonArray`, `JsonParser`) and never
calls `Gson.fromJson` into a class (`search_files`: no match), so the
reflective-deserialization advisory that affects Gson before 2.8.9 is not on
this mod's path. That is a code fact, not a scan.

## What is not covered

* No history scan has run for `Nebula-Skins` (it has no commits yet).
* No Java dependency scanner exists for Forge 1.8.9 on this machine.
* No npm project exists in these repositories.
* `Nebula-Skins` has no HTTP layer and no deployment: there is nothing to
  attack there, and nothing to scan beyond its Go module (not built here).
