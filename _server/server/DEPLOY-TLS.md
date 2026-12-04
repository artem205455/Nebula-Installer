# TLS deployment

The certificate must cover `nebula.xyz.ci` and `installer.nebula.xyz.ci`. Configure `TLS_CERT_FILE` and `TLS_KEY_FILE` or use the default files in `secrets/tls/`.

The gateway listens on `0.0.0.0:39079` and accepts HTTP or TLS on that listener. The hosting panel must map public HTTPS 443 for both hostnames to container port `39079`.

The gateway serves `./web` for `nebula.xyz.ci` and proxies `installer.nebula.xyz.ci` to `127.0.0.1:39080`. Keep Distribution loopback-only. No extra `www` or `panel` DNS record is part of this deployment.
