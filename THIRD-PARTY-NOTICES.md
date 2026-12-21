# Third-party components

Nebula Installer itself is licensed under the Apache License 2.0 (see
`LICENSE`). The components below are used by the build or shipped with the
installer, and remain under their own licences.

| Component | Version | Licence | How it is used |
| --- | --- | --- | --- |
| Wails v2 | 2.17.1 | MIT | The GUI bootstrap of `NebulaInstaller.exe` (`main.go`, `app.go`); installed by `go install` at build time, not vendored |
| github.com/go-sql-driver/mysql | v1.8.1 | MPL-2.0 | MySQL driver for the Nebula Skins API in `skins/`; linked into the Skins binary |
| Go standard library | Go 1.26.11 | BSD-3-Clause | Compiled into the installer, the distribution server and the Skins API |
| Microsoft WebView2 runtime | the player's Windows | Microsoft software licence | The browser runtime the Wails window uses on the player's machine; not redistributed by this repository |

Transitive Go modules are resolved by `go mod tidy` from `go.mod` and keep
their own licences (BSD, MIT, Apache-2.0 or MPL-2.0 as each module states).
Nothing else is bundled by this repository. The embedded website assets in
`frontend/dist/` and `internal/web/site/` are the project's own work.
