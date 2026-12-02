// Package id makes and reads the identifiers of Nebula Skins: the Nebula UUID,
// the opaque tokens and the families the refresh tokens rotate through.
//
// Every identifier is random, never derived from a Microsoft or Minecraft one,
// and nothing here prints a token: Hash is what the database keeps, and the raw
// value exists only in the answer that hands it to its owner.
package id

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// Token prefixes. They say what a value is, and they make a token easy to
// recognise in a log that should not carry one.
const (
	PrefixAccess  = "nb_at_"
	PrefixRefresh = "nb_rt_"
	PrefixSite    = "nb_site_"
)

// ErrUUID is returned for a value that is not a UUID.
var ErrUUID = errors.New("not a UUID")

// UUID is a 16-byte identifier, stored as BINARY(16).
type UUID [16]byte

// NewUUID returns a random version 4 UUID.
func NewUUID() (UUID, error) {
	var uuid UUID
	if _, err := rand.Read(uuid[:]); err != nil {
		return UUID{}, err
	}
	uuid[6] = (uuid[6] & 0x0f) | 0x40
	uuid[8] = (uuid[8] & 0x3f) | 0x80
	return uuid, nil
}

// OfflineUUID is the identity Minecraft itself gives a player in offline mode:
// version 3 of "OfflinePlayer:" and the name.
//
// MD5 is what the game uses for that identity and it is not a security hash:
// the value names one player in a cracked session and nothing else, and no
// secret is derived from it. A real Mojang UUID is random, so the two never
// meet by construction.
func OfflineUUID(name string) UUID {
	sum := md5.Sum([]byte("OfflinePlayer:" + name))
	var uuid UUID
	copy(uuid[:], sum[:])
	uuid[6] = (uuid[6] & 0x0f) | 0x30
	uuid[8] = (uuid[8] & 0x3f) | 0x80
	return uuid
}

// ParseUUID reads a UUID with or without dashes.
func ParseUUID(raw string) (UUID, error) {
	clean := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), "-", ""))
	if len(clean) != 32 {
		return UUID{}, fmt.Errorf("%w: %q", ErrUUID, raw)
	}
	decoded, err := hex.DecodeString(clean)
	if err != nil {
		return UUID{}, fmt.Errorf("%w: %q", ErrUUID, raw)
	}
	var uuid UUID
	copy(uuid[:], decoded)
	return uuid, nil
}

// String formats a UUID with dashes.
func (u UUID) String() string {
	hexed := hex.EncodeToString(u[:])
	return hexed[0:8] + "-" + hexed[8:12] + "-" + hexed[12:16] + "-" + hexed[16:20] + "-" + hexed[20:32]
}

// NewToken returns a raw opaque token with its prefix and 32 random bytes.
func NewToken(prefix string) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

// Hash is what the database keeps for a raw token: its SHA-256.
func Hash(raw string) []byte {
	sum := sha256.Sum256([]byte(raw))
	return sum[:]
}

// NewFamily returns the family a login's tokens rotate through.
func NewFamily() ([16]byte, error) {
	var family [16]byte
	if _, err := rand.Read(family[:]); err != nil {
		return family, err
	}
	return family, nil
}

// NewState returns the state of one linking attempt: 32 random bytes.
func NewState() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// NewCode returns the short code a player types on the site.
func NewCode() (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	out := make([]byte, 0, 11)
	for i, b := range buf {
		if i == 4 {
			out = append(out, '-')
		}
		out = append(out, alphabet[int(b)%len(alphabet)])
	}
	return "NBL-" + string(out), nil
}
