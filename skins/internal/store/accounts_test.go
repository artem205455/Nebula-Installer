package store

// The account type is the one place a wrong reading would hand an account
// cosmetics it does not own, so every branch is pinned here, including the
// values that are not an identity at all.

import "testing"

// TestOnlyAConfirmedNebulaTypeIsANebulaAccount is §2.1 and §4: a Nebula account
// is recognised by its own value (or by the earlier release's guest), and
// nothing else is read as one.
func TestOnlyAConfirmedNebulaTypeIsANebulaAccount(t *testing.T) {
	nebula := []string{AccountNebula, AccountGuest, " NEBULA ", "Nebula"}
	for _, column := range nebula {
		if got := AccountTypeOf(column); got != AccountNebula {
			t.Fatalf("AccountTypeOf(%q) = %q, want %q", column, got, AccountNebula)
		}
	}

	microsoft := []string{AccountMicrosoft, "MICROSOFT", " microsoft "}
	for _, column := range microsoft {
		if got := AccountTypeOf(column); got != AccountMicrosoft {
			t.Fatalf("AccountTypeOf(%q) = %q, want %q", column, got, AccountMicrosoft)
		}
	}
}

// TestAnUnknownTypeIsNotAnIdentity is the safe reading: a value this service
// does not recognise never becomes a Nebula account, because that is the
// identity that carries the catalog's cosmetics.
func TestAnUnknownTypeIsNotAnIdentity(t *testing.T) {
	for _, column := range []string{"", "   ", "unknown", "guest2", "administrator", "0", "microsoft1"} {
		got := AccountTypeOf(column)
		if got != AccountUnknown {
			t.Fatalf("AccountTypeOf(%q) = %q, want %q", column, got, AccountUnknown)
		}
		if got == AccountNebula || got == AccountMicrosoft {
			t.Fatalf("AccountTypeOf(%q) is an identity", column)
		}
	}
}
