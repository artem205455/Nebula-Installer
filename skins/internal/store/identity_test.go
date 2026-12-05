package store

// The integration tests of the store: a real MySQL, the real migrations and
// the real statements. They skip when no DSN is set locally, and SKINS_REQUIRE_DB
// makes them fail instead, which is what CI sets.

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/nebula-client/installer/skins/internal/id"
)

// newTestDB opens the test database and applies the migrations.
func newTestDB(t *testing.T) *DB {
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

// testNames counts the accounts a run has created, so no two share a name.
var testNames int

// newTestUser inserts one user and answers it.
//
// The name is this call's own: the service keeps one account of a type per
// name, and a test that creates two accounts must not insert one row twice.
func newTestUser(t *testing.T, database *DB, minecraft *id.UUID) User {
	t.Helper()
	nebula, err := id.NewUUID()
	if err != nil {
		t.Fatalf("NewUUID: %v", err)
	}
	testNames++
	user, err := database.CreateUser(context.Background(), User{
		NebulaUUID:  nebula,
		DisplayName: fmt.Sprintf("player-%d", testNames),
		AccountType: AccountMicrosoft,
		Minecraft:   minecraft,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	return user
}

// randomMinecraft is one Minecraft UUID for a test.
func randomMinecraft(t *testing.T) *id.UUID {
	t.Helper()
	uuid, err := id.NewUUID()
	if err != nil {
		t.Fatalf("NewUUID: %v", err)
	}
	return &uuid
}

func TestCreateAndFindUsers(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	minecraft := randomMinecraft(t)
	user := newTestUser(t, database, minecraft)

	found, err := database.UserByNebulaUUID(ctx, user.NebulaUUID)
	if err != nil {
		t.Fatalf("UserByNebulaUUID: %v", err)
	}
 audit/code-fixes
	// The row that is read back is the row that was written: the name is the
	// one newTestUser minted for this run, which the shared database needs
	// unique inside one type.
	if found.ID != user.ID || found.DisplayName != user.DisplayName ||
		found.AccountType != AccountMicrosoft {

	if found.ID != user.ID || found.DisplayName != user.DisplayName || found.AccountType != AccountMicrosoft {
 main
		t.Fatalf("unexpected user: %+v", found)
	}
	if found.Minecraft == nil || *found.Minecraft != *minecraft {
		t.Fatalf("the link was not read back: %+v", found.Minecraft)
	}

	linked, err := database.UserByMinecraftUUID(ctx, *minecraft)
	if err != nil {
		t.Fatalf("UserByMinecraftUUID: %v", err)
	}
	if linked.ID != user.ID {
		t.Fatalf("the Minecraft link found user %d, want %d", linked.ID, user.ID)
	}

	// A second user cannot claim the same Minecraft UUID: the database says
	// so, and the error carries the user that holds it.
	nebula, err := id.NewUUID()
	if err != nil {
		t.Fatalf("NewUUID: %v", err)
	}
	_, err = database.CreateUser(ctx, User{
		NebulaUUID: nebula, DisplayName: "other", AccountType: AccountMicrosoft, Minecraft: minecraft,
	})
	var linked2 *ErrAlreadyLinked
	if !errors.As(err, &linked2) {
		t.Fatalf("CreateUser = %v, want ErrAlreadyLinked", err)
	}
	if linked2.User.NebulaUUID != user.NebulaUUID {
		t.Fatalf("the conflict names %s, want %s", linked2.User.NebulaUUID.String(), user.NebulaUUID.String())
	}

	// A guest has no Minecraft UUID, which is what the nullable column is for.
	guest := newTestUser(t, database, nil)
	if guest.Minecraft != nil {
		t.Fatalf("a guest has a Minecraft UUID: %+v", guest.Minecraft)
	}
	if _, err := database.CreateUser(ctx, User{
		NebulaUUID: guest.NebulaUUID, DisplayName: "again", AccountType: AccountGuest,
	}); err == nil {
		t.Fatal("a Nebula UUID that is already used must be refused")
	}
}

func TestUpdateDisplayName(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	user := newTestUser(t, database, randomMinecraft(t))

	if err := database.UpdateDisplayName(ctx, user.ID, "Renamed"); err != nil {
		t.Fatalf("UpdateDisplayName: %v", err)
	}
	found, err := database.UserByID(ctx, user.ID)
	if err != nil {
		t.Fatalf("UserByID: %v", err)
	}
	if found.DisplayName != "Renamed" {
		t.Fatalf("DisplayName = %q, want Renamed", found.DisplayName)
	}
	// The same value is no change, and no failure.
	if err := database.UpdateDisplayName(ctx, user.ID, "Renamed"); err != nil {
		t.Fatalf("the second UpdateDisplayName: %v", err)
	}
	if err := database.UpdateDisplayName(ctx, user.ID, "  "); err == nil {
		t.Fatal("an empty name must be refused")
	}
	if err := database.UpdateDisplayName(ctx, user.ID+1_000_000, "Nobody"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateDisplayName on a missing user = %v, want ErrNotFound", err)
	}
}

// newAttempt creates one linking attempt with the store, and answers its state
// and its code.
func newAttempt(t *testing.T, database *DB, minecraft id.UUID, lifetime time.Duration) (string, string) {
	t.Helper()
	state, err := id.NewState()
	if err != nil {
		t.Fatalf("NewState: %v", err)
	}
	code, err := id.NewCode()
	if err != nil {
		t.Fatalf("NewCode: %v", err)
	}
	if err := database.CreateLinkCode(context.Background(), LinkCode{
		StateHash:   id.Hash(state),
		CodeHash:    id.Hash(code),
		Minecraft:   minecraft,
		DisplayName: "Notch",
		ReturnURL:   "http://127.0.0.1:51234/nebula",
		ExpiresAt:   time.Now().UTC().Add(lifetime),
	}); err != nil {
		t.Fatalf("CreateLinkCode: %v", err)
	}
	return state, code
}

// TestLinkCodeLifecycle is the whole of §6.2 and §6.3 in one test: one attempt
// becomes one user, one pair, and nothing twice.
func TestLinkCodeLifecycle(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	minecraft, err := id.NewUUID()
	if err != nil {
		t.Fatalf("NewUUID: %v", err)
	}
	state, code := newAttempt(t, database, minecraft, LinkLifetime)

	attempt, err := database.LinkCodeByState(ctx, id.Hash(state))
	if err != nil {
		t.Fatalf("LinkCodeByState: %v", err)
	}
	if attempt.Minecraft != minecraft || attempt.DisplayName != "Notch" {
		t.Fatalf("unexpected attempt: %+v", attempt)
	}
	if attempt.ConfirmedBy.Valid || attempt.ConsumedAt.Valid {
		t.Fatal("a new attempt is confirmed or consumed")
	}
	if _, err := database.LinkCodeByCode(ctx, id.Hash(code)); err != nil {
		t.Fatalf("LinkCodeByCode: %v", err)
	}

	// The poll before the site's confirmation says "pending" and issues
	// nothing.
	if _, err := database.ClaimLink(ctx, id.Hash(state)); !errors.Is(err, ErrPending) {
		t.Fatalf("ClaimLink before the confirmation = %v, want ErrPending", err)
	}

	// The site proves another Minecraft account: nothing is created.
	other, err := id.NewUUID()
	if err != nil {
		t.Fatalf("NewUUID: %v", err)
	}
	if _, err := database.LinkConfirm(ctx, id.Hash(code), other, "Notch"); !errors.Is(err, ErrMismatch) {
		t.Fatalf("LinkConfirm with another account = %v, want ErrMismatch", err)
	}

	user, err := database.LinkConfirm(ctx, id.Hash(code), minecraft, "Notch")
	if err != nil {
		t.Fatalf("LinkConfirm: %v", err)
	}
	if user.AccountType != AccountMicrosoft || user.Minecraft == nil || *user.Minecraft != minecraft {
		t.Fatalf("unexpected user: %+v", user)
	}
	if user.NebulaUUID == minecraft {
		t.Fatal("the Nebula UUID is the Minecraft UUID")
	}

	// A second confirmation is refused with the link, and makes no second
	// user.
	var linked *ErrAlreadyLinked
	if _, err := database.LinkConfirm(ctx, id.Hash(code), minecraft, "Notch"); !errors.As(err, &linked) {
		t.Fatalf("the second LinkConfirm = %v, want ErrAlreadyLinked", err)
	}
	if linked.User.NebulaUUID != user.NebulaUUID {
		t.Fatalf("the second confirmation names %s, want %s",
			linked.User.NebulaUUID.String(), user.NebulaUUID.String())
	}

	session, err := database.ClaimLink(ctx, id.Hash(state))
	if err != nil {
		t.Fatalf("ClaimLink: %v", err)
	}
	if session.User.ID != user.ID || session.Access == "" || session.Refresh == "" {
		t.Fatalf("unexpected session: %+v", session)
	}
	if _, err := database.Authenticate(ctx, session.Access); err != nil {
		t.Fatalf("Authenticate: %v", err)
	}

	// The pair is returned once: the state is consumed.
	if _, err := database.ClaimLink(ctx, id.Hash(state)); !errors.Is(err, ErrConsumed) {
		t.Fatalf("the second ClaimLink = %v, want ErrConsumed", err)
	}

	// The Minecraft UUID that was just linked refuses a new attempt, with the
	// link a reinstall needs.
	nebula, err := id.NewUUID()
	if err != nil {
		t.Fatalf("NewUUID: %v", err)
	}
	_, err = database.CreateUser(ctx, User{
		NebulaUUID: nebula, DisplayName: "Notch", AccountType: AccountMicrosoft, Minecraft: &minecraft,
	})
	if !errors.As(err, &linked) || linked.User.NebulaUUID != user.NebulaUUID {
		t.Fatalf("a second link = %v, want ErrAlreadyLinked with %s", err, user.NebulaUUID.String())
	}
}

func TestLinkCodeExpires(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	minecraft, err := id.NewUUID()
	if err != nil {
		t.Fatalf("NewUUID: %v", err)
	}
	// An attempt created in the past is one the database refuses: the
	// expiry is decided by SQL, not by the clock of this process.
	state, code := newAttempt(t, database, minecraft, -time.Minute)

	if _, err := database.LinkConfirm(ctx, id.Hash(code), minecraft, "Notch"); !errors.Is(err, ErrExpired) {
		t.Fatalf("LinkConfirm on an expired attempt = %v, want ErrExpired", err)
	}
	if _, err := database.ClaimLink(ctx, id.Hash(state)); !errors.Is(err, ErrExpired) {
		t.Fatalf("ClaimLink on an expired attempt = %v, want ErrExpired", err)
	}
}

func TestLinkCodeUnknown(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	minecraft, err := id.NewUUID()
	if err != nil {
		t.Fatalf("NewUUID: %v", err)
	}
	unknownState := id.Hash("a state that was never made")
	unknownCode := id.Hash("NBL-AAAA-AAAA")

	if _, err := database.LinkCodeByState(ctx, unknownState); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LinkCodeByState = %v, want ErrNotFound", err)
	}
	if _, err := database.LinkCodeByCode(ctx, unknownCode); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LinkCodeByCode = %v, want ErrNotFound", err)
	}
	if _, err := database.LinkConfirm(ctx, unknownCode, minecraft, "Notch"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LinkConfirm = %v, want ErrNotFound", err)
	}
	if _, err := database.ClaimLink(ctx, unknownState); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ClaimLink = %v, want ErrNotFound", err)
	}
}

// TestConcurrentConfirmMakesOneUser is the race of §6.3: two sites confirming
// one attempt at once make one user, and the loser is told which.
func TestConcurrentConfirmMakesOneUser(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	minecraft, err := id.NewUUID()
	if err != nil {
		t.Fatalf("NewUUID: %v", err)
	}
	_, code := newAttempt(t, database, minecraft, LinkLifetime)

	var wait sync.WaitGroup
	var mu sync.Mutex
	created := 0
	refused := 0
	for i := 0; i < 4; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, err := database.LinkConfirm(ctx, id.Hash(code), minecraft, "Notch")
			mu.Lock()
			defer mu.Unlock()
			var linked *ErrAlreadyLinked
			switch {
			case err == nil:
				created++
			case errors.As(err, &linked):
				refused++
			default:
				t.Errorf("LinkConfirm = %v", err)
			}
		}()
	}
	wait.Wait()
	if created != 1 {
		t.Fatalf("%d confirmations made a user, want exactly 1", created)
	}
	if refused != 3 {
		t.Fatalf("%d confirmations were refused, want 3", refused)
	}

	var users int
	if err := database.SQL().QueryRow(
		`SELECT COUNT(*) FROM users WHERE minecraft_uuid = ?`, minecraft[:]).Scan(&users); err != nil {
		t.Fatalf("count the users: %v", err)
	}
	if users != 1 {
		t.Fatalf("the database holds %d users for the account, want 1", users)
	}
}

