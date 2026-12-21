module github.com/nebula-client/installer

go 1.25.13

// The Wails v2 release this module requires declares `go 1.26`, so a 1.25
// toolchain stops with "requires go >= 1.26.0". The line makes that explicit:
// a local GOTOOLCHAIN=local build fails with this toolchain's own message
// instead of a dependency error.
toolchain go1.26.11

require (
	github.com/go-sql-driver/mysql v1.8.1
	github.com/wailsapp/wails/v2 v2.17.1
)
