package siteauth

import (
	"context"
	"errors"
	"testing"

	"github.com/nebula-client/installer/skins/internal/id"
)

// TestUnconfiguredRefusesEverything is the rule that matters most in this
// package: a service without the site's verifier confirms nothing.
func TestUnconfiguredRefusesEverything(t *testing.T) {
	var provider Provider = Unconfigured{}
	verified, err := provider.Verify(context.Background(), "any session")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Verify = %v, want ErrUnavailable", err)
	}
	if verified.MinecraftUUID != (id.UUID{}) || verified.DisplayName != "" {
		t.Fatalf("Unconfigured returned an identity: %+v", verified)
	}
}