func TestAuthenticateRefusesWhatIsNotAnAccessToken(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	user := newTestUser(t, database, randomMinecraft(t))
	session, err := database.IssueSession(ctx, user.ID)
	if err != nil {
		t.Fatalf("IssueSession: %v", err)
	}

	auth, err := database.Authenticate(ctx, session.Access)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if auth.User.ID != user.ID || auth.TokenID == 0 {
		t.Fatalf("unexpected auth: %+v", auth)
	}
	if auth.ExpiresAt.IsZero() {
		t.Fatal("the access token has no expiry")
	}

	// A refresh token, an unknown value and an empty one are one refusal.
	refusals := []struct {
		name string
		raw  string
	}{
		{"a refresh token", session.Refresh},
		{"an unknown token", "nb_at_this-was-never-issued"},
		{"an empty token", ""},
	}
	for _, refusal := range refusals {
		if _, err := database.Authenticate(ctx, refusal.raw); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("Authenticate with %s = %v, want ErrUnauthorized", refusal.name, err)
		}
	}

	// An expired access token is refused by the database, not by this code.
	if _, err := database.SQL().Exec(
		`UPDATE tokens SET expires_at = NOW() - INTERVAL 1 MINUTE WHERE token_hash = ?`,
		id.Hash(session.Access)); err != nil {
		t.Fatalf("expire the token: %v", err)
	}
	if _, err := database.Authenticate(ctx, session.Access); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("Authenticate on an expired token = %v, want ErrUnauthorized", err)
	}
}

