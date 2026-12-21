// Package secret hashes and verifies the password of a Nebula Account.
//
// A password is never stored: PBKDF2-HMAC-SHA256 (RFC 2898) with a random
// 16-byte salt and 210 000 iterations is kept instead, and a login recomputes
// it and compares in constant time. Nothing here is invented: the PRF is
// crypto/hmac over crypto/sha256, both of the standard library, and the hash
// is self-describing so a later parameter change can be read rather than
// guessed.
package secret

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	// Algorithm is the first field of a stored hash.
	Algorithm = "pbkdf2-sha256"
	// Iterations is what a new hash is made with.
	Iterations = 210000
	// SaltBytes and KeyBytes are the sizes of a new hash.
	SaltBytes = 16
	KeyBytes  = 32
	// MinPassword and MaxPassword bound what a player may choose.
	MinPassword = 8
	MaxPassword = 128
)

// ErrHash is a stored value that is not one this package wrote.
var ErrHash = errors.New("secret: the stored password hash is not one this package wrote")

// Problem reports what is wrong with a password, or an empty string when it is
// one a player may use. A password is counted in characters, and only the
// length is checked: a rule about which characters are allowed turns a
// password into a puzzle.
func Problem(password string) string {
	length := len([]rune(password))
	if length < MinPassword {
		return "a password is at least 8 characters"
	}
	if length > MaxPassword {
		return "a password is at most 128 characters"
	}
	for _, r := range password {
		if r < 0x20 || r == 0x7f {
			return "a password carries no control character"
		}
	}
	return ""
}

// Hash reads a password into the value the database keeps. The format is
// `pbkdf2-sha256$<iterations>$<salt>$<key>`, both parts base64url without
// padding, so a hash written by another version of this package says what it
// is instead of being read as a different one.
func Hash(password string) (string, error) {
	salt := make([]byte, SaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("secret: read the salt: %w", err)
	}
	key := pbkdf2([]byte(password), salt, Iterations, KeyBytes)
	return Algorithm + "$" + strconv.Itoa(Iterations) + "$" +
		base64.RawURLEncoding.EncodeToString(salt) + "$" +
		base64.RawURLEncoding.EncodeToString(key), nil
}

// Verify reports whether a password is the one a stored hash was made from.
// A stored value that is not one this package wrote is false, never an error:
// a login answers the same way for a broken row and a wrong password.
func Verify(stored, password string) bool {
	parts := strings.Split(strings.TrimSpace(stored), "$")
	if len(parts) != 4 || parts[0] != Algorithm {
		return false
	}
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations < 1 || iterations > Iterations*4 {
		return false
	}
	salt, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(salt) == 0 {
		return false
	}
	want, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil || len(want) == 0 {
		return false
	}
	got := pbkdf2([]byte(password), salt, iterations, len(want))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// pbkdf2 is RFC 2898 §5.2 with HMAC-SHA256 as the PRF.
func pbkdf2(password, salt []byte, iterations, length int) []byte {
	prf := hmac.New(sha256.New, password)
	blocks := (length + sha256.Size - 1) / sha256.Size
	out := make([]byte, 0, blocks*sha256.Size)
	counter := make([]byte, 4)
	for block := 1; block <= blocks; block++ {
		prf.Reset()
		prf.Write(salt)
		binary.BigEndian.PutUint32(counter, uint32(block))
		prf.Write(counter)
		sum := prf.Sum(nil)
		blockOut := make([]byte, len(sum))
		copy(blockOut, sum)
		for i := 1; i < iterations; i++ {
			prf.Reset()
			prf.Write(sum)
			sum = prf.Sum(sum[:0])
			for j := range blockOut {
				blockOut[j] ^= sum[j]
			}
		}
		out = append(out, blockOut...)
	}
	return out[:length]
}
