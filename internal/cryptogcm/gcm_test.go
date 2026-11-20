package cryptogcm_test

import (
	"bytes"
	"crypto/rand"
	"errors"
	"testing"

	"github.com/nebula-client/installer/internal/cryptogcm"
)

func testKey() []byte {
	return bytes.Repeat([]byte{0x42}, cryptogcm.KeySize)
}

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return b
}

func TestRoundTripAcrossChunks(t *testing.T) {
	// Larger than one chunk, misaligned on purpose, so the chunk framing is
	// exercised including a short final chunk.
	plain := randomBytes(t, cryptogcm.ChunkSize*2+12345)
	var sealed bytes.Buffer
	if err := cryptogcm.Encrypt(testKey(), "pkg-2024-01", bytes.NewReader(plain), &sealed); err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if !cryptogcm.IsContainer(sealed.Bytes()) {
		t.Fatal("container magic missing")
	}

	var out bytes.Buffer
	keyID, err := cryptogcm.Decrypt(testKey(), bytes.NewReader(sealed.Bytes()), &out)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if keyID != "pkg-2024-01" {
		t.Fatalf("key id = %q", keyID)
	}
	if !bytes.Equal(out.Bytes(), plain) {
		t.Fatal("plaintext differs from the original")
	}
}

func TestEncryptEmptyStream(t *testing.T) {
	var sealed bytes.Buffer
	if err := cryptogcm.Encrypt(testKey(), "", bytes.NewReader(nil), &sealed); err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	var out bytes.Buffer
	if _, err := cryptogcm.Decrypt(testKey(), bytes.NewReader(sealed.Bytes()), &out); err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("decrypted %d bytes from an empty stream", out.Len())
	}
}

func TestWrongKeyIsRejected(t *testing.T) {
	var sealed bytes.Buffer
	if err := cryptogcm.Encrypt(testKey(), "k", bytes.NewReader([]byte("secret payload")), &sealed); err != nil {
		t.Fatal(err)
	}
	wrong := bytes.Repeat([]byte{0x43}, cryptogcm.KeySize)
	var out bytes.Buffer
	if _, err := cryptogcm.Decrypt(wrong, bytes.NewReader(sealed.Bytes()), &out); !errors.Is(err, cryptogcm.ErrAuth) {
		t.Fatalf("got %v, want ErrAuth", err)
	}
}

func TestTamperedCiphertextIsRejected(t *testing.T) {
	var sealed bytes.Buffer
	if err := cryptogcm.Encrypt(testKey(), "k", bytes.NewReader([]byte("secret payload")), &sealed); err != nil {
		t.Fatal(err)
	}
	data := sealed.Bytes()
	data[len(data)-1] ^= 0xff
	var out bytes.Buffer
	if _, err := cryptogcm.Decrypt(testKey(), bytes.NewReader(data), &out); !errors.Is(err, cryptogcm.ErrAuth) {
		t.Fatalf("got %v, want ErrAuth", err)
	}
}

func TestRejectsWrongKeySize(t *testing.T) {
	var buf bytes.Buffer
	if err := cryptogcm.Encrypt(bytes.Repeat([]byte{1}, 16), "k", bytes.NewReader([]byte("x")), &buf); !errors.Is(err, cryptogcm.ErrKey) {
		t.Fatalf("got %v, want ErrKey", err)
	}
	if _, err := cryptogcm.Decrypt(nil, bytes.NewReader(nil), &buf); !errors.Is(err, cryptogcm.ErrKey) {
		t.Fatalf("got %v, want ErrKey", err)
	}
}

func TestTruncatedContainerIsRejected(t *testing.T) {
	var sealed bytes.Buffer
	if err := cryptogcm.Encrypt(testKey(), "k", bytes.NewReader([]byte("payload")), &sealed); err != nil {
		t.Fatal(err)
	}
	data := sealed.Bytes()
	var out bytes.Buffer
	if _, err := cryptogcm.Decrypt(testKey(), bytes.NewReader(data[:len(data)-4]), &out); err == nil {
		t.Fatal("a truncated container must not decrypt")
	}
	if _, err := cryptogcm.Decrypt(testKey(), bytes.NewReader([]byte("NOPE")), &out); !errors.Is(err, cryptogcm.ErrFormat) {
		t.Fatalf("got %v, want ErrFormat", err)
	}
}