// TestRefreshRotatesAndDetectsReuse is §7: the old refresh token stops
// working, and using it again revokes the family.
func TestRefreshRotatesAndDetectsReuse(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	user := newTestUser(t, database, randomMinecraft(t))
	first, err := database.IssueSession(ctx, user.ID)
	if err != nil {
		t.Fatalf("IssueSession: %v", err)
	}

	second, err := database.Refresh(ctx, first.Refresh)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if second.Access == first.Access || second.Refresh == first.Refresh {
		t.Fatal("the rotation returned the same tokens")
	}
	if second.Family != first.Family {
		t.Fatal("the rotation made a new family")
	}
	if _, err := database.Authenticate(ctx, second.Access); err != nil {
		t.Fatalf("the rotated access token is refused: %v", err)
	}

	// The old refresh token is revoked by the rotation: using it is reuse,
	// and the whole family goes with it.
	if _, err := database.Refresh(ctx, first.Refresh); !errors.Is(err, ErrRefreshReused) {
		t.Fatalf("the reused refresh token = %v, want ErrRefreshReused", err)
	}
	if _, err := database.Authenticate(ctx, second.Access); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("after the reuse, the access token still works: %v", err)
	}
	if _, err := database.Refresh(ctx, second.Refresh); !errors.Is(err, ErrRefreshReused) {
		t.Fatalf("after the reuse, the new refresh token = %v, want ErrRefreshReused", err)
	}

	// The other family of the same user is untouched: one login's reuse does
	// not sign the user out everywhere.
	third, err := database.IssueSession(ctx, user.ID)
	if err != nil {
		t.Fatalf("IssueSession: %v", err)
	}
	if _, err := database.Authenticate(ctx, third.Access); err != nil {
		t.Fatalf("the second login was revoked: %v", err)
	}
}

