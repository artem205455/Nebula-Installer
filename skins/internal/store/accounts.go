package store

// The second identity of docs/CONTRACT-SKINS.md §2.1.
//
// identity.go already holds AccountMicrosoft and AccountGuest: a Microsoft
// account that owns the game, and the name an earlier release used for an
// account without Minecraft. A Nebula Account is the second identity proper, and
// AccountGuest is read as one.

import (
	"context"
	"fmt"
	"strings"

	"github.com/nebula-client/installer/skins/internal/id"
)

// AccountNebula is a Nebula Account: no Minecraft licence is required, and its
// cosmetics are the catalog's.
const AccountNebula = "nebula"

// AccountUnknown is a value this service does not recognise.
//
// It is a refusal and not an identity: an account typed like this gets no
// catalog cosmetics and no administrative right, and the answer carries the row
// as it is rather than guessing what it means. An unknown value must never
// become a Nebula account by accident, because that is the identity that
// carries this service's cosmetics.
const AccountUnknown = "unknown"

// AccountTypeOf reads the column as one of the identities.
//
// Only a confirmed 'microsoft' is a Microsoft account, and only 'nebula' (or
// the earlier release's 'guest', which meant an account without Minecraft) is a
// Nebula account. Everything else — an empty value, a value a future migration
// adds, a broken row — is AccountUnknown.
func AccountTypeOf(column string) string {
	switch strings.ToLower(strings.TrimSpace(column)) {
	case AccountMicrosoft:
		return AccountMicrosoft
	case AccountNebula, AccountGuest:
		return AccountNebula
	default:
		return AccountUnknown
	}
}

// CreateNebulaAccount records one Nebula Account the panel proved, and answers
// the row.
//
// It is the only way this service creates an account with no Minecraft link, and
// its caller is the panel's adapter — never a client: the identity is the one
// the panel proved, and the name it holds for it. A UUID that is already
// recorded is ErrAlreadyExists, which is what the adapter maps to "already
// linked".
func (d *DB) CreateNebulaAccount(ctx context.Context, uuid id.UUID, displayName string) (User, error) {
	if _, err := d.db.ExecContext(ctx,
		`INSERT INTO users (nebula_uuid, display_name, account_type) VALUES (?, ?, ?)`,
		uuid[:], strings.TrimSpace(displayName), AccountNebula); err != nil {
		if isDuplicate(err, "uq_users_nebula") {
			return User{}, ErrAlreadyExists
		}
		return User{}, fmt.Errorf("store: record the Nebula account: %w", err)
	}
	return d.UserByNebulaUUID(ctx, uuid)
}
