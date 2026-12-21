package accountauth

// The interface is only useful if it fails closed: a provider that is not
// configured, a request that carries no session, a session that expired and a
// panel that is down must be four different answers, and none of them is an
// identity.

import (
	"context"
	"errors"
	"testing"
	"time"
)

// panel stands in for the future adapter of the real panel. It is a test double
// of the interface, not of the service: nothing in this package can reach it.
type panel struct {
	verified Verified
	err      error
	sessions []string
}

func (p *panel) Verify(_ context.Context, session string) (Verified, error) {
	p.sessions = append(p.sessions, session)
	if p.err != nil {
		return Verified{}, p.err
	}
	return p.verified, nil
}

// TestWithoutAProviderNothingIsConfirmed is the fail-closed rule: an instance
// with no panel adapter confirms no session, and says which reason it is.
func TestWithoutAProviderNothingIsConfirmed(t *testing.T) {
	provider := Provider(Refusing{})
	verified, err := provider.Verify(context.Background(), "any-session")
	if !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("Verify = %v, want ErrNotConfigured", err)
	}
	if verified.AccountID != "" || verified.DisplayName != "" || verified.Type != "" {
		t.Fatalf("a refusing provider answered an identity: %+v", verified)
	}
}

// TestTheProviderProvesAnIdentity is what a future adapter must answer: one
// stable identifier, the display name, the type and the life of the session.
func TestTheProviderProvesAnIdentity(t *testing.T) {
	expires := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	adapter := &panel{verified: Verified{
		AccountID:   "7c9e6679-7425-40de-944b-e07fc1f90ae7",
		DisplayName: "Kirill",
		Type:        AccountNebula,
		ExpiresAt:   expires,
	}}

	verified, err := Provider(adapter).Verify(context.Background(), "panel-session")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if verified.AccountID != "7c9e6679-7425-40de-944b-e07fc1f90ae7" || verified.DisplayName != "Kirill" {
		t.Fatalf("unexpected identity: %+v", verified)
	}
	if verified.Type != AccountNebula {
		t.Fatalf("the type is %q, want %q", verified.Type, AccountNebula)
	}
	if !verified.ExpiresAt.Equal(expires) {
		t.Fatalf("ExpiresAt = %s, want %s", verified.ExpiresAt, expires)
	}
	if len(adapter.sessions) != 1 || adapter.sessions[0] != "panel-session" {
		t.Fatalf("the provider was asked for %v", adapter.sessions)
	}
	// The printable form carries the identifier and the type, and no session.
	if text := verified.String(); text != "verified(account=7c9e6679-7425-40de-944b-e07fc1f90ae7, type=nebula)" {
		t.Fatalf("String() = %q", text)
	}
}

// TestTheRefusalsStayDifferent is what a caller answers with: a session that
// expired is not a session that is missing, and a panel that is down is
// neither.
func TestTheRefusalsStayDifferent(t *testing.T) {
	refusals := []error{ErrNotConfigured, ErrNoSession, ErrExpired, ErrUnavailable, ErrRejected}
	for i, left := range refusals {
		for j, right := range refusals {
			if i == j {
				continue
			}
			if errors.Is(left, right) {
				t.Fatalf("%v is reported as %v", left, right)
			}
		}
	}
	adapter := &panel{err: ErrExpired}
	if _, err := Provider(adapter).Verify(context.Background(), "old-session"); !errors.Is(err, ErrExpired) {
		t.Fatalf("an expired session = %v, want ErrExpired", err)
	}
}
