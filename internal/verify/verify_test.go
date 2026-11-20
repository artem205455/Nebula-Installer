package verify_test

import (
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nebula-client/installer/internal/signing"
	"github.com/nebula-client/installer/internal/verify"
)

const abcDigest = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"

func TestSHA256Bytes(t *testing.T) {
	if got := verify.SHA256Bytes([]byte("abc")); got != abcDigest {
		t.Fatalf("SHA256Bytes(abc) = %s", got)
	}
}

func TestSHA256FileAndEqualHex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "abc.bin")
	if err := os.WriteFile(path, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := verify.SHA256File(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != abcDigest {
		t.Fatalf("SHA256File = %s", got)
	}
	if !verify.EqualHex(got, strings.ToUpper(abcDigest)) {
		t.Error("EqualHex should ignore case")
	}
	if verify.EqualHex(got, "deadbeef") {
		t.Error("EqualHex matched different digests")
	}
}

func TestSHA256FileMissing(t *testing.T) {
	if _, err := verify.SHA256File(filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Fatal("hashing a missing file should fail")
	}
}

func TestEd25519(t *testing.T) {
	seed, pub := signing.NewKeyPair()
	priv := ed25519.NewKeyFromSeed(seed)
	payload := []byte("nebula manifest payload")

	sig, err := signing.Sign(priv, payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := verify.Ed25519(pub, payload, sig); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	if err := verify.Ed25519(pub, []byte("tampered"), sig); !errors.Is(err, verify.ErrMismatch) {
		t.Fatalf("tampered payload: got %v, want ErrMismatch", err)
	}
	if err := verify.Ed25519(pub, payload, "not base64!!"); !errors.Is(err, verify.ErrInvalidSignatureEncoding) {
		t.Fatalf("bad encoding: got %v", err)
	}
	if err := verify.Ed25519(ed25519.PublicKey("short"), payload, sig); err == nil {
		t.Fatal("a short public key must be rejected")
	}
}

func TestSigningKeyParsing(t *testing.T) {
	seed, pub := signing.NewKeyPair()

	priv, err := signing.ParsePrivateKey(signing.EncodePublicKey(seed))
	if err != nil {
		t.Fatalf("seed should parse: %v", err)
	}
	if !priv.Public().(ed25519.PublicKey).Equal(pub) {
		t.Fatal("private key does not match the generated public key")
	}

	parsed, err := signing.ParsePublicKey(signing.EncodePublicKey(pub))
	if err != nil {
		t.Fatalf("public key should parse: %v", err)
	}
	if !parsed.Equal(pub) {
		t.Fatal("parsed public key differs")
	}

	if _, err := signing.ParsePublicKey("not a key"); !errors.Is(err, signing.ErrInvalidKey) {
		t.Fatalf("garbage key: got %v", err)
	}
	if _, err := signing.ParsePrivateKey(""); !errors.Is(err, signing.ErrInvalidKey) {
		t.Fatalf("empty key: got %v", err)
	}
}
