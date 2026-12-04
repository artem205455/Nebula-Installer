# Hosting panel routing

- Gateway: `0.0.0.0:39079`.
- Private Distribution API: `127.0.0.1:39080`.
- `nebula.xyz.ci` → container port `39079` → `./web`.
- `installer.nebula.xyz.ci` → container port `39079` → private Distribution API.
- Do not expose `39080` publicly and do not create `www` or `panel` subdomains for this build.

Public URLs: `https://nebula.xyz.ci` and `https://installer.nebula.xyz.ci`.
