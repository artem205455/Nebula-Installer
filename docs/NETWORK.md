# The one outbound route

Every request the installer makes to Nebula's own infrastructure goes through
`internal/netroute`, and `internal/netroute` follows `internal/netproxy`. There
is no second HTTP client: the release manifest, the package download, the
installer's own update and its checksum, and the distribution server's GitHub
API all come from `netroute.Transport()` or `netroute.Client(timeout)`.

## Modes

| `NEBULA_NET_MODE` | What a request does |
| --- | --- |
| `direct` (default, and the value of an unset variable) | the browser's proxy where the platform has one, and the platform's own connection otherwise |
| `tor` | the SOCKS5 tunnel, with the name resolved by the proxy (RFC 1928 `ATYP=3`), and the browser's proxy off: a system proxy on top of the tunnel is a chain nobody configured |
| `auto` | the tunnel, and a direct connection **only** when the proxy is not running |

`NEBULA_SOCKS5` names the proxy and defaults to `127.0.0.1:9050`, the Tor
daemon's own port.

A value that is not one of the three stops the installer at startup: a typo in a
service file must be visible before a package is fetched over a route nobody
chose. It is never turned into `direct`.

## What is never proxied

`netproxy.DirectHosts` is a constant, not a setting: Microsoft's sign-in, Xbox
Live, Minecraft's own services and Mojang's metadata keep the direct route in
every mode. Routing them through Tor would change how Microsoft's own risk checks
see a sign-in, which is not a change this product makes.

## What is never done

* A proxy that answers and refuses is an error (`netproxy.ErrRefused`). Only a
  proxy that is **not running** is `auto`'s case; a quiet fallback from a refusal
  is the leak the mode exists to prevent.
* An answer that puts something in SOCKS5's reserved byte is not an answer: RFC
  1928 requires `RSV` to be zero, and `TestAReservedByteInTheAnswerIsRefused`
  fails if such an answer is read.
* TLS is never relaxed. The tunnel carries the same certificate check as a direct
  connection: `netroute.Transport()` never sets `InsecureSkipVerify`, and
  `TestTransportKeepsTLSStrict` fails if it ever does.
* No host, token or address of a player's machine is logged. The mode is logged
  once at startup (`nebula installer: network route tor`), and a failure is
  explained by `netroute.Explain`, which names the mode and the addresses the
  name resolved to.

## Checking it

```bash
go test -race -count=1 ./internal/netproxy ./internal/netroute
```

`internal/netproxy` covers the three modes, the exception list, the handshake,
remote DNS and both fallback rules against a proxy the test starts.
`internal/netroute` goes further: a real `http.Client` on the route really
reaches a SOCKS5 proxy the test owns, the proxy records the name it was asked
for, a refusing proxy is an error in `auto`, and a route changed at runtime is
the route of the next request through `netroute.Transport()`.

Nothing in these checks needs Tor, a network, or a certificate: the proxy and the
server are local sockets the tests own. What they cannot check is a real Tor
daemon and a real TLS handshake through it; that is
`cpp/docs/MANUAL-TESTING-WINDOWS.md` in the launcher repository, on a machine
that runs Tor.
