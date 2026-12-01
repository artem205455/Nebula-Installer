// Package licence is the Nebula licence's ticket: a short-lived proof that a
// device may start the client, signed by this service and verified by the
// launcher without asking the network again.
//
// The ticket is never the licence itself. The licence is the row the store
// holds (active or revoked, and its seats); a launch asks the service for a
// ticket, the service answers only when the licence is active and the device is
// one of its seats, and the launcher verifies the signature and the expiry
// before it starts the game. A service that is down therefore blocks a launch
// instead of allowing one, which is the direction a licence has to fail in.
//
// The ticket is two base64url segments, joined by a dot:
//
//	<base64url(payload)>.<base64url(Ed25519(signing key, base64url(payload)))>
//
// The payload is one JSON object:
//
//	{"schema":1,"subject":"7c9e6679-7425-40de-944b-e07b7a56f9d2",
//	 "device":"9f2c…","licence":12,"issuedAt":1795000000,"expiresAt":1795000300}
//
// The subject is the Nebula UUID the licence belongs to, the device is the
// SHA-256 of the device identifier the launcher sent, and the ticket lives for
// five minutes: a launch that starts within that window is verified offline,
// and the next one asks again.
package licence

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// Schema is the ticket this build signs and reads.
	Schema = 1
	// Lifetime is how long one ticket is valid.
	Lifetime = 5 * time.Minute
	// maxTicket is the largest ticket this build reads.
	maxTicket = 2 << 10
)

// Refusals this package reports.
var (
	// ErrUnavailable is a deployment with no signing key: it cannot issue a
	// ticket, and it signs none instead of issuing one nobody can verify.
	ErrUnavailable = errors.New("licence: no signing key is configured")
	// ErrRejected is a ticket that is not this product's, or one that
	// expired.
	ErrRejected = errors.New("licence: the ticket is not one this product issued")
)

// Ticket is what the launcher verifies before it starts the client.
type Ticket struct {
	Schema    int    `json:"schema"`
	Subject   string `json:"subject"`
	Device    string `json:"device"`
	Licence   int64  `json:"licence"`
	IssuedAt  int64  `json:"issuedAt"`
	ExpiresAt int64  `json:"expiresAt"`
}

// Signer holds the private key and issues tickets.
type Signer struct {
	key ed25519.PrivateKey
	now func() time.Time
}

// NewSigner reads the key from its base64 form: a 32-byte seed or the 64-byte
// private key. An empty value is a deployment that issues no ticket, which is
// the correct answer for one whose licence service is not set up. A key that
// cannot be read is an error, not a silent refusal: a deployment that pasted
// half a key must be told at startup.
func NewSigner(encoded string, now func() time.Time) (*Signer, error) {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	raw := strings.TrimSpace(encoded)
	if raw == "" {
		return &Signer{now: now}, nil
	}
	key, err := decodeKey(raw)
	if err != nil {
		return nil, err
	}
	return &Signer{key: key, now: now}, nil
}

// Configured reports whether this deployment may issue a ticket.
func (s *Signer) Configured() bool {
	return s != nil && len(s.key) == ed25519.PrivateKeySize
}

// PublicKey is the key the launcher embeds, in base64. A public key is not a
// secret, and printing it is how a deployment is pinned by the builds.
func (s *Signer) PublicKey() string {
	if !s.Configured() {
		return ""
	}
	public := s.key.Public().(ed25519.PublicKey)
	return base64.StdEncoding.EncodeToString(public)
}

// Issue signs one ticket for one device of one licence.
func (s *Signer) Issue(subject, device string, licenceID int64) (string, int, error) {
	if !s.Configured() {
		return "", 0, ErrUnavailable
	}
	now := s.now()
	ticket := Ticket{
		Schema:    Schema,
		Subject:   strings.TrimSpace(subject),
		Device:    strings.TrimSpace(device),
		Licence:   licenceID,
		IssuedAt:  now.Unix(),
		ExpiresAt: now.Add(Lifetime).Unix(),
	}
	payload, err := json.Marshal(ticket)
	if err != nil {
		return "", 0, fmt.Errorf("licence: encode the ticket: %w", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	signature := ed25519.Sign(s.key, []byte(encoded))
	return encoded + "." + base64.RawURLEncoding.EncodeToString(signature),
		int(Lifetime / time.Second), nil
}

// Verify reads one ticket against the public key a build embeds.
func Verify(publicKey, ticket string, now func() time.Time) (Ticket, error) {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(publicKey))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return Ticket{}, ErrRejected
	}
	encoded, signature, found := strings.Cut(strings.TrimSpace(ticket), ".")
	if !found || encoded == "" || signature == "" || len(encoded)+len(signature) > maxTicket {
		return Ticket{}, ErrRejected
	}
	rawSignature, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil || len(rawSignature) != ed25519.SignatureSize {
		return Ticket{}, ErrRejected
	}
	if !ed25519.Verify(ed25519.PublicKey(raw), []byte(encoded), rawSignature) {
		return Ticket{}, ErrRejected
	}
	payload, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return Ticket{}, ErrRejected
	}
	var parsed Ticket
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return Ticket{}, ErrRejected
	}
	if parsed.Schema != Schema || parsed.Licence <= 0 || parsed.Subject == "" || parsed.Device == "" {
		return Ticket{}, ErrRejected
	}
	expires := time.Unix(parsed.ExpiresAt, 0).UTC()
	if parsed.ExpiresAt <= 0 || !now().Before(expires) {
		return Ticket{}, ErrRejected
	}
	return parsed, nil
}

// decodeKey reads the base64 seed or private key of a deployment.
func decodeKey(encoded string) (ed25519.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		raw, err = base64.RawURLEncoding.DecodeString(encoded)
	}
	if err != nil {
		return nil, fmt.Errorf("licence: SKINS_LICENCE_KEY is not base64: %w", err)
	}
	switch len(raw) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(raw), nil
	default:
		return nil, fmt.Errorf("licence: SKINS_LICENCE_KEY must be a %d-byte seed or a %d-byte key, got %d bytes",
			ed25519.SeedSize, ed25519.PrivateKeySize, len(raw))
	}
}
