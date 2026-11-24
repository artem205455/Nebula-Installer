// Package siteauth is the one thing Nebula Skins trusts about a person: a site
// session that the site's own OAuth chain resolved to a Minecraft UUID
// (docs/CONTRACT-SKINS.md §2.2).
//
// The interface exists because the verification is not this service's to make:
// the site holds the session, and only the site can say which Minecraft UUID
// that session proved. A service without a verifier therefore refuses every
// confirmation instead of believing a UUID a caller states, and the refusing
// implementation is the one a deployment without the site starts with.
package siteauth

import (
	"context"
	"errors"

	"github.com/nebula-client/installer/skins/internal/id"
)

// Refusals a verifier reports.
var (
	// ErrUnauthorized is a session that is missing, unknown or expired.
	ErrUnauthorized = errors.New("siteauth: the site session is missing or invalid")
	// ErrUnavailable is a service with no verifier configured: it cannot say
	// who a session belongs to, so it confirms nothing.
	ErrUnavailable = errors.New("siteauth: no site session verifier is configured")
)

// Verified is what the site proved: one Minecraft UUID and the name it holds
// for it.
type Verified struct {
	MinecraftUUID id.UUID
	DisplayName   string
}

// String keeps a verified identity printable without a hidden field: a Minecraft
// UUID is public, and it is the only thing this prints.
func (v Verified) String() string {
	return "verified(minecraftUuid=" + v.MinecraftUUID.String() + ")"
}

// Provider proves a site session. It is the only way a Minecraft UUID is
// accepted as linked.
type Provider interface {
	Verify(ctx context.Context, session string) (Verified, error)
}

// Unconfigured refuses everything. It is not a bypass and not a test double: it
// is what a deployment answers before the site's own verifier exists, so a
// confirmation fails with a configuration error instead of being trusted.
type Unconfigured struct{}

// Verify always refuses.
func (Unconfigured) Verify(context.Context, string) (Verified, error) {
	return Verified{}, ErrUnavailable
}
