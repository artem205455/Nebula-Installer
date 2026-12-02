# The licence key pair: formats, generation, and where each half goes

The licence service signs a five-minute launch ticket with an Ed25519 key, and the
launcher and the client verify it with the public half. There is one pair per
deployment, generated once, and no build of the launcher or the mod ever carries
the private half.

## The formats, as the code reads them

| Where | Value | Read by |
| --- | --- | --- |
| `SKINS_LICENCE_KEY` (service environment) | **base64 (standard alphabet) of the 32-byte seed** — a 44-character string with its `=` padding | `internal/licence/licence.go`: `decodeKey()` takes a 32-byte seed or a 64-byte private key, standard base64 first and base64url after it; an empty value means this deployment issues no ticket (`503 licence_unavailable`) |
| `GET /v1/licence/key` | `{"key":"<base64 of the 32-byte public key>"}` | `internal/licence/licence.go`: `PublicKey()` — public data, printed at startup and served for a build to recognise |
| Nebula Client `Licence.PUBLIC_KEY` | **base64 (standard alphabet) of the same 32-byte public key** | `Licence.java`: `Base64.getDecoder()`, then a 32-byte length check; `Ed25519.verify` checks the ticket with it |
| Nebula Launcher `kLicencePublicKey` | **64 lowercase hexadecimal characters of the same public key** | `core.cpp`: `licence_key_pinned()` requires exactly 64 hex characters, and `nebula::ed25519_verify_hex` verifies the ticket's signature over the base64url payload |

The two public forms are the same 32 bytes: base64 for the Java client, hex for the
C++ launcher. The fingerprint below is the SHA-256 of those 32 bytes, which is
what makes one key recognisable in all three places.

The ticket itself is
`<base64url(payload)>.<base64url(Ed25519(signing key, base64url(payload)))>`,
with the payload
`{"schema":1,"subject":"<nebula uuid>","device":"<sha256 hex>","licence":<id>,"issuedAt":…,"expiresAt":…}`.

## The key this product pins

One public key, two encodings, one fingerprint. These are the values in the
launcher and the client as they stand, and the service must hold the matching
private half:

```
client (base64)  hANk1X6zohETYR7vRhyRrKSu6NwKdB6qzRKUo26ABmg=
launcher (hex)   840364d57eb3a21113611eef461c91aca4aee8dc0a741eaacd1294a36e800668
sha256           5b51f7c65a438621cd73b06636b6be5540541a65a6a1b9d5ad1cdddac99dcc91
```

`GET /v1/licence/key` must answer `{"key":"hANk1X6zohETYR7vRhyRrKSu6NwKdB6qzRKUo26ABmg="}`
for that pair to be the one the builds trust. If it answers anything else, the
service is running another key and every ticket will be refused as
`not signed by this product's licence key` — stop and fix the host before
activating a licence.

The client's own build check (`nebulaLicenceCheck`, `LicenceCheck.checkThePinnedKey`)
decodes the base64 to 32 bytes, re-encodes it to hex and computes the SHA-256, so
the three values above are verified on every build rather than by eye.

## Generating it once

`scripts/keygen-licence.py` runs on any machine with Python 3 (it needs no
package: the curve arithmetic is in the file, and it refuses to produce a key
until it reproduces RFC 8032's published vectors, §7.1).

```bash
python3 skins/scripts/keygen-licence.py --out ~/nebula-licence
```

It prints the public key in both forms and the fingerprint, and writes:

* `nebula-licence.seed` — mode `0600`, the base64 seed, **never printed**;
* `nebula-licence.pub` — mode `0644`, the two public forms and the fingerprint.

It refuses to overwrite an existing seed: the pair is generated once. Replace it
only by deliberately removing the file, and never while a build trusts the old
public key.

## Where each half goes

The private half:

1. stays on the machine that generated it, and on the service's host as a runtime
   secret — never in Git, in an image, in a build log, or in the launcher and the
   mod;
2. reaches the service through its environment file (below), which the service
   account owns with mode `0600`;
3. is rotated by generating a new pair, updating both public halves in the builds
   and the service's key together, and only then removing the old seed.

The public half:

1. `Licence.PUBLIC_KEY` in Nebula-Client (`src/main/java/com/nebula/client/licence/Licence.java`),
   base64 as the script prints it;
2. `kLicencePublicKey` in Nebula-Launcher (`cpp/Nebula/Modules/Core/core.cpp`),
   hex as the script prints it;
3. both are committed: a public key is not a secret, and pinning it in the builds
   is what stops a substituted API answer from verifying its own ticket.

Until both are set, the launcher and the client report `no_key` and grant
nothing — they never fall back to trusting an answer.

## Putting the private half on the host

The service reads `SKINS_LICENCE_KEY` from its environment. On the Debian host:

```bash
# From the machine that generated the pair, over ssh — one copy, no echo:
scp ~/nebula-licence/nebula-licence.seed nebula@host:/tmp/nebula-licence.seed

# On the host, as root, once:
install -d -m 0700 -o nebula -g nebula /etc/nebula-skins
install -m 0600 -o nebula -g nebula /tmp/nebula-licence.seed \
        /etc/nebula-skins/licence.seed
shred -u /tmp/nebula-licence.seed 2>/dev/null || rm -f /tmp/nebula-licence.seed
```

`nebula-skins.service` then names that file, and the variable is built from it at
start rather than being written into the unit:

```ini
[Service]
EnvironmentFile=/etc/nebula-skins/licence.seed.env
```

```bash
# The env file holds one line; it is built with install, never with echo, so the
# seed is not in a shell history or in a terminal transcript:
install -m 0600 -o nebula -g nebula /dev/null /etc/nebula-skins/licence.seed.env
printf 'SKINS_LICENCE_KEY=%s\n' "$(cat /etc/nebula-skins/licence.seed)" \
  > /etc/nebula-skins/licence.seed.env
chmod 0600 /etc/nebula-skins/licence.seed.env
systemctl restart nebula-skins
```

`SKINS_LICENCE_KEY` is the seed's base64 with the newline removed; `$(cat …)`
does that. Nothing prints it: the service's own log line says
`licenceKey=configured (32 bytes)`, which is `config.Describe`'s doing.

If the file is missing or empty, the service starts and issues no ticket: the
launcher then reports `no_key` and refuses a launch, which is the honest answer
for a deployment that has not been given a key.

## Checking that all three agree

1. The generator's own vectors: a run that prints
   `the pair verifies against RFC 8032's vectors and its own ticket` is a run
   whose signer and verifier are the RFC ones.
2. The service's published key:
   `curl -s https://nebula.xyz.ci/api/skins/v1/licence/key` must answer
   `{"key":"<the base64 you pasted into the client>"}`. A different value means
   the host is running another key — stop and fix it before activating a licence.
3. The fingerprint: `nebula-licence.pub`'s `sha256` line is the SHA-256 of the
   32 public bytes, and it must be the same one in the client's base64 and in the
   launcher's hex.
4. The launcher and the client: a launch whose licence is active is verified
   twice — by `core.cpp` before the game starts, and by `Licence.java` inside the
   game. A mismatch shows as `REFUSED` with `the ticket is not signed by this
   product's licence key`.

## The rules this file keeps

* No private key in Git, in an image, in a log, in a ticket or in a build.
* No key generation, and no signing, in the launcher or in the mod: they verify
  only.
* No invented key format: the four rows at the top are the four places the code
  reads a key, and nothing else reads one.
* No silent trust: a build without a key says `no_key`, and a build with a key
  refuses a ticket it did not sign.