func TestRefreshRefusesUnknownAndExpired(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	user := newTestUser(t, database, randomMinecraft(t))
	session, err := database.IssueSession(ctx, user.ID)
	if err != nil {
		t.Fatalf("IssueSession: %v", err)
	}

	if _, err := database.Refresh(ctx, "nb_rt_this-was-never-issued"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("an unknown refresh token = %v, want ErrUnauthorized", err)
	}
	if _, err := database.Refresh(ctx, session.Access); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("an access token as a refresh token = %v, want ErrUnauthorized", err)
	}
	if _, err := database.SQL().Exec(
		`UPDATE tokens SET expires_at = NOW() - INTERVAL 1 MINUTE WHERE token_hash = ?`,
		id.Hash(session.Refresh)); err != nil {
		t.Fatalf("expire the refresh token: %v", err)
	}
	if _, err := database.Refresh(ctx, session.Refresh); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("an expired refresh token = %v, want ErrUnauthorized", err)
	}
}

// TestConcurrentRefreshKeepsOneToken is the race of §7: two rotations of one
// refresh token cannot both succeed, and the loser's attempt revokes the
// family.
func TestConcurrentRefreshKeepsOneToken(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	user := newTestUser(t, database, randomMinecraft(t))
	session, err := database.IssueSession(ctx, user.ID)
	if err != nil {
		t.Fatalf("IssueSession: %v", err)
	}

	var wait sync.WaitGroup
	var mu sync.Mutex
	succeeded := 0
	var winner Session
	for i := 0; i < 4; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			rotated, err := database.Refresh(ctx, session.Refresh)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				succeeded++
				winner = rotated
			case errors.Is(err, ErrRefreshReused), errors.Is(err, ErrUnauthorized):
			default:
				t.Errorf("Refresh = %v", err)
			}
		}()
	}
	wait.Wait()
	if succeeded != 1 {
		t.Fatalf("%d rotations succeeded, want exactly 1", succeeded)
	}
	// The loser saw a revoked token, so the family is revoked, and the
	// winner's pair is dead with it.
	if _, err := database.Authenticate(ctx, winner.Access); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("the family of a concurrent rotation is still live: %v", err)
	}
}

