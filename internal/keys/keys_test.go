package keys_test

import (
	"crypto/ed25519"
	"errors"
	"testing"

	"github.com/nebula-client/installer/internal/keys"
	"github.com/nebula-client/installer/internal/signing"
)

func TestResolveUsesKeyring(t *testing.T) {
	_, pub := signing.NewKeyPair()
	previous, existed := keys.Keyring["unit-test-key"]
	keys.Keyring["unit-test-key"] = signing.EncodePublicKey(pub)
	t.Cleanup(func() {
		if existed {
			keys.Keyring["unit-test-key"] = previous
			return
		}
		delete(keys.Keyring, "unit-test-key")
	})

	got, err := keys.Resolve("unit-test-key")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if !got.Equal(pub) {
		t.Fatal("resolved key differs from the embedded one")
	}
}

func TestResolveUnknownKey(t *testing.T) {
	if _, err := keys.Resolve("no-such-key"); !errors.Is(err, keys.ErrNotConfigured) {
		t.Fatalf("got %v, want ErrNotConfigured", err)
	}
}

func TestResolveEmptyKeyringFails(t *testing.T) {
	// A build whose keyring entry is still empty must refuse to install rather
	// than trust anything. The shipped keyring may already carry the real key, so
	// the entry is emptied here and restored afterwards; what is under test is
	// the refusal, not whether a key has been embedded yet.
	previous, existed := keys.Keyring[keys.DefaultKeyID]
	keys.Keyring[keys.DefaultKeyID] = ""
	t.Cleanup(func() {
		if existed {
			keys.Keyring[keys.DefaultKeyID] = previous
			return
		}
		delete(keys.Keyring, keys.DefaultKeyID)
	})
	if _, err := keys.Resolve(keys.DefaultKeyID); !errors.Is(err, keys.ErrNotConfigured) {
		t.Fatalf("got %v, want ErrNotConfigured", err)
	}
}

func TestResolveRejectsMalformedKey(t *testing.T) {
	previous, existed := keys.Keyring["broken"]
	keys.Keyring["broken"] = "not-base64!!"
	t.Cleanup(func() {
		if existed {
			keys.Keyring["broken"] = previous
			return
		}
		delete(keys.Keyring, "broken")
	})
	if _, err := keys.Resolve("broken"); err == nil {
		t.Fatal("a malformed key must not resolve")
	}
}

// The embedded keyring carries one usable public key: 32 bytes after the base64
// the client's release tool writes, resolved by the default id and by no other
// component's id, so a launcher manifest can never be verified by the client's key.
func TestKeyringCarriesTheReleaseKey(t *testing.T) {
	pub, err := keys.Resolve(keys.DefaultKeyID)
	if err != nil {
		t.Fatalf("Resolve(%q): %v", keys.DefaultKeyID, err)
	}
	if len(pub) != ed25519.PublicKeySize {
		t.Fatalf("the embedded key is %d bytes, want %d", len(pub), ed25519.PublicKeySize)
	}
	zero := true
	for _, b := range pub {
		if b != 0 {
			zero = false
			break
		}
	}
	if zero {
		t.Fatal("the embedded key is all zeros")
	}
	if _, err := keys.Resolve(""); err != nil {
		t.Fatalf("an empty key id must resolve to the default: %v", err)
	}
	if _, err := keys.Resolve("client-release-1"); err == nil {
		t.Fatal("the client's key id must not resolve to the launcher's key")
	}
}
