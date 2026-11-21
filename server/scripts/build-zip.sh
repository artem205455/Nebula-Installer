#!/usr/bin/env bash
# Builds dist/nebula-server-<version>.zip with both binaries, the README and the
# example environment file. Run it from anywhere; it finds the repository root.
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$root"

version="$(sed -n 's/^var version = "\(.*\)"/\1/p' cmd/nebula-server/main.go | head -n 1)"
version="${version:-0.0.0}"

mkdir -p build/server dist

CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
  go build -trimpath -ldflags "-s -w -X main.version=${version}" \
  -o build/server/nebula-server ./cmd/nebula-server

CGO_ENABLED=0 GOOS=windows GOARCH=amd64 \
  go build -trimpath -ldflags "-s -w -X main.version=${version}" \
  -o build/server/nebula-server.exe ./cmd/nebula-server

out="dist/nebula-server-${version}.zip"
rm -f "$out"
( cd build/server && zip -q "$root/$out" nebula-server nebula-server.exe )
zip -q -j "$out" server/README.md server/DEPLOY-DEBIAN.md server/.env.example \
  server/env/client.env.example server/env/launcher.env.example \
  server/systemd/nebula-client-server.service server/systemd/nebula-launcher-server.service

echo "wrote $out"
