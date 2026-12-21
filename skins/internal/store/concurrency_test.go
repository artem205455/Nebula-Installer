package store

// The skin writes under two callers at once: the row lock on users is what
// makes them atomic, and these tests prove it against a real MySQL — the same
// server the `skins` job starts.

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/nebula-client/installer/skins/internal/id"
)

// concurrencyStore is one migrated database for a concurrency test.
//
// It starts from an empty database, like every other store test: the database
// outlives one run on the project's own runner, and a row of an earlier test is
// not this test's.
func concurrencyStore(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	cfg := testConfig(t)
	database, err := Open(ctx, cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := Migrate(ctx, database); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := emptyTestData(ctx, database); err != nil {
		t.Fatalf("empty the database: %v", err)
	}
	return database
}

// concurrencyNames counts the accounts a run has created, so no two share a name.
var concurrencyNames int

// concurrencyAccount is one Nebula account with no Minecraft link.
//
// The name is this call's own: one account of a type holds a name, and a run
// that creates several accounts must not insert one row twice.
func concurrencyAccount(t *testing.T, database *DB) User {
	t.Helper()
	uuid, err := id.NewUUID()
	if err != nil {
		t.Fatalf("id.NewUUID: %v", err)
	}
	concurrencyNames++
	user, err := database.CreateNebulaAccount(context.Background(), uuid,
		fmt.Sprintf("Night%d", concurrencyNames))
	if err != nil {
		t.Fatalf("CreateNebulaAccount: %v", err)
	}
	return user
}

// concurrencyUpload is one validated skin, told apart by its digest.
func concurrencyUpload(seed byte) SkinUpload {
	var sum [32]byte
	sum[0] = seed
	sum[31] = 0x5A
	return SkinUpload{SHA256: sum, Bytes: 512, Width: 64, Height: 64, Model: "classic"}
}

// TestConcurrentSkinsKeepOneCurrent is the atomicity of the skin write: two
// uploads of one user arrive at once, both commit, and the database holds one
// current skin and one history row per committed upload — never a current
// pointer that names no row of that user.
func TestConcurrentSkinsKeepOneCurrent(t *testing.T) {
	ctx := context.Background()
	database := concurrencyStore(t)
	user := concurrencyAccount(t, database)

	first := concurrencyUpload(0x11)
	second := concurrencyUpload(0x22)
	results := make([]error, 2)
	var wait sync.WaitGroup
	for index, upload := range []SkinUpload{first, second} {
		wait.Add(1)
		go func(slot int, value SkinUpload) {
			defer wait.Done()
			_, _, err := database.SetCurrentSkin(ctx, user.ID, value)
			results[slot] = err
		}(index, upload)
	}
	wait.Wait()
	for _, err := range results {
		if err != nil {
			t.Fatalf("a concurrent upload failed: %v", err)
		}
	}

	current, err := database.CurrentSkin(ctx, user.ID)
	if err != nil {
		t.Fatalf("CurrentSkin: %v", err)
	}
	if current.SHA256 != first.SHA256 && current.SHA256 != second.SHA256 {
		t.Fatal("the current skin is neither upload")
	}
	if current.OwnerID != user.ID {
		t.Fatalf("the current skin belongs to %d, want %d", current.OwnerID, user.ID)
	}
	var history int
	if err := database.SQL().QueryRow(
		`SELECT COUNT(*) FROM skin_history WHERE user_id = ?`, user.ID).Scan(&history); err != nil {
		t.Fatalf("count the history: %v", err)
	}
	if history != 2 {
		t.Fatalf("the history holds %d rows, want 2", history)
	}
}

// TestConcurrentResetAndUploadKeepOneState: a reset and an upload of one user
// arrive at once, and whatever the order is the state is consistent — a
// current skin is a row that user owns, and a reset leaves none.
func TestConcurrentResetAndUploadKeepOneState(t *testing.T) {
	ctx := context.Background()
	database := concurrencyStore(t)
	user := concurrencyAccount(t, database)
	if _, _, err := database.SetCurrentSkin(ctx, user.ID, concurrencyUpload(0x31)); err != nil {
		t.Fatalf("the first upload: %v", err)
	}

	var wait sync.WaitGroup
	var uploadErr, resetErr error
	wait.Add(2)
	go func() {
		defer wait.Done()
		_, _, uploadErr = database.SetCurrentSkin(ctx, user.ID, concurrencyUpload(0x32))
	}()
	go func() {
		defer wait.Done()
		_, resetErr = database.DeleteCurrentSkin(ctx, user.ID)
	}()
	wait.Wait()
	if uploadErr != nil {
		t.Fatalf("the concurrent upload: %v", uploadErr)
	}
	if resetErr != nil {
		t.Fatalf("the concurrent reset: %v", resetErr)
	}

	var current int64
	if err := database.SQL().QueryRow(
		`SELECT COALESCE(current_skin_id, 0) FROM users WHERE id = ?`, user.ID).Scan(&current); err != nil {
		t.Fatalf("read the current skin: %v", err)
	}
	if current != 0 {
		var owned int
		if err := database.SQL().QueryRow(
			`SELECT COUNT(*) FROM skins WHERE id = ? AND owner_id = ?`, current, user.ID).Scan(&owned); err != nil {
			t.Fatalf("read the current skin's row: %v", err)
		}
		if owned != 1 {
			t.Fatalf("the current skin %d is not a row of %d", current, user.ID)
		}
	}
	var dangling int
	if err := database.SQL().QueryRow(
		`SELECT COUNT(*) FROM skin_history WHERE user_id = ?
		  AND skin_id NOT IN (SELECT id FROM skins)`, user.ID).Scan(&dangling); err != nil {
		t.Fatalf("count the history: %v", err)
	}
	if dangling != 0 {
		t.Fatalf("%d history rows name no skin", dangling)
	}
}

// TestTwoUsersKeepTheirOwnSkins is the isolation at the store: every write
// names its owner, so two accounts writing at once keep their own rows and
// their own current skin.
func TestTwoUsersKeepTheirOwnSkins(t *testing.T) {
	ctx := context.Background()
	database := concurrencyStore(t)
	first := concurrencyAccount(t, database)
	second := concurrencyAccount(t, database)

	var wait sync.WaitGroup
	var firstErr, secondErr error
	wait.Add(2)
	go func() {
		defer wait.Done()
		_, _, firstErr = database.SetCurrentSkin(ctx, first.ID, concurrencyUpload(0x41))
	}()
	go func() {
		defer wait.Done()
		_, _, secondErr = database.SetCurrentSkin(ctx, second.ID, concurrencyUpload(0x42))
	}()
	wait.Wait()
	if firstErr != nil || secondErr != nil {
		t.Fatalf("the uploads: %v, %v", firstErr, secondErr)
	}

	one, err := database.CurrentSkin(ctx, first.ID)
	if err != nil {
		t.Fatalf("the first account's skin: %v", err)
	}
	two, err := database.CurrentSkin(ctx, second.ID)
	if err != nil {
		t.Fatalf("the second account's skin: %v", err)
	}
	if one.OwnerID != first.ID || two.OwnerID != second.ID {
		t.Fatalf("the skins belong to %d and %d, want %d and %d",
			one.OwnerID, two.OwnerID, first.ID, second.ID)
	}
	if one.SHA256 == two.SHA256 {
		t.Fatal("the two accounts share one skin")
	}
}
