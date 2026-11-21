# payload/ — the launcher package

Everything inside this directory becomes the root of
`nebula-launcher-<version>.zip`, and the installer unpacks it straight into the
install folder. It holds **one thing**:

```
payload/
└── Nebula.exe        the launcher, built by Nebula-Launcher's wails build
```

No client jar, no Forge profile, no libraries, no assets, no Java. The launcher
installs and updates the client, prepares Minecraft and the runtime, and keeps
them in the game directory — see `Nebula-Launcher/docs/CONTRACT.md`.

The launcher's release workflow assembles this directory:

```bash
# in Nebula-Launcher
wails build -clean -platform windows/amd64
mkdir -p payload && cp build/bin/Nebula.exe payload/
go run <installer>/cmd/nebula-release build \
  -src payload -out dist -component launcher -version <version> \
  -entrypoint Nebula.exe -base-url <public launcher-stable URL> \
  -key-env LAUNCHER_SIGNING_KEY -key-id launcher-release-1
```

Notes:

* The entrypoint the manifest names (`Nebula.exe`) must be at the archive root.
  The installer verifies it exists in staging before it touches the install
  folder, and refuses a launcher package that does not carry it.
* Do not put a single top-level folder here unless you want that folder inside the
  install directory; `nebula-release build -prefix Name` exists for that case.
* Symlinks are rejected by the packer, and `.git` is always excluded.
* Nothing here is committed: `.gitignore` ignores the contents and tracks only
  this file, so a release always packs a real build.
