package id

import (
	"bytes"
	"crypto/sha256"
	"strings"
	"testing"
)

// TestUUIDIsVersion4 pins what the identity is: 16 random bytes with the
// version 4 bits and the RFC 4122 variant, and never a value twice.
func TestUUIDIsVersion4(t *testing.T) {
	seen := map[UUID]bool{}
	for i := 0; i < 512; i++ {
		uuid, err := NewUUID()
		if err != nil {
			t.Fatalf("NewUUID: %v", err)
		}
		if uuid[6]&0xf0 != 0x40 {
			t.Fatalf("%s is not a version 4 UUID", uuid.String())
		}
		if uuid[8]&0xc0 != 0x80 {
			t.Fatalf("%s has no RFC 4122 variant", uuid.String())
		}
		if seen[uuid] {
			t.Fatalf("NewUUID returned %s twice", uuid.String())
		}
		seen[uuid] = true
	}
}

func TestParseUUIDRoundTrips(t *testing.T) {
	uuid, err := NewUUID()
	if err != nil {
		t.Fatalf("NewUUID: %v", err)
	}
	text := uuid.String()
	if len(text) != 36 || strings.Count(text, "-") != 4 {
		t.Fatalf("String = %q, want 36 characters with four dashes", text)
	}
	parsed, err := ParseUUID(text)
	if err != nil {
		t.Fatalf("ParseUUID(%q): %v", text, err)
	}
	if parsed != uuid {
		t.Fatalf("ParseUUID(%q) = %s, want %s", text, parsed.String(), text)
	}

	// Upper case and a value without dashes are the same UUID.
	parsed, err = ParseUUID(strings.ToUpper(strings.ReplaceAll(text, "-", "")))
	if err != nil || parsed != uuid {
		t.Fatalf("ParseUUID without dashes = %s, %v; want %s", parsed.String(), err, text)
	}

	for _, bad := range []string{"", "not-a-uuid", "7c9e6679-7425-40de-944b", "zzzz6679742540de944be07fc1f90ae7"} {
		if _, err := ParseUUID(bad); err == nil {
			t.Fatalf("ParseUUID(%q) must be refused", bad)
		}
	}
}

// TestNewTokenCarriesItsPrefixAndIsUnique proves a token is 32 random bytes
// with a prefix that says what it is, and that two are never the same.
func TestNewTokenCarriesItsPrefixAndIsUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, prefix := range []string{PrefixAccess, PrefixRefresh, PrefixSite} {
		for i := 0; i < 64; i++ {
			token, err := NewToken(prefix)
			if err != nil {
				t.Fatalf("NewToken(%q): %v", prefix, err)
			}
			if !strings.HasPrefix(token, prefix) {
				t.Fatalf("NewToken(%q) = %q, which does not start with the prefix", prefix, token)
			}
			if len(token) != len(prefix)+43 {
				t.Fatalf("NewToken(%q) is %d characters, want %d", prefix, len(token), len(prefix)+43)
			}
			if seen[token] {
				t.Fatal("NewToken returned the same token twice")
			}
			seen[token] = true
		}
	}
}

// TestHashIsTheSHA256OfTheRawToken is the rule of §7: the database keeps the
// digest, so nothing is ever stored that could be replayed.
func TestHashIsTheSHA256OfTheRawToken(t *testing.T) {
	token, err := NewToken(PrefixAccess)
	if err != nil {
		t.Fatalf("NewToken: %v", err)
	}
	want := sha256.Sum256([]byte(token))
	got := Hash(token)
	if !bytes.Equal(got, want[:]) {
		t.Fatalf("Hash = %x, want %x", got, want[:])
	}
	if bytes.Contains(got, []byte(token)) {
		t.Fatal("Hash carries the raw token")
	}
	// A different token is a different digest, and one byte matters.
	other := Hash(token + "x")
	if bytes.Equal(got, other) {
		t.Fatal("two different tokens have the same digest")
	}
}

func TestNewFamilyIsRandom(t *testing.T) {
	seen := map[[16]byte]bool{}
	for i := 0; i < 128; i++ {
		family, err := NewFamily()
		if err != nil {
			t.Fatalf("NewFamily: %v", err)
		}
		if seen[family] {
			t.Fatal("NewFamily returned the same family twice")
		}
		seen[family] = true
	}
}

func TestNewStateIsURLSafeAndRandom(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 128; i++ {
		state, err := NewState()
		if err != nil {
			t.Fatalf("NewState: %v", err)
		}
		if len(state) != 43 {
			t.Fatalf("NewState = %q, want 43 characters for 32 bytes", state)
		}
		if strings.ContainsAny(state, "+/=") {
			t.Fatalf("NewState = %q, which is not base64url without padding", state)
		}
		if seen[state] {
			t.Fatal("NewState returned the same state twice")
		}
		seen[state] = true
	}
}

// TestNewCodeIsTheShortCodeTheSiteTypes pins the shape §6.2 shows and the
// alphabet that has no letter a player can confuse with another.
func TestNewCodeIsTheShortCodeTheSiteTypes(t *testing.T) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	seen := map[string]bool{}
	for i := 0; i < 512; i++ {
		code, err := NewCode()
		if err != nil {
			t.Fatalf("NewCode: %v", err)
		}
		if len(code) != 13 || !strings.HasPrefix(code, "NBL-") {
			t.Fatalf("NewCode = %q, want NBL-XXXX-XXXX", code)
		}
		groups := strings.Split(strings.TrimPrefix(code, "NBL-"), "-")
		if len(groups) != 2 {
			t.Fatalf("NewCode = %q, want two groups", code)
		}
		for _, group := range groups {
			if len(group) != 4 {
				t.Fatalf("NewCode = %q, want two groups of four", code)
			}
			for _, char := range group {
				if !strings.ContainsRune(alphabet, char) {
					t.Fatalf("NewCode = %q, which uses a character outside the alphabet (%q)", code, char)
				}
			}
		}
		if seen[code] {
			t.Fatal("NewCode returned the same code twice")
		}
		seen[code] = true
	}
}
