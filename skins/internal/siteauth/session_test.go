package siteauth

// The site's assertion: what it proves, what it refuses, and why a deployment
// without the secret believes nothing. Nothing here needs a database or a
// network, so these checks run everywhere the module is built.

import (
	"context"
	"strings"
	"testing"
	"time"
)

const (
	testSecret = "a shared secret that only the site and this service know"
	testUUID   = "7c9e6679-7425-40de-944b-e07b7a56f9d2"
	testName   = "Notch"
)

// fixed is the clock both sides share, so an expiry is checked without waiting.
func fixed() time.Time {
	return time.Unix(1795000000, 0).UTC()
}

func signer(t *testing.T) *Signer {
	t.Helper()
	return NewSigner(testSecret)
}

func assertion(expiresAt int64) Assertion {
	return Assertion{
		Schema:        Schema,
		Purpose:       PurposeLink,
		MinecraftUUID: testUUID,
		Name:          testName,
		ExpiresAt:     expiresAt,
	}
}

func TestAnAssertionThisServiceSignedIsVerified(t *testing.T) {
	proof, err := signer(t).Sign(assertion(fixed().Add(5 * time.Minute).Unix()))
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	verifier := NewVerifier(testSecret, fixed)
	verified, err := verifier.Verify(context.Background(), proof)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got := verified.MinecraftUUID.String(); got != testUUID {
		t.Fatalf("minecraftUuid = %q, want %q", got, testUUID)
	}
	if verified.DisplayName != testName {
		t.Fatalf("name = %q, want %q", verified.DisplayName, testName)
	}
}

func TestAnAssertionThatIsNotThisServicesIsRefused(t *testing.T) {
	proof, err := signer(t).Sign(assertion(fixed().Add(time.Minute).Unix()))
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	encoded, mac, found := strings.Cut(proof, ".")
	if !found {
		t.Fatalf("the proof has no MAC: %q", proof)
	}

	refused := []string{
		"",
		"not an assertion",
		proof + ".x",
		encoded + "." + strings.Repeat("A", len(mac)),
		// A payload that was changed after it was signed.
		strings.Replace(proof, encoded, encoded[:len(encoded)-2]+"AA", 1),
		// The secret of another deployment.
		mustSign(t, NewSigner("another secret"), assertion(fixed().Add(time.Minute).Unix())),
	}
	verifier := NewVerifier(testSecret, fixed)
	for _, value := range refused {
		if _, err := verifier.Verify(context.Background(), value); err == nil {
			t.Fatalf("%q was accepted", value)
		}
	}
}

func mustSign(t *testing.T, who *Signer, value Assertion) string {
	t.Helper()
	proof, err := who.Sign(value)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	return proof
}

func TestAnExpiredOrWrongAssertionIsRefused(t *testing.T) {
	verifier := NewVerifier(testSecret, fixed)
	cases := []struct {
		name      string
		assertion Assertion
	}{
		{"expired", assertion(fixed().Add(-2 * time.Minute).Unix())},
		{"no expiry", assertion(0)},
		{"another purpose", func() Assertion {
			value := assertion(fixed().Add(time.Minute).Unix())
			value.Purpose = "logout"
			return value
		}()},
		{"another schema", func() Assertion {
			value := assertion(fixed().Add(time.Minute).Unix())
			value.Schema = 2
			return value
		}()},
		{"no uuid", func() Assertion {
			value := assertion(fixed().Add(time.Minute).Unix())
			value.MinecraftUUID = ""
			return value
		}()},
		{"not a uuid", func() Assertion {
			value := assertion(fixed().Add(time.Minute).Unix())
			value.MinecraftUUID = "not-a-uuid"
			return value
		}()},
		// The same account in another spelling: the assertion names one UUID
		// with dashes, and 32 hex digits is not that payload.
		{"a uuid without dashes", func() Assertion {
			value := assertion(fixed().Add(time.Minute).Unix())
			value.MinecraftUUID = "7c9e6679742540de944be07b7a56f9d2"
			return value
		}()},
		{"not a minecraft name", func() Assertion {
			value := assertion(fixed().Add(time.Minute).Unix())
			value.Name = "not a name"
			return value
		}()},
		{"name too long", func() Assertion {
			value := assertion(fixed().Add(time.Minute).Unix())
			value.Name = "abcdefghijklmnopq"
			return value
		}()},
		{"no name", func() Assertion {
			value := assertion(fixed().Add(time.Minute).Unix())
			value.Name = ""
			return value
		}()},
	}
	for _, test := range cases {
		proof, err := signer(t).Sign(test.assertion)
		if err != nil {
			t.Fatalf("%s: Sign: %v", test.name, err)
		}
		// The MAC is correct in every one of these: what is refused is the
		// assertion, not the signature.
		if _, err := verifier.Verify(context.Background(), proof); err == nil {
			t.Fatalf("%s was accepted", test.name)
		}
	}
}

func TestADeploymentWithoutASecretBelievesNothing(t *testing.T) {
	proof, err := signer(t).Sign(assertion(fixed().Add(time.Minute).Unix()))
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	verifier := NewVerifier("   ", fixed)
	if verifier.Configured() {
		t.Fatal("a blank secret is a configured deployment")
	}
	if _, err := verifier.Verify(context.Background(), proof); err != ErrUnavailable {
		t.Fatalf("Verify = %v, want ErrUnavailable", err)
	}
	// A deployment with no secret cannot sign one either, so nothing can turn
	// itself into a site by signing its own assertion.
	if _, err := NewSigner("").Sign(assertion(fixed().Unix())); err != ErrUnavailable {
		t.Fatalf("an empty signer produced an assertion: %v", err)
	}
}

func TestTheAssertionCarriesNoSecretInTheClear(t *testing.T) {
	proof, err := signer(t).Sign(assertion(fixed().Add(time.Minute).Unix()))
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	if strings.Contains(proof, testSecret) {
		t.Fatal("the assertion carries the shared secret")
	}
	payload, mac, found := strings.Cut(proof, ".")
	if !found || payload == "" || mac == "" {
		t.Fatalf("the assertion is not two segments: %q", proof)
	}
	if strings.Contains(mac, testSecret) {
		t.Fatal("the MAC carries the shared secret")
	}
}

func TestAMinecraftNameIsTheGamesOwnAlphabet(t *testing.T) {
	valid := []string{"Notch", "a", "nebula_client_1", "0123456789", "abcdefghijklmnop"}
	for _, name := range valid {
		if !ValidName(name) {
			t.Fatalf("%q was refused", name)
		}
	}
	invalid := []string{"", "not a name", "name-dash", "abcdefghijklmnopq", "имя", "name!"}
	for _, name := range invalid {
		if ValidName(name) {
			t.Fatalf("%q was accepted", name)
		}
	}
}
