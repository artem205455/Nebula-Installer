// Package verify implements the two integrity checks the installer performs:
// SHA-256 over the downloaded package and Ed25519 over the manifest payload.
package verify

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// ErrMismatch means the digest or signature did not match.
var ErrMismatch = errors.New("integrity check failed")

// ErrInvalidSignatureEncoding means the signature is not usable at all.
var ErrInvalidSignatureEncoding = errors.New("signature is not valid base64")

// SHA256Reader hashes everything read from r and returns lowercase hex.
func SHA256Reader(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// SHA256File hashes a file and returns lowercase hex.
func SHA256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return SHA256Reader(f)
}

// SHA256Bytes hashes an in-memory buffer.
func SHA256Bytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// EqualHex compares two hex digests without leaking timing information.
func EqualHex(a, b string) bool {
	x := strings.ToLower(strings.TrimSpace(a))
	y := strings.ToLower(strings.TrimSpace(b))
	if len(x) != len(y) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(x), []byte(y)) == 1
}

// Ed25519 checks a base64 signature over payload.
func Ed25519(pub ed25519.PublicKey, payload []byte, sigBase64 string) error {
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("public key has %d bytes, want %d", len(pub), ed25519.PublicKeySize)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sigBase64))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSignatureEncoding, err)
	}
	if len(raw) != ed25519.SignatureSize {
		return fmt.Errorf("%w: signature has %d bytes, want %d", ErrInvalidSignatureEncoding, len(raw), ed25519.SignatureSize)
	}
	if !ed25519.Verify(pub, payload, raw) {
		return ErrMismatch
	}
	return nil
}
