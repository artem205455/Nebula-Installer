# Handoff: the client's jar on the release server

## What the change is

`1.8.9.jar` is the Nebula Client's mod jar: the file the launcher installs as
`<gamedir>/.nebula/client/1.8.9.jar` and attaches to the launch command's class
path. It is not a vanilla Minecraft jar — the game's own jar is
`versions/1.8.9/1.8.9.jar`, which the launcher prepares from Mojang.

`allowedAsset` accepts that name for the `client` component alone:

* the client publishes `1.8.9.jar` and its older `nebula-client-<v>.zip`;
* the launcher publishes `launcher-manifest.json` and
  `nebula-launcher-<v>.zip` — an application is not a jar;
* the installer publishes `NebulaInstaller.exe` and its `.sha256`.

`TestClientReleaseAssetAllowlist` covers the client jar and a zip for the client,
a jar requested for the launcher or the installer, the launcher's own zip and
manifest, and the names that stay refused (`1.8.9.jar.sha256`,
`../1.8.9.jar`, `client-manifest.json.bak`).

## Done, and where

* `internal/releaseserve/server.go`: the `clientJarName` constant and
  `allowedAsset`, with the reason in one comment.
* `internal/releaseserve/installer_assets_test.go`: the new test.
* `docs/RELEASE.md`: the asset names the server serves, and what `1.8.9.jar` is.

## Checks

`ci.yml` runs `test` (`go vet ./internal/... ./cmd/...`,
`go test -race -count=1 ./internal/... ./cmd/...`, the release tool, its
self-test with a throwaway key, and the server checks), `build`
(`wails build` for the Windows installer), `skins` (the Skins API against a real
MySQL) and the two security jobs (`gitleaks`, `govulncheck`).

## What is not verified here

* Nothing here downloads or installs a client: the launcher does that, and it is
  checked in `Nebula-Launcher`'s own `cpp.yml`.
* Nothing here publishes a release: the client's release workflow signs its
  manifest in `Nebula-Client`.
