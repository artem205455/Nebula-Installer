package store

// The friends list, tested against a real MySQL: the migration, the statements
// and the two facts the list shows. The tests skip locally without
// SKINS_TEST_DSN and fail in CI without it, exactly like the store's others.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nebula-client/installer/skins/internal/id"
)

// namedAccount inserts one Nebula Account, which is the identity a friends list
// belongs to: a Microsoft account is found by its Minecraft name, not by this.
//
// The database outlives one run on the project's own runner, so the name
// carries a part of this run's own UUID: a name an earlier job left would be a
// duplicate key here rather than a fresh account.
func namedAccount(t *testing.T, database *DB, prefix string) User {
	t.Helper()
	uuid, err := id.NewUUID()
	if err != nil {
		t.Fatalf("id.NewUUID: %v", err)
	}
	nick := strings.ToLower(prefix + "-" + uuid.String()[:6])
	if len(nick) > 16 {
		nick = nick[:16]
	}
	user, err := database.CreateRegisteredAccount(context.Background(), uuid,
		id.OfflineUUID(nick), nick, "hash-"+nick)
	if err != nil {
		t.Fatalf("CreateRegisteredAccount(%q): %v", nick, err)
	}
	return user
}

// TestFriendsFollowAndMutual is §10: A following B is A's own row, and the
// friendship is mutual only when B wrote the other direction.
func TestFriendsFollowAndMutual(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	a := namedAccount(t, database, "follow-a")
	b := namedAccount(t, database, "follow-b")

	if _, err := database.Follow(ctx, a.ID, b.DisplayName); err != nil {
		t.Fatalf("Follow: %v", err)
	}
	list, err := database.Friends(ctx, a.ID)
	if err != nil {
		t.Fatalf("Friends: %v", err)
	}
	if len(list) != 1 || list[0].User.ID != b.ID || list[0].Mutual {
		t.Fatalf("the list is %+v, want one player and no mutual follow", list)
	}
	// B has followed nobody: A is not in B's list because A wrote a row.
	if theirs, err := database.Friends(ctx, b.ID); err != nil || len(theirs) != 0 {
		t.Fatalf("B's list is %+v, %v, want empty", theirs, err)
	}

	if _, err := database.Follow(ctx, b.ID, a.DisplayName); err != nil {
		t.Fatalf("Follow back: %v", err)
	}
	for _, pair := range []struct {
		owner int64
		other int64
	}{{a.ID, b.ID}, {b.ID, a.ID}} {
		list, err := database.Friends(ctx, pair.owner)
		if err != nil {
			t.Fatalf("Friends: %v", err)
		}
		if len(list) != 1 || list[0].User.ID != pair.other || !list[0].Mutual {
			t.Fatalf("the list is %+v, want one mutual friend", list)
		}
	}
}

// TestFriendsRepeatIsOneRow: a launcher that asks twice has not made two
// friends, because the pair is the table's key.
func TestFriendsRepeatIsOneRow(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	a := namedAccount(t, database, "twice-a")
	b := namedAccount(t, database, "twice-b")
	for i := 0; i < 2; i++ {
		if _, err := database.Follow(ctx, a.ID, b.DisplayName); err != nil {
			t.Fatalf("Follow %d: %v", i, err)
		}
	}
	var rows int
	if err := database.SQL().QueryRow(
		`SELECT COUNT(*) FROM friends WHERE user_id = ?`, a.ID).Scan(&rows); err != nil {
		t.Fatalf("count the rows: %v", err)
	}
	if rows != 1 {
		t.Fatalf("the table holds %d rows, want 1", rows)
	}
}

func TestFriendsRefuseTheOwnAccount(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	a := namedAccount(t, database, "self")
	if _, err := database.Follow(ctx, a.ID, a.DisplayName); !errors.Is(err, ErrOwnAccount) {
		t.Fatalf("Follow of the own account = %v, want ErrOwnAccount", err)
	}
}

func TestFriendsRefuseAnUnknownName(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	a := namedAccount(t, database, "alone")
	if _, err := database.Follow(ctx, a.ID, "nobody-here"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Follow of an unknown name = %v, want ErrNotFound", err)
	}
	if err := database.Unfollow(ctx, a.ID, "nobody-here"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Unfollow of an unknown name = %v, want ErrNotFound", err)
	}
}

// TestUnfollowRemovesOnlyTheCallersRow: one player cannot take themselves off
// another player's list, and a second removal is a refusal.
func TestUnfollowRemovesOnlyTheCallersRow(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	a := namedAccount(t, database, "unfollow-a")
	b := namedAccount(t, database, "unfollow-b")
	if _, err := database.Follow(ctx, a.ID, b.DisplayName); err != nil {
		t.Fatalf("Follow A to B: %v", err)
	}
	if _, err := database.Follow(ctx, b.ID, a.DisplayName); err != nil {
		t.Fatalf("Follow B to A: %v", err)
	}
	if err := database.Unfollow(ctx, a.ID, b.DisplayName); err != nil {
		t.Fatalf("Unfollow: %v", err)
	}
	if list, err := database.Friends(ctx, a.ID); err != nil || len(list) != 0 {
		t.Fatalf("A's list is %+v, %v, want empty", list, err)
	}
	theirs, err := database.Friends(ctx, b.ID)
	if err != nil || len(theirs) != 1 || theirs[0].User.ID != a.ID || theirs[0].Mutual {
		t.Fatalf("B's list is %+v, %v, want A and no mutual follow", theirs, err)
	}
	if err := database.Unfollow(ctx, a.ID, b.DisplayName); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the second Unfollow = %v, want ErrNotFound", err)
	}
}

// TestFriendsPresenceIsTheLiveSession is the only presence this service has:
// a player with a session that is neither expired nor revoked is online, and one
// whose session was ended is not.
func TestFriendsPresenceIsTheLiveSession(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	a := namedAccount(t, database, "presence-a")
	b := namedAccount(t, database, "presence-b")
	if _, err := database.Follow(ctx, a.ID, b.DisplayName); err != nil {
		t.Fatalf("Follow: %v", err)
	}
	online := func() bool {
		t.Helper()
		list, err := database.Friends(ctx, a.ID)
		if err != nil || len(list) != 1 {
			t.Fatalf("Friends = %+v, %v", list, err)
		}
		return list[0].Online
	}
	if online() {
		t.Fatal("a player with no session is online")
	}
	session, err := database.IssueSession(ctx, b.ID)
	if err != nil {
		t.Fatalf("IssueSession: %v", err)
	}
	if !online() {
		t.Fatal("a player with a live session is offline")
	}
	if err := database.Logout(ctx, session.Access); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if online() {
		t.Fatal("a player whose session was ended is online")
	}
}
