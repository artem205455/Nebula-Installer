// The site's own assertion of a browser session, verified here with one shared
// secret.
//
// The site owns the account: it holds the password, the email and the browser
// session, and it is the only component that runs the Microsoft chain
// (docs/CONTRACT-SKINS.md §2.2). This service therefore never reads a
// password, an email or a browser cookie: the site's backend proves its own
// session and signs one assertion for it, and this service verifies that
// assertion and nothing else.
//
// The assertion is two base64url segments, joined by one dot:
//
//	<base64url(payload)>.<base64url(HMAC-SHA-256(secret, base64url(payload)))>
//
// The payload is one JSON object:
//
//	{"schema":1,"purpose":"link","minecraftUuid":"7c9e6679-7425-40de-944b-e07b7a56f9d2",
//	 "name":"Notch","expiresAt":1795000000}
//
// The MAC is computed over the encoded payload, so no JSON canonicalisation is
// involved. Verification checks the MAC in constant time, the schema, the
// purpose, the machine-readable UUID in its canonical dashed spelling, the name
// and the expiry: an assertion that is not this build's is a refusal, and a
// deployment without a secret refuses every assertion instead of believing one.
//
// An assertion is short-lived and single-use in practice: it proves a session
// for one confirmation, and the linking code it confirms is itself consumed by
// the first call (§6.3). A code that is replayed after that is refused by the
// store, not by this package.
package siteauth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nebula-client/installer/skins/internal/id"
)

const (
	// Schema is the assertion this build reads. A newer one is refused rather
	// than read as if it were this shape.
	Schema = 1
	// PurposeLink is the only purpose this service accepts: an assertion the
	// site signs for something else is not a linking session.
	PurposeLink = "link"
	// maxAssertion is the largest assertion this service reads: two 256-byte
	// segments and a dot.
	maxAssertion = 2 << 10
	// maxClockSkew tolerates a site and a service on machines whose clocks
	// differ by a few seconds, in the expiry's favour only by this much.
	maxClockSkew = 30 * time.Second
)

// ErrMalformed is an assertion that is not this shape at all.
var ErrMalformed = errors.New("siteauth: the assertion is not the one this service reads")

// Assertion is what the site signs for one browser session.
type Assertion struct {
	// Schema is Schema, and no other value is accepted.
	Schema int `json:"schema"`
	// Purpose is PurposeLink, and no other value is accepted.
	Purpose string `json:"purpose"`
	// MinecraftUUID is the account the site proved, as a UUID with dashes.
	MinecraftUUID string `json:"minecraftUuid"`
	// Name is the Minecraft display name the site holds for it.
	Name string `json:"name"`
	// ExpiresAt is when the assertion stops being valid, in Unix seconds.
	ExpiresAt int64 `json:"expiresAt"`
}

// Signer holds the shared secret and signs one assertion. It is the site's side
// of the same format, so a Go backend can use this package directly and another
// backend can reproduce four lines of it.
type Signer struct {
	secret []byte
}

// Signer builds the signing side around one secret.
func NewSigner(secret string) *Signer {
	return &Signer{secret: []byte(strings.TrimSpace(secret))}
}

// Sign returns the assertion for one payload. It refuses an empty secret, so a
// deployment can never sign with nothing.
func (s *Signer) Sign(assertion Assertion) (string, error) {
	if s == nil || len(s.secret) == 0 {
		return "", ErrUnavailable
	}
	if assertion.Schema == 0 {
		assertion.Schema = Schema
	}
	if assertion.Purpose == "" {
		assertion.Purpose = PurposeLink
	}
	payload, err := json.Marshal(assertion)
	if err != nil {
		return "", fmt.Errorf("siteauth: encode the assertion: %w", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	return encoded + "." + sign(s.secret, encoded), nil
}

// Verifier proves an assertion against one shared secret.
type Verifier struct {
	secret []byte
	now    func() time.Time
}

// NewVerifier reads the secret. An empty value is a verifier that refuses
// every assertion, which is the correct answer for a deployment whose site does
// not sign one. A nil clock is the wall clock.
func NewVerifier(secret string, now func() time.Time) *Verifier {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &Verifier{secret: []byte(strings.TrimSpace(secret)), now: now}
}

// Configured reports whether this deployment may confirm a linking attempt.
func (v *Verifier) Configured() bool {
	return v != nil && len(v.secret) > 0
}

// Verify proves one assertion and reads the Minecraft account it names.
func (v *Verifier) Verify(_ context.Context, session string) (Verified, error) {
	if !v.Configured() {
		return Verified{}, ErrUnavailable
	}
	raw := strings.TrimSpace(session)
	if raw == "" || len(raw) > maxAssertion {
		return Verified{}, ErrUnauthorized
	}
	encoded, mac, found := strings.Cut(raw, ".")
	if !found || encoded == "" || mac == "" {
		return Verified{}, ErrUnauthorized
	}
	// The MAC is compared before the payload is parsed: a payload this
	// service did not sign is not one to read.
	if !hmac.Equal([]byte(mac), []byte(sign(v.secret, encoded))) {
		return Verified{}, ErrUnauthorized
	}
	payload, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return Verified{}, ErrUnauthorized
	}
	var assertion Assertion
	if err := json.Unmarshal(payload, &assertion); err != nil {
		return Verified{}, ErrUnauthorized
	}
	if assertion.Schema != Schema || assertion.Purpose != PurposeLink {
		return Verified{}, ErrUnauthorized
	}
	expires := time.Unix(assertion.ExpiresAt, 0).UTC()
	if assertion.ExpiresAt <= 0 || !v.now().Before(expires.Add(maxClockSkew)) {
		return Verified{}, ErrUnauthorized
	}
	uuid, err := id.ParseUUID(assertion.MinecraftUUID)
	if err != nil {
		return Verified{}, ErrUnauthorized
	}
	// The payload names one account, in one spelling: 32 hex digits without
	// dashes is the same value, and reading it here would give two strings for
	// one account and let a site and this service disagree about which was
	// signed.
	if !strings.EqualFold(uuid.String(), strings.TrimSpace(assertion.MinecraftUUID)) {
		return Verified{}, ErrUnauthorized
	}
	name := strings.TrimSpace(assertion.Name)
	if !ValidName(name) {
		return Verified{}, ErrUnauthorized
	}
	return Verified{MinecraftUUID: uuid, DisplayName: name}, nil
}

// ValidName reports whether a value is a Minecraft display name: 1 to 16
// letters, digits or underscores.
func ValidName(name string) bool {
	if name == "" || len(name) > 16 {
		return false
	}
	for index := 0; index < len(name); index++ {
		character := name[index]
		letter := (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z')
		digit := character >= '0' && character <= '9'
		if !letter && !digit && character != '_' {
			return false
		}
	}
	return true
}

// sign is the MAC of one encoded payload.
func sign(secret []byte, encoded string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(encoded))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
