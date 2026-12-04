# HTTPS routing

The gateway accepts HTTP and TLS on `0.0.0.0:39079`.

Route public HTTPS 443 for both configured hostnames to container port `39079`:

- `nebula.xyz.ci` → website from `./web`;
- `installer.nebula.xyz.ci` → reverse proxy to `127.0.0.1:39080`.

The Distribution API remains loopback-only. Do not publish port `39080`. When TLS is terminated by the hosting panel, forward HTTP and preserve the original host/protocol headers from a trusted proxy. When using TLS passthrough, the certificate must cover both public hostnames.
