package store

// What the game asks for: several players' cosmetics in one answer.
//
// A Nebula UUID is the identity here, exactly as it is everywhere else: a
// Minecraft UUID is a link that only exists for a Microsoft account, a display
// name is never a key, and two accounts with one name are two accounts.
//
// The reads are the ones this package already owns — UserByNebulaUUID,
// CurrentSkin, CurrentCape — one player at a time. A batch is bounded by the
// contract's 64 UUIDs and by its own rate limit, so the number of indexed reads
// is bounded too, and no image is ever read here: the answer names a digest and
// an address, and the game fetches the file.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nebula-client/installer/skins/internal/id"
)

// Cosmetics is what one player's row carries for the game.
type Cosmetics struct {
	// User is the identity and the type of the account.
	User User
	// Skin is the skin that is shown now, or nil.
	Skin *Skin
	// Cape is the cape that is shown now, or nil.
	Cape *Cape
	// OfficialSkin and OfficialCape are the Mojang addresses a Microsoft
	// account showed when its owner signed in, or an empty string.
	OfficialSkin string
	OfficialCape string
	// Version is the row's own timestamp: a client that holds the same value
	// needs no new image, and one that holds another fetches it.
	Version time.Time
}

// ErrAmbiguousNick is one Minecraft name two accounts hold.
//
// It is a refusal and not a choice: a name can be released and taken again, so
// a table can hold two rows with it, and answering one of them would show one
// player the cosmetics of another. The caller answers a 409 and names neither.
var ErrAmbiguousNick = errors.New("store: more than one account holds that Minecraft name")

// CosmeticsByNick reads the cosmetics of the account that plays under one
// Minecraft display name.
//
// A Minecraft name belongs to a Microsoft account: the name of a linked row is
// the one the game sent, and a Nebula account created by the panel has a Nebula
// name, never a Minecraft one. Only a 'microsoft' row is therefore a match, and
// a Nebula row with the same word is not the profile the game asked about.
//
// The comparison is the column's own, which is the database's collation, and
// the name is compared as a value: nothing a caller sends is joined into the
// statement. Two rows with the name are ErrAmbiguousNick, which is what keeps
// a caller from guessing which player it is.
func (d *DB) CosmeticsByNick(ctx context.Context, nick string) (Cosmetics, error) {
	rows, err := d.db.QueryContext(ctx,
		"SELECT "+userColumns+" FROM users u WHERE u.display_name = ? AND u.account_type = ? LIMIT 2",
		strings.TrimSpace(nick), AccountMicrosoft)
	if err != nil {
		return Cosmetics{}, fmt.Errorf("store: read the user by its Minecraft name: %w", err)
	}
	defer rows.Close()

	found := make([]User, 0, 2)
	for rows.Next() {
		var user User
		if err := scanUser(rows, &user); err != nil {
			return Cosmetics{}, fmt.Errorf("store: read the user by its Minecraft name: %w", err)
		}
		found = append(found, user)
	}
	if err := rows.Err(); err != nil {
		return Cosmetics{}, fmt.Errorf("store: read the user by its Minecraft name: %w", err)
	}
	switch len(found) {
	case 0:
		return Cosmetics{}, ErrNotFound
	case 1:
	default:
		return Cosmetics{}, ErrAmbiguousNick
	}

	user := found[0]
	return d.cosmeticsFor(ctx, user)
}

