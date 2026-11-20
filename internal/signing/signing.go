// Package signing loads Ed25519 keys and produces release signatures. It is
// used by the release tool and by tests; the installer itself only verifies.
package signing

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
)

// ErrInvalidKey is returned for unusable key material.
var ErrInvalidKey = errors.New("invalid ed25519 key")

// ParsePrivateKey accepts a base64 (standard encoding) or hex encoded Ed25519
// seed (32 bytes) or private key (64 bytes).
func ParsePrivateKey(s string) (ed25519.PrivateKey, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, fmt.Errorf("%w: empty", ErrInvalidKey)
	}
	raw, err := decodeKey(s)
	if err != nil {
		return nil, err
	}
	switch len(raw) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	case ed25519.PrivateKeySize:
		// Re-derive from the seed so the embedded public half is always
		// consistent with what we sign with.
		return ed25519.NewKeyFromSeed(raw[:ed25519.SeedSize]), nil
	default:
		return nil, fmt.Errorf("%w: expected %d or %d bytes, got %d",
			ErrInvalidKey, ed25519.SeedSize, ed25519.PrivateKeySize, len(raw))
	}
}

// ParsePublicKey accepts a base64 or hex encoded Ed25519 public key.
func ParsePublicKey(s string) (ed25519.PublicKey, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, fmt.Errorf("%w: empty public key", ErrInvalidKey)
	}
	raw, err := decodeKey(s)
	if err != nil {
		return nil, err
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: expected %d bytes, got %d", ErrInvalidKey, ed25519.PublicKeySize, len(raw))
	}
	return ed25519.PublicKey(raw), nil
}

// LoadPrivateKeyFile reads a key file written by the keygen command.
func LoadPrivateKeyFile(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParsePrivateKey(string(data))
}

// EncodePublicKey returns the canonical base64 form used in keyrings and logs.
func EncodePublicKey(pub ed25519.PublicKey) string {
	return base64.StdEncoding.EncodeToString(pub)
}

// Sign returns the base64 signature of payload.
func Sign(priv ed25519.PrivateKey, payload []byte) (string, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return "", fmt.Errorf("%w: private key has %d bytes", ErrInvalidKey, len(priv))
	}
	return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, payload)), nil
}

// NewKeyPair creates a fresh key pair and returns the seed and the public key.
func NewKeyPair() (seed []byte, pub ed25519.PublicKey) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		// crypto/rand failure is unrecoverable; GenerateKey never returns an
		// error in practice.
		panic("ed25519 key generation failed: " + err.Error())
	}
	return priv.Seed(), pub
}

func decodeKey(s string) ([]byte, error) {
	if raw, err := base64.StdEncoding.DecodeString(s); err == nil {
		return raw, nil
	}
	if raw, err := base64.RawStdEncoding.DecodeString(s); err == nil {
		return raw, nil
	}
	clean := strings.TrimPrefix(strings.TrimPrefix(s, "0x"), "0X")
	if raw, err := hex.DecodeString(clean); err == nil {
		return raw, nil
	}
	return nil, fmt.Errorf("%w: not base64 or hex", ErrInvalidKey)
}
