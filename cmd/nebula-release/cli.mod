// The release tool's own dependency set.
//
// The tool lives in the installer's module, whose go.mod names the GUI's
// dependencies — Wails v2 among them — and those are not the tool's: `go` builds
// the module graph of whatever go.mod it reads, so a GUI library that needs a
// newer Go than this repository declares made the tool unbuildable.
//
// `go run -modfile=cmd/nebula-release/cli.mod ./cmd/nebula-release …` reads this
// file instead, and the graph is the tool's: its packages import only this
// repository and the standard library. The module path has to be the repository's,
// and no file is moved by it. `go mod tidy -modfile=…` writes the file's own
// go.sum, which exists only once a package outside this repository is imported.
module github.com/nebula-client/installer

go 1.25.13
