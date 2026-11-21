# Builds dist\nebula-server-<version>.zip with both binaries, the README and the
# example environment file. Run it from anywhere; it finds the repository root.
$ErrorActionPreference = "Stop"

$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
Set-Location $root

$version = "0.0.0"
$match = Select-String -Path "cmd/nebula-server/main.go" -Pattern '^var version = "(.*)"'
if ($match) { $version = $match.Matches[0].Groups[1].Value }

New-Item -ItemType Directory -Force -Path "build/server", "dist" | Out-Null

$env:CGO_ENABLED = "0"
$env:GOOS = "linux"
$env:GOARCH = "amd64"
go build -trimpath -ldflags "-s -w -X main.version=$version" -o build/server/nebula-server ./cmd/nebula-server

$env:GOOS = "windows"
go build -trimpath -ldflags "-s -w -X main.version=$version" -o build/server/nebula-server.exe ./cmd/nebula-server

Copy-Item server/README.md, server/DEPLOY-DEBIAN.md, server/.env.example build/server/
Copy-Item server/env/client.env.example, server/env/launcher.env.example build/server/
Copy-Item server/systemd/nebula-client-server.service, server/systemd/nebula-launcher-server.service build/server/

$out = "dist/nebula-server-$version.zip"
if (Test-Path $out) { Remove-Item $out }
Compress-Archive -Path "build/server/*" -DestinationPath $out

Write-Host "wrote $out"