func TestLogoutRevokesTheFamily(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	user := newTestUser(t, database, randomMinecraft(t))
	session, err := database.IssueSession(ctx, user.ID)
	if err != nil {
		t.Fatalf("IssueSession: %v", err)
	}

	if err := database.Logout(ctx, session.Access); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, err := database.Authenticate(ctx, session.Access); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("the access token survives the logout: %v", err)
	}
	if _, err := database.Refresh(ctx, session.Refresh); !errors.Is(err, ErrRefreshReused) {
		t.Fatalf("the refresh token of the family survives the logout: %v", err)
	}
	// A logout of a token that is already revoked is a refusal, not a second
	// success.
	if err := database.Logout(ctx, session.Access); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("the second Logout = %v, want ErrUnauthorized", err)
	}
	// A refresh token is not an access token, and cannot log a session out.
	other, err := database.IssueSession(ctx, user.ID)
	if err != nil {
		t.Fatalf("IssueSession: %v", err)
	}
	if err := database.Logout(ctx, other.Refresh); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("Logout with a refresh token = %v, want ErrUnauthorized", err)
	}
}

func TestPruneDropsLongExpiredAttempts(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	minecraft, err := id.NewUUID()
	if err != nil {
		t.Fatalf("NewUUID: %v", err)
	}
	// The prune keeps an attempt for a day after it expired, so the one it
	// has to drop is two days old, and the one it has to keep expired a
	// minute ago.
	stale, _ := newAttempt(t, database, minecraft, -48*time.Hour)
	recent, _ := newAttempt(t, database, *randomMinecraft(t), -time.Minute)

	if err := database.Prune(ctx); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	// The dropped row is gone, so the poll says "never existed".
	if _, err := database.LinkCodeByState(ctx, id.Hash(stale)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LinkCodeByState of the pruned attempt = %v, want ErrNotFound", err)
	}
	// The recent one is kept, so a launcher that polls late is told the
	// attempt is over.
	if _, err := database.LinkCodeByState(ctx, id.Hash(recent)); err != nil {
		t.Fatalf("the recently expired attempt was pruned: %v", err)
	}
}

// uploadOf is one distinct validated skin of a test.
func uploadOf(t *testing.T, seed string, model string) SkinUpload {
	t.Helper()
	data := []byte("skin " + seed)
	digest := sha256.Sum256(data)
	return SkinUpload{SHA256: digest, Bytes: len(data), Width: 64, Height: 64, Model: model}
}

