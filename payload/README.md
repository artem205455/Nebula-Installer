# payload/ — input for the release archive

Everything inside this directory becomes the root of `nebula-client-<version>.zip`,
and that archive is unpacked straight into the user's chosen install folder.

So the rule is simple: **put the installed file layout here.**

```
payload/
├── Nebula.exe            <- the launcher; must match the manifest's entrypoint
├── NebulaLauncher.jar    <- example: whatever the launcher needs next to it
└── ...                   <- game files the client expects
```

Notes:

* The entrypoint named in the manifest (`entrypoint`, default `Nebula.exe`) must
  be at the archive root. The installer verifies it exists in staging before it
  touches the install folder.
* Do not put a single top-level folder here unless you want an extra folder in the
  install directory; use `nebula-release build -prefix Name` if you do.
* Symlinks are rejected by the packer, and `.git` is always excluded.
* Prefer building the payload from the client repository's own build output (the
  Gradle/Forge build plus the launcher binary compiled for `windows/amd64`) rather
  than committing binaries here.
* The Minecraft runtime (Java) is not part of the payload; the launcher downloads
  it on first run, which keeps the installer small and the archive cacheable.

This directory is intentionally empty in the repository: `.gitignore` ignores its
contents and only tracks this file.
