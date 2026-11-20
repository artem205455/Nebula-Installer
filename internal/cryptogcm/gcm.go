// Package cryptogcm seals release packages with AES-256-GCM.
//
// Only standard library primitives are used: crypto/aes, crypto/cipher,
// crypto/rand. Nothing here invents a construction; the container is a plain
// sequence of independently authenticated chunks with a random nonce prefix and
// a counter, which is the usual way to AEAD a stream without loading it into
// memory.
//
// Honest scope: the client must hold the key to decrypt, so this protects a
// package in transit and at rest on a mirror, not from a user who can read the
// installer. HTTPS remains the primary transport protection.
package cryptogcm

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	// Magic marks a sealed container: "NBLA".
	Magic = "NBLA"
	// Version is the container version.
	Version = 1
	// KeySize is the only accepted key size (AES-256).
	KeySize = 32
	// ChunkSize is the plaintext chunk size.
	ChunkSize = 1 << 20
	nonceSize = 12
	tagSize   = 16
	prefixLen = 8
)

// Errors.
var (
	ErrKey    = errors.New("aes-256-gcm: key must be 32 bytes")
	ErrFormat = errors.New("aes-256-gcm: malformed container")
	ErrAuth   = errors.New("aes-256-gcm: authentication failed")
)

// Encrypt seals everything read from src into dst.
func Encrypt(key []byte, keyID string, src io.Reader, dst io.Writer) error {
	gcm, err := newGCM(key)
	if err != nil {
		return err
	}
	if len(keyID) > 255 {
		return fmt.Errorf("%w: key id is longer than 255 bytes", ErrFormat)
	}
	prefix := make([]byte, prefixLen)
	if _, err := io.ReadFull(rand.Reader, prefix); err != nil {
		return fmt.Errorf("aes-256-gcm: nonce prefix: %w", err)
	}

	header := make([]byte, 0, 6+len(keyID)+prefixLen)
	header = append(header, Magic...)
	header = append(header, Version, byte(len(keyID)))
	header = append(header, keyID...)
	header = append(header, prefix...)
	if _, err := dst.Write(header); err != nil {
		return err
	}

	buf := make([]byte, ChunkSize)
	var counter uint32
	for {
		n, rerr := io.ReadFull(src, buf)
		if n > 0 {
			sealed := gcm.Seal(nil, nonce(prefix, counter), buf[:n], header)
			var length [4]byte
			binary.BigEndian.PutUint32(length[:], uint32(len(sealed)))
			if _, err := dst.Write(length[:]); err != nil {
				return err
			}
			if _, err := dst.Write(sealed); err != nil {
				return err
			}
			counter++
		}
		if errors.Is(rerr, io.EOF) || errors.Is(rerr, io.ErrUnexpectedEOF) {
			return nil
		}
		if rerr != nil {
			return rerr
		}
	}
}

// Decrypt opens a container produced by Encrypt and writes the plaintext to
// dst. It returns the key id recorded in the container.
func Decrypt(key []byte, src io.Reader, dst io.Writer) (string, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return "", err
	}

	head := make([]byte, 6)
	if _, err := io.ReadFull(src, head); err != nil {
		return "", fmt.Errorf("%w: %v", ErrFormat, err)
	}
	if string(head[:4]) != Magic {
		return "", fmt.Errorf("%w: bad magic", ErrFormat)
	}
	if head[4] != Version {
		return "", fmt.Errorf("%w: unsupported version %d", ErrFormat, head[4])
	}
	idLen := int(head[5])
	rest := make([]byte, idLen+prefixLen)
	if _, err := io.ReadFull(src, rest); err != nil {
		return "", fmt.Errorf("%w: truncated header", ErrFormat)
	}
	keyID := string(rest[:idLen])
	prefix := rest[idLen:]

	header := make([]byte, 0, len(head)+len(rest))
	header = append(append(header, head...), rest...)

	var counter uint32
	var length [4]byte
	for {
		if _, err := io.ReadFull(src, length[:]); err != nil {
			if errors.Is(err, io.EOF) {
				return keyID, nil
			}
			return keyID, fmt.Errorf("%w: truncated chunk header", ErrFormat)
		}
		n := binary.BigEndian.Uint32(length[:])
		if n < tagSize || n > ChunkSize+tagSize {
			return keyID, fmt.Errorf("%w: invalid chunk length %d", ErrFormat, n)
		}
		sealed := make([]byte, n)
		if _, err := io.ReadFull(src, sealed); err != nil {
			return keyID, fmt.Errorf("%w: truncated chunk", ErrFormat)
		}
		plain, err := gcm.Open(nil, nonce(prefix, counter), sealed, header)
		if err != nil {
			return keyID, ErrAuth
		}
		if _, err := dst.Write(plain); err != nil {
			return keyID, err
		}
		counter++
	}
}

// IsContainer reports whether data starts with the container magic.
func IsContainer(data []byte) bool {
	return len(data) >= len(Magic) && string(data[:len(Magic)]) == Magic
}

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("%w: got %d bytes", ErrKey, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// nonce builds the per-chunk nonce from the random prefix and the counter.
func nonce(prefix []byte, counter uint32) []byte {
	n := make([]byte, nonceSize)
	copy(n, prefix)
	binary.BigEndian.PutUint32(n[prefixLen:], counter)
	return n
}