func TestSetCurrentSkinDedupesAndChangesOnce(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	user := newTestUser(t, database, randomMinecraft(t))

	first, changed, err := database.SetCurrentSkin(ctx, user.ID, uploadOf(t, "one", "classic"))
	if err != nil {
		t.Fatalf("SetCurrentSkin: %v", err)
	}
	if !changed || first.Model != "classic" {
		t.Fatalf("unexpected skin: %+v, changed = %v", first, changed)
	}

	// The same bytes are one row, and no change.
	again, changed, err := database.SetCurrentSkin(ctx, user.ID, uploadOf(t, "one", "classic"))
	if err != nil {
		t.Fatalf("the second SetCurrentSkin: %v", err)
	}
	if changed {
		t.Fatal("the same skin was reported as a change")
	}
	if again.ID != first.ID {
		t.Fatalf("the same bytes made two rows: %d and %d", again.ID, first.ID)
	}

	second, changed, err := database.SetCurrentSkin(ctx, user.ID, uploadOf(t, "two", "slim"))
	if err != nil {
		t.Fatalf("SetCurrentSkin: %v", err)
	}
	if !changed || second.ID == first.ID {
		t.Fatalf("a new skin was not a change: %+v", second)
	}

	current, err := database.CurrentSkin(ctx, user.ID)
	if err != nil {
		t.Fatalf("CurrentSkin: %v", err)
	}
	if current.ID != second.ID {
		t.Fatalf("the current skin is %d, want %d", current.ID, second.ID)
	}

	// The same bytes for another owner are the same file, and another row.
	other := newTestUser(t, database, randomMinecraft(t))
	theirs, changed, err := database.SetCurrentSkin(ctx, other.ID, uploadOf(t, "one", "classic"))
	if err != nil {
		t.Fatalf("SetCurrentSkin for the second owner: %v", err)
	}
	if !changed || theirs.ID == first.ID {
		t.Fatalf("the same bytes for two owners are one row: %d and %d", theirs.ID, first.ID)
	}
	if theirs.SHA256 != first.SHA256 {
		t.Fatal("two owners of one digest have different digests")
	}
}

func TestDeleteCurrentSkin(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	user := newTestUser(t, database, randomMinecraft(t))

	if _, changed, err := database.SetCurrentSkin(ctx, user.ID, uploadOf(t, "one", "classic")); err != nil || !changed {
		t.Fatalf("SetCurrentSkin: %v, %v", changed, err)
	}
	deleted, err := database.DeleteCurrentSkin(ctx, user.ID)
	if err != nil || !deleted {
		t.Fatalf("DeleteCurrentSkin = %v, %v; want true", deleted, err)
	}
	if _, err := database.CurrentSkin(ctx, user.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("CurrentSkin after the reset = %v, want ErrNotFound", err)
	}
	// Nothing to clear is no change and no failure.
	deleted, err = database.DeleteCurrentSkin(ctx, user.ID)
	if err != nil || deleted {
		t.Fatalf("the second DeleteCurrentSkin = %v, %v; want false", deleted, err)
	}
	// The row itself stays: the history keeps what the user showed.
	var rows int
	if err := database.SQL().QueryRow(
		`SELECT COUNT(*) FROM skins WHERE owner_id = ?`, user.ID).Scan(&rows); err != nil {
		t.Fatalf("count the skins: %v", err)
	}
	if rows != 1 {
		t.Fatalf("the reset removed the row: %d rows", rows)
	}
}

func TestSkinHistoryIsPrunedToTwenty(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	user := newTestUser(t, database, randomMinecraft(t))

	const uploads = HistoryLimit + 5
	for i := 0; i < uploads; i++ {
		if _, _, err := database.SetCurrentSkin(ctx, user.ID, uploadOf(t, fmt.Sprintf("%d", i), "classic")); err != nil {
			t.Fatalf("SetCurrentSkin %d: %v", i, err)
		}
	}

	var rows int
	if err := database.SQL().QueryRow(
		`SELECT COUNT(*) FROM skin_history WHERE user_id = ?`, user.ID).Scan(&rows); err != nil {
		t.Fatalf("count the history: %v", err)
	}
	if rows != HistoryLimit {
		t.Fatalf("the history holds %d rows, want %d", rows, HistoryLimit)
	}
	// The row that stayed is the newest one, which is the current skin.
	var newest int64
	if err := database.SQL().QueryRow(
		`SELECT skin_id FROM skin_history WHERE user_id = ? ORDER BY changed_at DESC, id DESC LIMIT 1`,
		user.ID).Scan(&newest); err != nil {
		t.Fatalf("read the newest history row: %v", err)
	}
	current, err := database.CurrentSkin(ctx, user.ID)
	if err != nil {
		t.Fatalf("CurrentSkin: %v", err)
	}
	if newest != current.ID {
		t.Fatalf("the newest history row is skin %d, the current skin is %d", newest, current.ID)
	}
}

