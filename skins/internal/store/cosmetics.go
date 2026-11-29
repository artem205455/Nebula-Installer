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
	"errors"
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
	// Version is the row's own timestamp: a client that holds the same value
	// needs no new image, and one that holds another fetches it.
	Version time.Time
}

// CosmeticsByNebula reads the cosmetics of these Nebula UUIDs. A UUID that is
// not linked is simply absent, which is the partial answer a tab list wants.
func (d *DB) CosmeticsByNebula(ctx context.Context, uuids []id.UUID) (map[id.UUID]Cosmetics, error) {
	out := make(map[id.UUID]Cosmetics, len(uuids))
	for _, uuid := range uuids {
		user, err := d.UserByNebulaUUID(ctx, uuid)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				continue
			}
			return nil, err
		}
		entry := Cosmetics{User: user, Version: user.UpdatedAt}

		skin, err := d.CurrentSkin(ctx, user.ID)
		if err == nil {
			entry.Skin = &skin
		} else if !errors.Is(err, ErrNotFound) {
			return nil, err
		}

		cape, err := d.CurrentCape(ctx, user.ID)
		if err == nil {
			entry.Cape = &cape
		} else if !errors.Is(err, ErrNotFound) {
			return nil, err
		}
		out[uuid] = entry
	}
	return out, nil
}
