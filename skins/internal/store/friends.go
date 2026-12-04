package store

// The friends list of a Nebula Account.
//
// One row of `friends` is one player following another, and a friendship is
// mutual when both directions exist: A adding B never puts A in B's list, which
// is what makes the list the caller's own rather than one anybody can write.
//
// Presence is not a socket. This service holds nothing open for a player who is
// not asking for anything, so "online" is read from the sessions it already
// records: a player whose access token is still live has a launcher signed in,
// and one whose tokens have all expired or been revoked does not. The window is
// the token's own life, and nothing here invents a heartbeat the clients do not
// send.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Refusals the handler maps to its own answers.
var (
	// ErrOwnAccount is a call that would add the caller to its own list.
	ErrOwnAccount = errors.New("store: that is your own account")
	// errMissingFriendNick is a follow without a name to follow.
	errMissingFriendNick = errors.New("store: a friend needs a name")
)

// Friend is one row of the caller's list.
type Friend struct {
	// User is the followed player: the identity the profile route answers.
	User User
	// Mutual is true when that player follows the caller back.
	Mutual bool
	// Online is true when that player holds a live access token.
	Online bool
	// FollowedAt is when the caller added the player.
	FollowedAt time.Time
}

// friendsQuery reads the caller's list with the two facts the list shows.
//
// The identity columns are §3's own list, `userColumns`, so a friend is the same
// row the profile route answers. The two EXISTS are the request's own: a mutual
// follow is the row the other player wrote, and a live session is an access
// token that is neither expired nor revoked.
const friendsQuery = `SELECT ` + userColumns + `, f.created_at,
	EXISTS (SELECT 1 FROM friends b WHERE b.user_id = f.friend_id AND b.friend_id = f.user_id),
	EXISTS (SELECT 1 FROM tokens t WHERE t.user_id = u.id AND t.kind = ?
	         AND t.revoked_at IS NULL AND t.expires_at > NOW())
	FROM friends f JOIN users u ON u.id = f.friend_id
	WHERE f.user_id = ?
	ORDER BY u.display_name`

// Friends reads every player the caller follows, with its two flags.
func (d *DB) Friends(ctx context.Context, userID int64) ([]Friend, error) {
	rows, err := d.db.QueryContext(ctx, friendsQuery, TokenAccess, userID)
	if err != nil {
		return nil, fmt.Errorf("store: read the friends list: %w", err)
	}
	defer rows.Close()

	friends := make([]Friend, 0, 8)
	for rows.Next() {
		var friend Friend
		// MySQL answers both facts as 0 or 1, so they are read as the numbers
		// the query returns and only then turned into what the list shows.
		var mutual int64
		var online int64
		if err := scanUser(rows, &friend.User, &friend.FollowedAt, &mutual, &online); err != nil {
			return nil, fmt.Errorf("store: read one friend: %w", err)
		}
		friend.Mutual = mutual != 0
		friend.Online = online != 0
		friends = append(friends, friend)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: read the friends list: %w", err)
	}
	return friends, nil
}

// Follow adds the Nebula Account that plays under one name to the caller's list.
//
// The name is resolved inside this package, so a name that is taken by a
// Microsoft account is not a Nebula Account and answers ErrNotFound rather than
// adding somebody else. Adding a player twice is the same row and not an error:
// a launcher that repeats a request has not sent two friends.
func (d *DB) Follow(ctx context.Context, userID int64, nick string) (User, error) {
	nick = strings.TrimSpace(nick)
	if nick == "" {
		return User{}, errMissingFriendNick
	}
	target, err := d.UserByNamed(ctx, nick)
	if err != nil {
		return User{}, err
	}
	if target.ID == userID {
		return User{}, ErrOwnAccount
	}
	if _, err := d.db.ExecContext(ctx,
		`INSERT IGNORE INTO friends (user_id, friend_id) VALUES (?, ?)`,
		userID, target.ID); err != nil {
		return User{}, fmt.Errorf("store: follow the player: %w", err)
	}
	return target, nil
}

// Unfollow removes one player from the caller's list by the name the list shows.
//
// Only the caller's own row is deleted: the other direction, if it exists, is
// the other player's to remove, so one player cannot take themselves off another
// player's list. A player who was not in the list is ErrNotFound.
func (d *DB) Unfollow(ctx context.Context, userID int64, nick string) error {
	nick = strings.TrimSpace(nick)
	if nick == "" {
		return errMissingFriendNick
	}
	result, err := d.db.ExecContext(ctx,
		`DELETE f FROM friends f JOIN users u ON u.id = f.friend_id
		 WHERE f.user_id = ? AND u.display_name = ? AND u.account_type IN (?, ?)`,
		userID, nick, AccountNebula, AccountGuest)
	if err != nil {
		return fmt.Errorf("store: remove the player from the list: %w", err)
	}
	if affected, err := result.RowsAffected(); err == nil && affected == 0 {
		return ErrNotFound
	}
	return nil
}