// TestOnlyTheDigestOfATokenIsStored is §7 and §9.2: what the database keeps
// is the SHA-256 of a token, so a dump of it cannot replay one.
func TestOnlyTheDigestOfATokenIsStored(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	user := newTestUser(t, database, randomMinecraft(t))
	session, err := database.IssueSession(ctx, user.ID)
	if err != nil {
		t.Fatalf("IssueSession: %v", err)
	}

	var digests int
	if err := database.SQL().QueryRow(
		`SELECT COUNT(*) FROM tokens WHERE user_id = ? AND token_hash IN (?, ?)`,
		user.ID, id.Hash(session.Access), id.Hash(session.Refresh)).Scan(&digests); err != nil {
		t.Fatalf("count the digests: %v", err)
	}
	if digests != 2 {
		t.Fatalf("the database holds %d digests for the pair, want 2", digests)
	}

	// The raw values are not there, and no row holds anything but a
	// thirty-two byte digest.
	var raws int
	if err := database.SQL().QueryRow(
		`SELECT COUNT(*) FROM tokens WHERE user_id = ? AND (token_hash = ? OR token_hash = ?)`,
		user.ID, []byte(session.Access), []byte(session.Refresh)).Scan(&raws); err != nil {
		t.Fatalf("count the raw values: %v", err)
	}
	if raws != 0 {
		t.Fatalf("the database holds %d raw tokens, want 0", raws)
	}
}

// TestMigrateKeepsTheRows is the second run of §3's migrations on a database
// that already holds a user, a skin and its history: nothing is dropped.
func TestMigrateKeepsTheRows(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	minecraft := randomMinecraft(t)
	user := newTestUser(t, database, minecraft)
	skin, _, err := database.SetCurrentSkin(ctx, user.ID, uploadOf(t, "kept", "slim"))
	if err != nil {
		t.Fatalf("SetCurrentSkin: %v", err)
	}

	if err := Migrate(ctx, database); err != nil {
		t.Fatalf("the second Migrate: %v", err)
	}
	found, err := database.UserByNebulaUUID(ctx, user.NebulaUUID)
	if err != nil || found.ID != user.ID {
		t.Fatalf("the user did not survive the migrations: %+v, %v", found, err)
	}
	current, err := database.CurrentSkin(ctx, user.ID)
	if err != nil {
		t.Fatalf("the skin did not survive the migrations: %v", err)
	}
	if current.ID != skin.ID || current.SHA256 != skin.SHA256 {
		t.Fatalf("the skin is %+v, want %+v", current, skin)
	}
	var history int
	if err := database.SQL().QueryRow(
		`SELECT COUNT(*) FROM skin_history WHERE user_id = ?`, user.ID).Scan(&history); err != nil {
		t.Fatalf("count the history: %v", err)
	}
	if history != 1 {
		t.Fatalf("the history holds %d rows, want 1", history)
	}

	// Every embedded migration is recorded once, however often it ran.
	var applied int
	if err := database.SQL().QueryRow(
		`SELECT COUNT(*) FROM schema_migrations`).Scan(&applied); err != nil {
		t.Fatalf("count the migrations: %v", err)
	}
	migrations, err := loadMigrations()
	if err != nil {
		t.Fatalf("loadMigrations: %v", err)
	}
	if applied != len(migrations) {
		t.Fatalf("schema_migrations holds %d rows, want %d", applied, len(migrations))
	}
}

