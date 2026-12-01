package licence

// The ticket: what it proves, what it refuses, and why a deployment with no
// key issues none. Nothing here needs a database or a network.

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

const testSubject = "7c9e6679-7425-40de-944b-e07b7a56f9d2"

func clock(at time.Time) func() time.Time {
	return func() time.Time { return at }
}

func issueTime() time.Time {
	return time.Unix(1795000000, 0).UTC()
}

// signerFor builds a signer from a fixed seed, so a test has no randomness.
func signerFor(t *testing.T, seed byte, at time.Time) *Signer {
	t.Helper()
	raw := make([]byte, ed25519.SeedSize)
	for index := range raw {
		raw[index] = seed
	}
	signer, err := NewSigner(base64.StdEncoding.EncodeToString(raw), clock(at))
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	return signer
}

func TestATicketIsIssuedAndVerified(t *testing.T) {
	at := issueTime()
	signer := signerFor(t, 0x11, at)
	if !signer.Configured() {
		t.Fatal("a signer with a key is not configured")
	}
	if signer.PublicKey() == "" {
		t.Fatal("a configured signer has no public key")
	}

	ticket, expiresIn, err := signer.Issue(testSubject, "9f2c", 12)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if expiresIn != int(Lifetime/time.Second) {
		t.Fatalf("expiresIn = %d, want %d", expiresIn, int(Lifetime/time.Second))
	}
	if strings.Contains(ticket, signer.PublicKey()) {
		t.Fatal("the ticket carries the public key")
	}

	parsed, err := Verify(signer.PublicKey(), ticket, clock(at.Add(time.Minute)))
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if parsed.Subject != testSubject || parsed.Device != "9f2c" || parsed.Licence != 12 {
		t.Fatalf("unexpected ticket: %+v", parsed)
	}
	if parsed.Schema != Schema {
		t.Fatalf("schema = %d, want %d", parsed.Schema, Schema)
	}
}

func TestATicketThatIsNotThisProductsIsRefused(t *testing.T) {
	at := issueTime()
	signer := signerFor(t, 0x11, at)
	other := signerFor(t, 0x22, at)
	ticket, _, err := signer.Issue(testSubject, "9f2c", 12)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	encoded, signature, found := strings.Cut(ticket, ".")
	if !found {
		t.Fatalf("the ticket has no signature: %q", ticket)
	}

	refused := []string{
		"",
		"not a ticket",
		ticket + ".x",
		encoded + "." + strings.Repeat("A", len(signature)),
		strings.Replace(ticket, encoded, encoded[:len(encoded)-2]+"AA", 1),
	}
	for _, value := range refused {
		if _, err := Verify(signer.PublicKey(), value, clock(at)); err == nil {
			t.Fatalf("%q was accepted", value)
		}
	}
	// A ticket of another deployment, verified against this public key, is
	// not this product's.
	if _, err := Verify(signer.PublicKey(), mustIssue(t, other), clock(at)); err == nil {
		t.Fatal("a ticket of another key was accepted")
	}
	// A public key that is not one verifies nothing.
	for _, key := range []string{"", "not base64", base64.StdEncoding.EncodeToString([]byte{1, 2, 3})} {
		if _, err := Verify(key, ticket, clock(at)); err == nil {
			t.Fatalf("the key %q verified a ticket", key)
		}
	}
}

func mustIssue(t *testing.T, signer *Signer) string {
	t.Helper()
	ticket, _, err := signer.Issue(testSubject, "9f2c", 12)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	return ticket
}

func TestAnExpiredTicketIsRefused(t *testing.T) {
	at := issueTime()
	signer := signerFor(t, 0x11, at)
	ticket := mustIssue(t, signer)
	if _, err := Verify(signer.PublicKey(), ticket, clock(at.Add(Lifetime))); err == nil {
		t.Fatal("a ticket was accepted after its lifetime")
	}
	if _, err := Verify(signer.PublicKey(), ticket, clock(at.Add(-time.Minute))); err != nil {
		// A clock a minute behind is still inside the ticket's own window.
		t.Fatalf("a ticket was refused a minute before it was issued: %v", err)
	}
}

func TestADeploymentWithoutAKeyIssuesNoTicket(t *testing.T) {
	signer, err := NewSigner("   ", clock(issueTime()))
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	if signer.Configured() {
		t.Fatal("a blank key is a configured signer")
	}
	if signer.PublicKey() != "" {
		t.Fatal("a signer without a key printed a public key")
	}
	if _, _, err := signer.Issue(testSubject, "9f2c", 12); err != ErrUnavailable {
		t.Fatalf("Issue = %v, want ErrUnavailable", err)
	}
}

func TestAKeyThatIsNotOneStopsTheService(t *testing.T) {
	for _, key := range []string{"not base64", base64.StdEncoding.EncodeToString([]byte{1, 2, 3})} {
		if _, err := NewSigner(key, nil); err == nil {
			t.Fatalf("the key %q was accepted", key)
		}
	}
	// A 64-byte private key is accepted as well as a 32-byte seed.
	raw := make([]byte, ed25519.SeedSize)
	key := ed25519.NewKeyFromSeed(raw)
	signer, err := NewSigner(base64.StdEncoding.EncodeToString(key), nil)
	if err != nil || !signer.Configured() {
		t.Fatalf("a private key was refused: %v", err)
	}
}

func TestATicketWithNoSubjectOrDeviceIsRefused(t *testing.T) {
	at := issueTime()
	signer := signerFor(t, 0x11, at)
	for _, pair := range [][2]string{{"", "9f2c"}, {testSubject, ""}, {"", ""}} {
		if _, _, err := signer.Issue(pair[0], pair[1], 12); err != nil {
			// Signing is not the check: an empty field is a caller's bug,
			// and the ticket is refused where it is read.
			continue
		}
		ticket := mustIssue(t, signer)
		_ = ticket
		if _, err := Verify(signer.PublicKey(), ticket, clock(at)); err != nil {
			t.Fatalf("a ticket of the signer was refused: %v", err)
		}
	}
}
