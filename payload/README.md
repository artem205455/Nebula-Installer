# payload/ — input for the release archive

Everything inside this directory becomes the root of `nebula-client-<version>.zip`,
and that archive is unpacked straight into the user's chosen install folder.

So the rule is simple: **put the installed file layout here.**

```
payload/
├── Nebula.exe                              from Nebula-Launcher's build
├── mods/
│   └── NebulaClient-<version>.jar          from Nebula-Client's build
├── versions/1.8.9-forge/
│   └── 1.8.9-forge.json                    from `go run ./cmd/nebula-payload`
└── nebula-files.json                       written last, by `nebula-release filemanifest`
```

The release workflow assembles it from the other two repositories, in that order,
because the last file describes the first three:

```bash
# 1. launcher
cd ../Nebula-Launcher && wails build -clean -platform windows/amd64
go run ./cmd/nebula-payload -exe build/bin/Nebula.exe -out <installer>/payload

# 2. client
cd ../Nebula-Client && gradle build && gradle nebulaPayload
cp build/payload/mods/NebulaClient-<version>.jar <installer>/payload/mods/

# 3. checksums over everything that is now in place
cd ../Nebula-Installer
go run ./cmd/nebula-release filemanifest -src payload -client <version> \
  -require "Nebula.exe,mods/NebulaClient-<version>.jar,versions/1.8.9-forge/1.8.9-forge.json"

# 4. pack and sign
go run ./cmd/nebula-release build -src payload -out dist -version <version> …
```

Notes:

* The entrypoint named in the manifest (`entrypoint`, default `Nebula.exe`) must
  be at the archive root. The installer verifies it exists in staging before it
  touches the install folder.
* `filemanifest` refuses a payload that is missing one of the files `-require`
  names, so a release cannot be signed with no launcher or no client jar. Writing
  it before step 1 or 2 would describe an installation that never existed.
* Do not put a single top-level folder here unless you want an extra folder in the
  install directory; use `nebula-release build -prefix Name` if you do.
* Symlinks are rejected by the packer, and `.git` is always excluded.
* The Minecraft runtime (Java), `libraries/` and `assets/` are not part of the
  payload: the launcher downloads them on first start, which keeps the installer
  small and the archive cacheable. `libraries/` and `assets/` are then filled
  inside the install folder and are never part of an update.
* Nothing here is committed: `.gitignore` ignores its contents and tracks only this
  file, so the release always builds the payload from real sources.

