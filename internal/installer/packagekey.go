package installer

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"
)

// PackageKeyB64 can be embedded at build time for encrypted releases:
//
//	-ldflags "-X github.com/nebula-client/installer/internal/pkgkey... "
//
// The value is the base64 AES-256 key. It is intentionally empty by default;
// unencrypted releases need no key at all.
var PackageKeyB64 = ""

// DefaultPackageKey resolves the AES-256-GCM key for a key id.
//
// Order: NEBULA_PACKAGE_KEY environment variable, then the embedded value. An
// attacker who can set the environment variable still cannot make the installer
// accept a different package, because the manifest signature (checked earlier)
// pins the ciphertext digest and GCM authenticates the plaintext; a wrong key
// only produces a decryption failure.
func DefaultPackageKey(keyID string) ([]byte, error) {
	if v := strings.TrimSpace(os.Getenv("NEBULA_PACKAGE_KEY")); v != "" {
		key, err := decodeKey(v)
		if err != nil {
			return nil, fmt.Errorf("NEBULA_PACKAGE_KEY: %w", err)
		}
		return key, nil
	}
	if v := strings.TrimSpace(PackageKeyB64); v != "" {
		key, err := decodeKey(v)
		if err != nil {
			return nil, fmt.Errorf("embedded package key: %w", err)
		}
		return key, nil
	}
	id := keyID
	if id == "" {
		id = "default"
	}
	return nil, fmt.Errorf("package is encrypted with key %q but this installer has no key "+
		"(set NEBULA_PACKAGE_KEY or embed one at build time)", id)
}

func decodeKey(v string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return nil, fmt.Errorf("not valid base64: %w", err)
	}
	if len(raw) != 32 {
		return nil, fmt.Errorf("AES-256 key must be 32 bytes, got %d", len(raw))
	}
	return raw, nil
}
