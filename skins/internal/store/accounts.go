package store

// The second identity of docs/CONTRACT-SKINS.md §2.1.
//
// identity.go already holds AccountMicrosoft and AccountGuest: a Microsoft
// account that owns the game, and the name an earlier release used for an
// account without Minecraft. A Nebula Account is the second identity proper, and
// AccountGuest is read as one.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/nebula-client/installer/skins/internal/id"
)

// errMissingAccount is a registration without the two values it needs.
var errMissingAccount = errors.New("store: a Nebula Account needs a name and a password hash")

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


// CreateRegisteredAccount records one Nebula Account a player registered in the
// launcher: the name it chose, the PBKDF2 hash of its password, and the
// offline-mode Minecraft identity a cracked launch runs under.
//
// The name is unique among Nebula Accounts, never across the identities: a
// Microsoft account may play under the same name, which is another player with
// another source of cosmetics. A name already taken by a Nebula Account is
// ErrAlreadyExists, which the launcher shows as "that name is taken".
func (d *DB) CreateRegisteredAccount(ctx context.Context, uuid id.UUID, minecraft id.UUID, nick, passwordHash string) (User, error) {
	nick = strings.TrimSpace(nick)
	if nick == "" || passwordHash == "" {
		return User{}, errMissingAccount
	}
	if _, err := d.db.ExecContext(ctx,
		`INSERT INTO users (nebula_uuid, minecraft_uuid, display_name, account_type, password_hash)
		 VALUES (?, ?, ?, ?, ?)`,
		uuid[:], minecraft[:], nick, AccountNebula, passwordHash); err != nil {
		if isDuplicate(err, "uq_users_name_type") || isDuplicate(err, "uq_users_nebula") ||
			isDuplicate(err, "uq_users_minecraft") {
			return User{}, ErrAlreadyExists
		}
		return User{}, fmt.Errorf("store: record the Nebula account: %w", err)
	}
	return d.UserByNebulaUUID(ctx, uuid)
}

// UserByNamed reads the Nebula Account that plays under one name. The earlier
// release's 'guest' rows are the same identity, so both values are read.
func (d *DB) UserByNamed(ctx context.Context, nick string) (User, error) {
	row := d.db.QueryRowContext(ctx,
		"SELECT "+userColumns+" FROM users u WHERE u.display_name = ? AND u.account_type IN (?, ?)",
		strings.TrimSpace(nick), AccountNebula, AccountGuest)
	var user User
	if err := scanUser(row, &user); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrNotFound
		}
		return User{}, fmt.Errorf("store: read the Nebula account by its name: %w", err)
	}
	return user, nil
}

// PasswordHash reads the PBKDF2 value of one account. An account without one —
// a Microsoft account, which has no password here — answers ErrNotFound.
func (d *DB) PasswordHash(ctx context.Context, userID int64) (string, error) {
	var hash sql.NullString
	if err := d.db.QueryRowContext(ctx,
		"SELECT password_hash FROM users WHERE id = ?", userID).Scan(&hash); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("store: read the password hash: %w", err)
	}
	value := strings.TrimSpace(hash.String)
	if !hash.Valid || value == "" {
		return "", ErrNotFound
	}
	return value, nil
}

// SetOfficialCosmetics records the Mojang skin and cape of a Microsoft account,
// which its owner's launcher read from the official profile.
//
// It is the only way this service learns them, and a Nebula Account has none:
// the catalog is that account's cosmetics, and the two identities never share a
// row. An empty value clears one, which is what a profile without a cape is.
func (d *DB) SetOfficialCosmetics(ctx context.Context, userID int64, skin, cape string) error {
	result, err := d.db.ExecContext(ctx,
		`UPDATE users SET official_skin = ?, official_cape = ?
		 WHERE id = ? AND account_type = ?`,
		nullText(skin), nullText(cape), userID, AccountMicrosoft)
	if err != nil {
		return fmt.Errorf("store: record the official cosmetics: %w", err)
	}
	if affected, err := result.RowsAffected(); err == nil && affected == 0 {
		// A row that is not a Microsoft account is not one whose official
		// cosmetics this service holds, so nothing is invented for it.
		return ErrNotFound
	}
	return nil
}

// nullText is an address as the column takes it: an empty value is NULL.
func nullText(value string) any {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return value
}
