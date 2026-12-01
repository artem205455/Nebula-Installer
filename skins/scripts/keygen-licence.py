#!/usr/bin/env python3
"""Generate the Nebula licence Ed25519 key pair, once, on an operator's device.

This is an OPERATOR tool, not part of the product: it runs where the key pair is
created, it is never shipped in the launcher, the installer or the mod, and the
private seed it writes never enters this repository. `docs/LICENCE-KEYS.md` says
how the public half reaches the launcher and the client and how the private half
reaches the service.

Formats, as the code that reads them requires (verified against the sources):

  SKINS_LICENCE_KEY     base64 (standard alphabet) of the 32-byte SEED
                        internal/licence/licence.go: decodeKey() accepts a
                        32-byte seed or a 64-byte private key, standard base64
                        first, then base64url; empty means "no tickets".
  GET /v1/licence/key   {"key": "<base64 of the 32-byte PUBLIC key>"}
                        internal/licence/licence.go: PublicKey().
  Nebula Client         Licence.PUBLIC_KEY = base64 of the 32-byte PUBLIC key
                        (Java Base64.getDecoder(), Nebula-Client Licence.java).
  Nebula Launcher       kLicencePublicKey = 64 lowercase HEX characters of the
                        same PUBLIC key (Nebula-Launcher core.cpp
                        licence_key_pinned() and nebula::ed25519_verify_hex).

The private seed is written to a file with mode 0600 and never printed.
The public key is printed in both forms, plus its SHA-256 fingerprint, so the
same key can be recognised in the service, the launcher and the client.

Run:  python3 keygen-licence.py [--out DIR]
"""

import argparse
import base64
import hashlib
import os
import sys