// CosmeticsByNamedNick reads the cosmetics of the Nebula Account that plays
// under one name, and the two accounts that hold it are ErrAmbiguousNick: a
// name is not an identity, and the caller asks with the type it knows.
func (d *DB) CosmeticsByNamedNick(ctx context.Context, nick string) (Cosmetics, error) {
	rows, err := d.db.QueryContext(ctx,
		"SELECT "+userColumns+" FROM users u WHERE u.display_name = ? AND u.account_type IN (?, ?) LIMIT 2",
		strings.TrimSpace(nick), AccountNebula, AccountGuest)
	if err != nil {
		return Cosmetics{}, fmt.Errorf("store: read the Nebula account by its name: %w", err)
	}
	defer rows.Close()

	found := make([]User, 0, 2)
	for rows.Next() {
		var user User
		if err := scanUser(rows, &user); err != nil {
			return Cosmetics{}, fmt.Errorf("store: read the Nebula account by its name: %w", err)
		}
		found = append(found, user)
	}
	if err := rows.Err(); err != nil {
		return Cosmetics{}, fmt.Errorf("store: read the Nebula account by its name: %w", err)
	}
	switch len(found) {
	case 0:
		return Cosmetics{}, ErrNotFound
	case 1:
	default:
		return Cosmetics{}, ErrAmbiguousNick
	}
	return d.cosmeticsFor(ctx, found[0])
}

// CosmeticsByNebulaUUID reads the cosmetics of one Nebula UUID, of whichever
// identity it is: the row's own type says whether they are this catalog's or
// the official ones its owner's launcher recorded.
func (d *DB) CosmeticsByNebulaUUID(ctx context.Context, uuid id.UUID) (Cosmetics, error) {
	user, err := d.UserByNebulaUUID(ctx, uuid)
	if err != nil {
		return Cosmetics{}, err
	}
	return d.cosmeticsFor(ctx, user)
}

// cosmeticsFor reads what one identity shows.
//
// A Microsoft account's cosmetics are Mojang's own: the addresses the row
// recorded, and never this catalog's, so a Nebula Account with the same name is
// not drawn for it. The opposite is true as well: a Nebula Account shows the
// catalog, and its row has no official address.
func (d *DB) cosmeticsFor(ctx context.Context, user User) (Cosmetics, error) {
	entry := Cosmetics{User: user, Version: user.UpdatedAt}

	skin, err := d.CurrentSkin(ctx, user.ID)
	if err == nil {
		entry.Skin = &skin
	} else if !errors.Is(err, ErrNotFound) {
		return Cosmetics{}, err
	}

	cape, err := d.CurrentCape(ctx, user.ID)
	if err == nil {
		entry.Cape = &cape
	} else if !errors.Is(err, ErrNotFound) {
		return Cosmetics{}, err
	}

	if AccountTypeOf(user.AccountType) == AccountMicrosoft {
		officialSkin, officialCape, err := d.officialCosmetics(ctx, user.ID)
		if err != nil {
			return Cosmetics{}, err
		}
		entry.OfficialSkin = officialSkin
		entry.OfficialCape = officialCape
		// The catalog is not this account's, and a row with one is a bug
		// rather than a skin: nothing of it is answered.
		entry.Skin = nil
		entry.Cape = nil
	}
	return entry, nil
}

// officialCosmetics reads the two addresses a Microsoft account recorded.
func (d *DB) officialCosmetics(ctx context.Context, userID int64) (string, string, error) {
	var skin, cape sql.NullString
	if err := d.db.QueryRowContext(ctx,
		"SELECT official_skin, official_cape FROM users WHERE id = ?", userID).
		Scan(&skin, &cape); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", ErrNotFound
		}
		return "", "", fmt.Errorf("store: read the official cosmetics: %w", err)
	}
	return strings.TrimSpace(skin.String), strings.TrimSpace(cape.String), nil
}

// CosmeticsByNebula reads the cosmetics of these Nebula UUIDs. A UUID that is
// not linked is simply absent, which is the partial answer a tab list wants.
func (d *DB) CosmeticsByNebula(ctx context.Context, uuids []id.UUID) (map[id.UUID]Cosmetics, error) {
	out := make(map[id.UUID]Cosmetics, len(uuids))
	for _, uuid := range uuids {
		entry, err := d.CosmeticsByNebulaUUID(ctx, uuid)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				continue
			}
			return nil, err
		}
		out[uuid] = entry
	}
	return out, nil
}