func TestLinkedProfiles(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	linked := newTestUser(t, database, randomMinecraft(t))
	if _, _, err := database.SetCurrentSkin(ctx, linked.ID, uploadOf(t, "linked", "slim")); err != nil {
		t.Fatalf("SetCurrentSkin: %v", err)
	}
	stranger, err := id.NewUUID()
	if err != nil {
		t.Fatalf("NewUUID: %v", err)
	}

	profiles, err := database.LinkedProfiles(ctx, []id.UUID{*linked.Minecraft, stranger})
	if err != nil {
		t.Fatalf("LinkedProfiles: %v", err)
	}
	if len(profiles) != 1 {
		t.Fatalf("LinkedProfiles returned %d profiles, want 1", len(profiles))
	}
	profile, found := profiles[*linked.Minecraft]
	if !found {
		t.Fatal("the linked account is missing from the answer")
	}
	if profile.User.ID != linked.ID {
		t.Fatalf("the profile is user %d, want %d", profile.User.ID, linked.ID)
	}
	if profile.Skin == nil || profile.Skin.Model != "slim" {
		t.Fatalf("the profile carries no skin: %+v", profile.Skin)
	}

	empty, err := database.LinkedProfiles(ctx, nil)
	if err != nil {
		t.Fatalf("LinkedProfiles of nothing: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("LinkedProfiles of nothing returned %d profiles", len(empty))
	}
}

// TestOnlyADeadlockIsRetried is the refusal two token operations of one
// session can meet: MySQL breaks one transaction as a deadlock, and that is the
// one error the store runs again. A duplicate key and a lock wait timeout are
// answers, not retries.
func TestOnlyADeadlockIsRetried(t *testing.T) {
	if !isDeadlock(&mysql.MySQLError{Number: 1213, Message: "Deadlock found when trying to get lock"}) {
		t.Fatal("1213 must be a deadlock")
	}
	if !isDeadlock(fmt.Errorf("wrapped: %w", &mysql.MySQLError{Number: 1213})) {
		t.Fatal("a wrapped deadlock must be recognised")
	}
	for _, number := range []uint16{1062, 1205, 1045} {
		if isDeadlock(&mysql.MySQLError{Number: number}) {
			t.Fatalf("%d must not be retried as a deadlock", number)
		}
	}
	if isDeadlock(errors.New("the database does not answer")) {
		t.Fatal("an error that is not MySQL's must not be retried")
	}
}

// TestARefreshRacingALogoutEndsRevoked runs the two operations of one session
// whose lock order differs. Whichever wins, the family ends revoked, and
// neither answers a failure of its own: a collision is a transaction that was
// run again, not an error a player sees.
func TestARefreshRacingALogoutEndsRevoked(t *testing.T) {
	ctx := context.Background()
	database := newTestDB(t)
	user := newTestUser(t, database, randomMinecraft(t))

	for round := 0; round < 8; round++ {
		session, err := database.IssueSession(ctx, user.ID)
		if err != nil {
			t.Fatalf("IssueSession: %v", err)
		}

		var wait sync.WaitGroup
		wait.Add(2)
		go func() {
			defer wait.Done()
			if _, err := database.Refresh(ctx, session.Refresh); err != nil &&
				!errors.Is(err, ErrUnauthorized) && !errors.Is(err, ErrRefreshReused) {
				t.Errorf("round %d: Refresh: %v", round, err)
			}
		}()
		go func() {
			defer wait.Done()
			if err := database.Logout(ctx, session.Access); err != nil &&
				!errors.Is(err, ErrUnauthorized) {
				t.Errorf("round %d: Logout: %v", round, err)
			}
		}()
		wait.Wait()

		// One of the two revoked the family, so the access token is dead
		// whichever ran first.
		if _, err := database.Authenticate(ctx, session.Access); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("round %d: the access token survived both", round)
		}
	}
}

// emptyTestData removes what a previous test wrote.
//
// The database outlives one test on the project's own runner, so a row of an
// earlier test — or of an earlier job — is not this test's: a name, a token or
// a skin of it would be a duplicate key here. The rows are removed in the
// order the foreign keys require, and the migrations are left alone.
func emptyTestData(ctx context.Context, database *DB) error {
	for _, table := range []string{
		"friends", "skin_history", "tokens", "oauth_states", "link_codes", "skins", "users",
	} {
		if _, err := database.SQL().ExecContext(ctx, "DELETE FROM "+table); err != nil {
			return err
		}
	}
	return nil
}
