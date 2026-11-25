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

// AccountTypeOf reads the column as one of the two identities.
//
// A Microsoft account is the one whose cosmetics are Mojang's own, and a Nebula
// account is the one whose cosmetics this service owns, so an unknown value is
// read as a Nebula account — never as a Microsoft one. A Microsoft account
// therefore has to say so; it is never assumed.
func AccountTypeOf(column string) string {
	if strings.EqualFold(strings.TrimSpace(column), AccountMicrosoft) {
		return AccountMicrosoft
	}
	return AccountNebula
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
