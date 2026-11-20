package keys_test

import (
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
	// The shipped keyring is empty on purpose: a release build without an
	// embedded key must refuse to install rather than trust anything.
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
