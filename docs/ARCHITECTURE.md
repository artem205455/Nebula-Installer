# Architecture

The installer is one process with three layers. The dependency arrow only ever
points downwards.

```
┌──────────────────────────────────────────────────────────────┐
│ frontend/dist (HTML/CSS/JS, embedded)                        │
│   screens, i18n, formatting; never touches the disk          │
└───────────────────────────┬──────────────────────────────────┘
                            │ window.go.main.App.*  /  events
┌───────────────────────────▼──────────────────────────────────┐
│ app.go — the UI boundary                                     │
│   validation, one goroutine per run, state snapshot,         │
│   localStorage-free; emits install:* and verify:* events    │
└───────────────────────────┬──────────────────────────────────┘
                            │ installer.Options / installer.Run
┌───────────────────────────▼──────────────────────────────────┐
│ internal/installer — orchestration                           │
│   manifest → signature → download → sha256 → decrypt →       │
│   extract → commit → record → shortcut → cleanup             │
└───┬─────────┬──────────┬──────────┬──────────┬───────────────┘
    │         │          │          │          │
┌───▼───┐ ┌───▼────┐ ┌───▼────┐ ┌───▼────┐ ┌───▼─────┐
│downl. │ │archive │ │verify  │ │crypto  │ │shortcut │
│manifest│ │paths  │ │manifest│ │gcm     │ │shell    │
└───────┘ └────────┘ └────────┘ └────────┘ └─────────┘
```

## Why it is split this way

**`app.go` is the only file that knows Wails exists.** Swapping Wails for a CLI
or another shell means rewriting one file. It owns:

* the single-flight guard (`running` + `cancel`),
* the state snapshot the UI renders,
* mapping `installer.Classify(err)` to a stable error code,
* emitting events. Nothing else in the codebase imports the Wails runtime.

**`internal/installer` is pure Go.** It takes a `context.Context` and an
`Options` struct, returns a `Result`, and calls `Opt.Progress` for updates. It
never logs to stdout, never opens a window, never looks at `os.Args`. The tests
use it directly.

**Leaf packages are single-purpose** and independently tested:

| Package | Responsibility | Notable guarantee |
| --- | --- | --- |
| `download` | stream to disk | HTTPS only, except the one plain http host this build's manifest URL names, `Accept-Encoding: identity`, retries only transient failures, never retries a 4xx, size verified after copy |
| `archive` | unpack | every entry passes `SecureJoin` before the disk is touched |
| `manifest` | parse and validate | signature covers a canonical re-serialisation, not the raw file |
| `verify` | hashes and signatures | constant-time digest comparison |
| `keys` | trust store | env override compiled out of release builds |
| `cryptogcm` | sealed packages | chunked AES-256-GCM with per-chunk nonces and AAD-bound header |
| `pack` | build archives | byte-identical output for identical input |
| `manifest` | the signed release document | `component` is signed, so a client package can never pass as a launcher |
| `paths` | folders | `%VAR%` expansion, writability probe, stale temp sweep |
| `version` | comparisons | prerelease-aware semver precedence |
| `localcheck` | the repository's verification script | steps come from the script's own plan, outcomes from its own markers; a step that did not run is never reported as passed |

## The verification screen

`internal/localcheck` is the only package that starts a process other than the
installation's own shell calls. It does not implement a check: it asks
`scripts/verify-locally.ps1` for its plan (`-Plan`), runs the script — whole, or
one step with `-Only <id>` — and reads the markers it prints:

```
=== <id>               a step started
--- PASS: <id>         it passed
--- FAIL: <id> (exit)  it failed
--- SKIP: <id>         it could not run, and the reason follows
```

The window draws only what those markers say, through `verify:line`,
`verify:step` and `verify:done`. A step that printed no marker is closed as
unfinished, or as stopped when the user stopped the run, so nothing can look
verified without the script having said so. Stopping kills the process tree:
a `go test` left behind would keep writing into the build cache after the
window said the run had stopped.

## The progress model

Downloading and extracting report progress of their own. `internal/installer`
maps each stage onto a slice of one overall bar with fixed weights, so the bar is
monotonic even though the underlying numbers reset:

```
prepare 0 ─ manifest 2 ─ download 60 ─ verify 5 ─ [decrypt 8] ─ extract 20
        ─ commit 3 ─ shortcut 2 ─ cleanup 2 ─ done 100
```

Weights are normalised at runtime, so an unencrypted release simply omits the
decrypt slice instead of leaving a gap.

## Install transaction

1. Create and probe the target folder (`paths.EnsureDir`).
2. Reset `<target>/.nebula-staging` and arm a deferred removal, so an interrupted
   run can never leave a half-written staging folder inside the install folder.
3. Refuse a folder that already holds files Nebula did not install: a foreign
   folder has to be empty, a Nebula one is recognised by its record, or by the
   launcher when the record was lost.
4. Download into a fresh `%TEMP%\nebula-install-*` directory.
5. Hash the file on disk, compare with the manifest.
6. Optionally decrypt into the same temp directory, checking the container key id
   against the manifest.
7. Extract into `<target>/.nebula-staging`, on the same volume as the target, so
   the commit is a series of renames rather than a copy. Every entry is also
   checked against links that already exist inside the target.
8. Verify the entrypoint exists in staging before touching the target.
9. Commit: move each staged entry into the target, overwriting. A rename is
   used; a copy is the fallback when Windows keeps a handle open (antivirus).
10. Write `<target>/.nebula/install.json` atomically. This is part of the
    installation, not a warning: without the record the next run would see a
    foreign folder.
11. Create the shortcut (a failure here is a warning, never an error).
12. Remove the temp directory; deliver warnings in `Result.Warnings`.

Cancellation is checked by every long loop (download copy, each archive entry,
each chunk of an encrypted stream), so Cancel takes effect immediately and the
temp directory is still cleaned up by a `defer`.

## Known limits

* The commit step is not atomic across the whole folder. A crash mid-commit
  leaves a mixed installation; running the installer again repairs it, and the
  installation record is only written after a successful commit.
* The installer does not download the JRE. The launcher does that, which keeps
  the installer small.
* There is no self-update path for the installer itself. A newer manifest can
  declare `required_installer`, and the installer then tells the user to fetch a
  newer EXE instead of installing something it may not understand.
