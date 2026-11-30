// Package accountauth is the one thing Nebula Skins would trust about a Nebula
// Account panel session: that the panel proved who the person is.
//
// It is deliberately not implemented against a real panel yet — no route of the
// panel exists — so a deployment starts with Refusing{}, which answers
// ErrNotConfigured and confirms nothing. This interface is the contract a future
// panel adapter implements: it is the only way a session becomes an identity,
// and nothing a client sends is believed without it.
//
// The two identities of the product are kept apart here as well: a Microsoft
// account that owns Minecraft Java Edition and a Nebula Account are different
// accounts even when they share a display name, and a session proves exactly one
// of them.
package accountauth

import (
	"context"
	"errors"
	"time"
)

// The identity a session proved.
const (
	// AccountMicrosoft is a Microsoft account that owns Minecraft Java
	// Edition. Its cosmetics are Mojang's own.
	AccountMicrosoft = "microsoft"
	// AccountNebula is a Nebula Account: no Minecraft licence is required,
	// and its cosmetics are the catalog's.
	AccountNebula = "nebula"
)

// Refusals a verifier reports.
//
// A caller distinguishes them, because "sign in again", "the panel is
// unreachable" and "the panel refused" are different things for the person
// reading the answer.
var (
	// ErrNotConfigured is a service with no panel adapter: it confirms nothing.
	ErrNotConfigured = errors.New("accountauth: no Nebula Account provider is configured")
	// ErrNoSession is a request that carries no session at all.
	ErrNoSession = errors.New("accountauth: the request carries no Nebula Account session")
	// ErrExpired is a session the panel says is over.
	ErrExpired = errors.New("accountauth: the Nebula Account session expired")
	// ErrUnavailable is a panel that did not answer: its store or the panel
	// itself is down, so nothing is confirmed.
	ErrUnavailable = errors.New("accountauth: the Nebula Account panel is unavailable")
	// ErrRejected is a session the panel refused.
	ErrRejected = errors.New("accountauth: the panel refused the session")
)

// Verified is what the panel proved about one session.
type Verified struct {
	// AccountID is the panel's own stable identifier for the account: the
	// Nebula UUID the Skins service stores. A display name is never an
	// identifier, and two accounts may hold the same one.
	AccountID string
	// DisplayName is the name the panel shows for the account. It is display
	// only: it never identifies a row and never joins two accounts.
	DisplayName string
	// Type is AccountMicrosoft or AccountNebula.
	Type string
	// ExpiresAt is when the panel's session ends. A zero value means the
	// panel did not say, and the caller decides what its own lifetime is.
	ExpiresAt time.Time
}

// String keeps a verified identity printable without a hidden field: a Nebula
// UUID is public, and it is the only identifier this prints.
func (v Verified) String() string {
	return "verified(account=" + v.AccountID + ", type=" + v.Type + ")"
}

// Provider proves a panel session. It is the only way a Nebula Account is
// accepted as the caller's identity.
type Provider interface {
	Verify(ctx context.Context, session string) (Verified, error)
}

// Refusing refuses everything. It is not a bypass and not a test double: it is
// what a deployment answers before a panel adapter exists, so a session fails
// with a configuration error instead of being trusted.
type Refusing struct{}

// Verify always refuses, and says why.
func (Refusing) Verify(context.Context, string) (Verified, error) {
	return Verified{}, ErrNotConfigured
}
