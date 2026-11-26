# Security: what was scanned, and what it answered

This file is the record of the scans that ran, not a claim that the product is
safe. It names what was found, where the fix belongs, and what is still
unverified.

## The scans

| Scan | Where | State |
| --- | --- | --- |
| `gitleaks` over the whole history (`fetch-depth: 0`) | `security.yml` in each repository | Installer: **passed**, 10s. Client and Launcher: added, run pending |
| `govulncheck` over `./internal/...` and `./skins/...` | `security.yml` (Installer, Launcher) | Installer: **ran, 40 reachable findings** (below) |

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
The build must move to a supported Go (1.23.12 or newer, ideally the current
stable), and `go.mod` follows. That is a **version decision for the owner**:
Wails v2.9.2 is the launcher/installer framework and must be built with the
same toolchain, so the upgrade is proven by CI (`test`, `skins`, `build`) in one
change rather than assumed here. It was **not** done in this pass, and no claim
is made that the list is closed.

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

* No history scan has run yet for Client and Launcher (their `security.yml` was
  added in this pass; the first run is pending).
* No Java dependency scanner exists for Forge 1.8.9 on this machine.
* No npm project exists in these repositories.
* `Nebula-Skins` has no HTTP layer and no deployment: there is nothing to
  attack there, and nothing to scan beyond its Go module (not built here).