P = 2 ** 255 - 19
Q = 2 ** 252 + 27742317777372353535851937790883648493
D = (-121665 * pow(121666, P - 2, P)) % P
SQRT_M1 = pow(2, (P - 1) // 4, P)


def inv(x):
    return pow(x, P - 2, P)


def point_decode(raw):
    if len(raw) != 32:
        return None
    value = int.from_bytes(raw, "little")
    sign = (value >> 255) & 1
    y = value & ((1 << 255) - 1)
    if y >= P:
        return None
    yy = y * y % P
    u = (yy - 1) % P
    v = (D * yy + 1) % P
    if v == 0:
        return None
    x2 = u * inv(v) % P
    x = pow(x2, (P + 3) // 8, P)
    if (x * x - x2) % P != 0:
        x = x * SQRT_M1 % P
    if (x * x - x2) % P != 0:
        return None
    if x == 0 and sign == 1:
        return None
    if (x & 1) != sign:
        x = P - x
    return (x, y)


def point_add(first, second):
    x1, y1 = first
    x2, y2 = second
    t = D * x1 * x2 * y1 * y2 % P
    return (
        (x1 * y2 + x2 * y1) * inv(1 + t) % P,
        (y1 * y2 + x1 * x2) * inv(1 - t) % P,
    )


def point_mul(point, scalar):
    result = (0, 1)
    while scalar > 0:
        if scalar & 1:
            result = point_add(result, point)
        point = point_add(point, point)
        scalar >>= 1
    return result


def point_encode(point):
    x, y = point
    raw = bytearray(y.to_bytes(32, "little"))
    if x & 1:
        raw[31] |= 0x80
    return bytes(raw)


def base_point():
    y = 4 * inv(5) % P
    yy = y * y % P
    x2 = (yy - 1) * inv(D * yy + 1) % P
    x = pow(x2, (P + 3) // 8, P)
    if (x * x - x2) % P != 0:
        x = x * SQRT_M1 % P
    if (x * x - x2) % P != 0:
        raise ValueError("the base point is not on the curve")
    if x & 1:
        x = P - x
    return (x, y)


BASE = base_point()


def secret_scalar(seed):
    hashed = hashlib.sha512(seed).digest()
    scalar = int.from_bytes(hashed[:32], "little")
    scalar &= (1 << 254) - 8
    scalar |= 1 << 254
    return scalar, hashed[32:]


def public_key(seed):
    scalar, _ = secret_scalar(seed)
    return point_encode(point_mul(BASE, scalar))


def sign(seed, message):
    scalar, prefix = secret_scalar(seed)
    public = point_encode(point_mul(BASE, scalar))
    r = int.from_bytes(hashlib.sha512(prefix + message).digest(), "little") % Q
    encoded_r = point_encode(point_mul(BASE, r))
    k = int.from_bytes(
        hashlib.sha512(encoded_r + public + message).digest(), "little") % Q
    s = (r + k * scalar) % Q
    return encoded_r + s.to_bytes(32, "little")


def verify(public, message, signature):
    if len(public) != 32 or len(signature) != 64:
        return False
    key = point_decode(public)
    encoded_r = signature[:32]
    r_point = point_decode(encoded_r)
    if key is None or r_point is None:
        return False
    s = int.from_bytes(signature[32:], "little")
    if s >= Q:
        return False
    k = int.from_bytes(
        hashlib.sha512(encoded_r + public + message).digest(), "little") % Q
    return point_mul(BASE, s) == point_add(r_point, point_mul(key, k))


# RFC 8032 §7.1: the published vectors, so a broken implementation is found
# here rather than by a licence that refuses every valid ticket.
VECTORS = [
    (
        "9d61b19deffd5a60ba844af492ec2cc44449c5697b326919703bac031cae7f60",
        "",
        "d75a980182b10ab7d54bfed3c964073a0ee172f3daa62325af021a68f707511a",
        "e5564300c360ac729086e2cc806e828a84877f1eb8e5d974d873e06522490155"
        "5fb8821590a33bacc61e39701cf9b46bd25bf5f0595bbe24655141438e7a100b",
    ),
    (
        "4ccd089b28ff96da9db6c346ec114e0f5b8a319f35aba624da8cf6ed4fb8a6fb",
        "72",
        "3d4017c3e843895a92b70aa74d1b7ebc9c982ccf2ec4968cc0cd55f12af4660c",
        "92a009a9f0d4cab8720e820b5f642540a2b27b5416503f8fb3762223ebdb69da"
        "085ac1e43e15996e458f3613d0f11d8c387b2eaeb4302aeeb00d291612bb0c00",
    ),
    (
        "c5aa8df43f9f837bedb7442f31dcb7b166d38535076f094b85ce3a2e0b4458f7",
        "af82",
        "fc51cd8e6218a1a38da47ed00230f0580816ed13ba3303ac5deb911548908025",
        "6291d657deec24024827e69c3abe01a30ce548a284743a445e3680d7db5ac3ac"
        "18ff9b538d16f290ae67f760984dc6594a7c15e9716ed28dc027beceea1ec40a",
    ),
]


def self_test():
    for seed_hex, message_hex, public_hex, signature_hex in VECTORS:
        seed = bytes.fromhex(seed_hex)
        message = bytes.fromhex(message_hex)
        public = public_key(seed)
        signature = sign(seed, message)
        if public.hex() != public_hex:
            return "the public key of RFC 8032 vector " + seed_hex[:8] + " is wrong"
        if signature.hex() != signature_hex:
            return "the signature of RFC 8032 vector " + seed_hex[:8] + " is wrong"
        if not verify(public, message, signature):
            return "a vector signature does not verify"
        broken = bytearray(signature)
        broken[0] ^= 1
        if verify(public, message, bytes(broken)):
            return "a broken signature verifies"
    return ""


def write_secret(path, seed):
    encoded = base64.b64encode(seed).decode("ascii")
    handle = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    try:
        os.write(handle, (encoded + "\n").encode("ascii"))
    finally:
        os.close(handle)
    os.chmod(path, 0o600)
    return encoded


def main():
    parser = argparse.ArgumentParser(
        description="Generate the Nebula licence Ed25519 key pair, once.")
    parser.add_argument("--out", default=".",
                        help="the folder the private seed is written to")
    args = parser.parse_args()

    problem = self_test()
    if problem:
        print("nebula: " + problem, file=sys.stderr)
        print("nebula: no key was generated", file=sys.stderr)
        return 2

    folder = os.path.abspath(args.out)
    os.makedirs(folder, exist_ok=True)
    os.chmod(folder, 0o700)
    seed_path = os.path.join(folder, "nebula-licence.seed")
    if os.path.exists(seed_path):
        print("nebula: " + seed_path + " already exists", file=sys.stderr)
        print("nebula: the pair is generated once; remove it only to replace the key",
              file=sys.stderr)
        return 1

    seed = os.urandom(32)
    seed_base64 = write_secret(seed_path, seed)
    public = public_key(seed)
    fingerprint = hashlib.sha256(public).hexdigest()
    signature = sign(seed, b"nebula-licence-self-test")
    if not verify(public, b"nebula-licence-self-test", signature):
        print("nebula: the generated pair does not verify", file=sys.stderr)
        return 2

    public_base64 = base64.b64encode(public).decode("ascii")
    public_hex = public.hex()
    public_path = os.path.join(folder, "nebula-licence.pub")
    with open(public_path, "w", encoding="ascii") as handle:
        handle.write("client   " + public_base64 + "\n")
        handle.write("launcher " + public_hex + "\n")
        handle.write("sha256   " + fingerprint + "\n")
    os.chmod(public_path, 0o644)

    print("nebula: the pair verifies against RFC 8032's vectors and its own ticket")
    print("")
    print("public key, for Nebula Client (Licence.PUBLIC_KEY, base64):")
    print("  " + public_base64)
    print("")
    print("public key, for Nebula Launcher (kLicencePublicKey, 64 hex):")
    print("  " + public_hex)
    print("")
    print("fingerprint (SHA-256 of the public key):")
    print("  " + fingerprint)
    print("")
    print("private seed: " + seed_path + " (mode 0600, not printed)")
    print("its base64 form is the value SKINS_LICENCE_KEY takes:")
    print("  a " + str(len(seed_base64)) + " character base64 string of the 32-byte seed")
    return 0


if __name__ == "__main__":
    sys.exit(main())
