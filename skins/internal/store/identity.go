package store

// The identities and the tokens of docs/CONTRACT-SKINS.md §2, §3 and §7.
//
// Every invariant that the database can hold is held by the database: the unique
// keys refuse a second link and a second token, a row lock plus one conditional
// UPDATE makes a confirmation and a claim happen once, and a refresh token is
// rotated inside the transaction that reads it. The Go checks are the ones a
// transaction cannot express, and nothing else.
//
// No raw token is ever a parameter of a statement: every token is hashed by
// id.Hash before it reaches SQL, so a dump of the database cannot replay one.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/nebula-client/installer/skins/internal/id"
)

// Account types of §2.1.
const (
	AccountMicrosoft = "microsoft"
	AccountGuest     = "guest"
)

// Token kinds of §3.
const (
	TokenAccess  = "access"
	TokenRefresh = "refresh"
	TokenSite    = "site"
)

// TokenScope is the scope of every token this API issues (§7).
const TokenScope = "skins"

// Lifetimes of §5 and §7.
const (
	// AccessLifetime is how long an access token lives.
	AccessLifetime = time.Hour
	// RefreshLifetime is how long a refresh token lives.
	RefreshLifetime = 30 * 24 * time.Hour
	// LinkLifetime is how long a linking attempt lives.
	LinkLifetime = 10 * time.Minute
	// HistoryLimit is how many rows skin_history keeps per user (§4).
	HistoryLimit = 20
)

// Refusals a caller maps to a contract code.
var (
	// ErrNotFound is a row that does not exist.
	ErrNotFound = errors.New("store: not found")
	// ErrUnauthorized is a token that is missing, unknown, expired or revoked.
	ErrUnauthorized = errors.New("store: the token is missing, expired or revoked")
	// ErrRefreshReused is a refresh token used a second time: the family is
	// revoked before this is returned (§7).
	ErrRefreshReused = errors.New("store: the refresh token was already used")
	// ErrExpired is a linking attempt past its ten minutes.
	ErrExpired = errors.New("store: expired")
	// ErrConsumed is a linking attempt that already answered with its tokens.
	ErrConsumed = errors.New("store: already consumed")
	// ErrPending is a linking attempt the site has not confirmed yet.
	ErrPending = errors.New("store: the site has not confirmed the attempt yet")
	// ErrMismatch is a site session that proved another Minecraft account.
	ErrMismatch = errors.New("store: the site proved another Minecraft account")
)

// ErrAlreadyLinked is a Minecraft UUID that belongs to another Nebula user. It
// carries the user, because a reinstall needs the Nebula UUID back (§6.2).
type ErrAlreadyLinked struct {
	User User
}

func (e *ErrAlreadyLinked) Error() string {
	if e == nil {
		return "store: the Minecraft account is linked"
	}
	return "store: the Minecraft account is linked to " + e.User.NebulaUUID.String()
}

// User is one row of users: the identity, the link and the current skin.
type User struct {
	ID          int64
	NebulaUUID  id.UUID
	DisplayName string
	AccountType string
	// Minecraft is the link, and is nil for a guest.
	Minecraft *id.UUID
	// CurrentSkin is the current_skin_id column, which is NULL for no skin.
	CurrentSkin sql.NullInt64
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Auth is one authenticated request: the user and the access token that proved
// it.
type Auth struct {
	User      User
	TokenID   int64
	ExpiresAt time.Time
}

// String keeps a token out of a log: a failure printed with %v shows the user
// and nothing else.
func (a Auth) String() string {
	return fmt.Sprintf("auth(user=%d)", a.User.ID)
}

// Session is one issued token pair. The raw values exist only in this value and
// in the answer that hands them to their owner; the database holds digests.
type Session struct {
	User      User
	Access    string
	Refresh   string
	Family    [16]byte
	ExpiresAt time.Time
}

// String keeps the tokens out of a log, at %v and at slog alike.
func (s Session) String() string {
	return fmt.Sprintf("session(user=%d)", s.User.ID)
}

// LinkCode is one linking attempt of §3.
type LinkCode struct {
	StateHash   []byte
	CodeHash    []byte
	Minecraft   id.UUID
	DisplayName string
	ReturnURL   string
	CreatedAt   time.Time
	ExpiresAt   time.Time
	ConfirmedBy sql.NullInt64
	ConsumedAt  sql.NullTime
}

// Profile is one linked user and the skin that user shows.
type Profile struct {
	User User
	Skin *Skin
}

// rowScanner is what a *sql.Row and a *sql.Rows both are.
type rowScanner interface {
	Scan(dest ...any) error
}

// queryer is what a *sql.DB and a *sql.Tx both are.
type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// execer is what a *sql.DB and a *sql.Tx both are, so a token pair is issued
// inside the transaction that claimed it.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// userColumns is the column list scanUser reads, in this order.
const userColumns = "u.id, u.nebula_uuid, u.display_name, u.account_type, " +
	"u.minecraft_uuid, u.current_skin_id, u.created_at, u.updated_at"

// scanUser reads one user and then the extra destinations a caller asks for.
func scanUser(row rowScanner, u *User, extra ...any) error {
	var nebula, minecraft []byte
	dest := []any{
		&u.ID, &nebula, &u.DisplayName, &u.AccountType,
		&minecraft, &u.CurrentSkin, &u.CreatedAt, &u.UpdatedAt,
	}
	dest = append(dest, extra...)
	if err := row.Scan(dest...); err != nil {
		return err
	}
	parsed, ok := uuidFromBytes(nebula)
	if !ok {
		return fmt.Errorf("store: user %d has no usable nebula_uuid", u.ID)
	}
	u.NebulaUUID = parsed
	if linked, ok := uuidFromBytes(minecraft); ok {
		minecraftUUID := linked
		u.Minecraft = &minecraftUUID
	} else {
		u.Minecraft = nil
	}
	return nil
}

// uuidFromBytes reads a BINARY(16) value, and reports NULL as no value.
func uuidFromBytes(raw []byte) (id.UUID, bool) {
	var uuid id.UUID
	if len(raw) != len(uuid) {
		return id.UUID{}, false
	}
	copy(uuid[:], raw)
	return uuid, true
}

// minecraftArg is the parameter of a nullable BINARY(16) column.
func minecraftArg(uuid *id.UUID) any {
	if uuid == nil {
		return nil
	}
	return uuid[:]
}

// familyOf reads a BINARY(16) family.
func familyOf(raw []byte) ([16]byte, bool) {
	var family [16]byte
	if len(raw) != len(family) {
		return [16]byte{}, false
	}
	copy(family[:], raw)
	return family, true
}

// isDuplicate reports whether an error is the unique key named by key. An empty
// key accepts any duplicate.
func isDuplicate(err error, key string) bool {
	var mysqlErr *mysql.MySQLError
	if !errors.As(err, &mysqlErr) || mysqlErr.Number != 1062 {
		return false
	}
	return key == "" || strings.Contains(mysqlErr.Message, key)
}

// isDeadlock is MySQL's refusal of a transaction it had to break. InnoDB rolls
// the whole transaction back, so it is a transaction to run again rather than
// a failure to answer with.
//
// Only a deadlock is retried: a lock wait timeout (1205) is already a wait this
// service does not want twice.
func isDeadlock(err error) bool {
	var mysqlErr *mysql.MySQLError
	return errors.As(err, &mysqlErr) && mysqlErr.Number == 1213
}

// readUser reads one user with one condition of this package.
//
// The condition is a constant of this package or a column compared with a
// placeholder; no request value is ever joined into it.
func readUser(ctx context.Context, q queryer, where string, args ...any) (User, error) {
	var user User
	row := q.QueryRowContext(ctx, "SELECT "+userColumns+" FROM users u WHERE "+where, args...)
	if err := scanUser(row, &user); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrNotFound
		}
		return User{}, fmt.Errorf("store: read the user: %w", err)
	}
	return user, nil
}

// UserByID reads one user by its row id.
func (d *DB) UserByID(ctx context.Context, userID int64) (User, error) {
	return readUser(ctx, d.db, "u.id = ?", userID)
}

// UserByNebulaUUID reads one user by the identity of the API.
func (d *DB) UserByNebulaUUID(ctx context.Context, uuid id.UUID) (User, error) {
	return readUser(ctx, d.db, "u.nebula_uuid = ?", uuid[:])
}

// UserByMinecraftUUID reads the user a Minecraft account is linked to.
func (d *DB) UserByMinecraftUUID(ctx context.Context, uuid id.UUID) (User, error) {
	return readUser(ctx, d.db, "u.minecraft_uuid = ?", uuid[:])
}

// CreateUser inserts one user. A Minecraft UUID that is already linked is
// ErrAlreadyLinked, never a second row: uq_users_minecraft decides that, not a
// check this code makes.
//
// Every type the column holds is accepted here, including AccountNebula: 0004
// widened the ENUM to it, and AccountTypeOf reads it as this service's own
// identity. A value outside the three is refused before the statement, so a
// typo is an error of the caller and not a row the service cannot read back.
func (d *DB) CreateUser(ctx context.Context, user User) (User, error) {
	if user.AccountType != AccountMicrosoft && user.AccountType != AccountGuest &&
		user.AccountType != AccountNebula {
		return User{}, fmt.Errorf("store: %q is not an account type", user.AccountType)
	}
	result, err := d.db.ExecContext(ctx,
		`INSERT INTO users (nebula_uuid, display_name, account_type, minecraft_uuid)
		 VALUES (?, ?, ?, ?)`,
		user.NebulaUUID[:], user.DisplayName, user.AccountType, minecraftArg(user.Minecraft))
	if err != nil {
		if user.Minecraft != nil && isDuplicate(err, "uq_users_minecraft") {
			if existing, findErr := d.UserByMinecraftUUID(ctx, *user.Minecraft); findErr == nil {
				return User{}, &ErrAlreadyLinked{User: existing}
			}
		}
		return User{}, fmt.Errorf("store: create the user: %w", err)
	}
	userID, err := result.LastInsertId()
	if err != nil {
		return User{}, fmt.Errorf("store: the user has no id: %w", err)
	}
	return d.UserByID(ctx, userID)
}

// UpdateDisplayName records the last Minecraft name seen for one user (§2.1).
func (d *DB) UpdateDisplayName(ctx context.Context, userID int64, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("store: no display name")
	}
	result, err := d.db.ExecContext(ctx,
		`UPDATE users SET display_name = ? WHERE id = ?`, name, userID)
	if err != nil {
		return fmt.Errorf("store: update the display name: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: update the display name: %w", err)
	}
	if affected == 0 {
		// Zero means either the same value or no row: the read tells them
		// apart.
		if _, err := readUser(ctx, d.db, "u.id = ?", userID); err != nil {
			return err
		}
	}
	return nil
}

// LinkedProfiles reads the users that these Minecraft UUIDs are linked to, with
// their current skin. A UUID that is not linked is simply absent from the map:
// that is what the lookup answers with a 404 for one, and with fewer results
// for a batch (§2.4).
func (d *DB) LinkedProfiles(ctx context.Context, minecraft []id.UUID) (map[id.UUID]Profile, error) {
	profiles := map[id.UUID]Profile{}
	if len(minecraft) == 0 {
		return profiles, nil
	}

	placeholders := make([]string, 0, len(minecraft))
	args := make([]any, 0, len(minecraft))
	for _, uuid := range minecraft {
		placeholders = append(placeholders, "?")
		args = append(args, uuid[:])
	}
	rows, err := d.db.QueryContext(ctx,
		"SELECT "+userColumns+" FROM users u WHERE u.minecraft_uuid IN ("+
			strings.Join(placeholders, ", ")+")", args...)
	if err != nil {
		return nil, fmt.Errorf("store: read the linked users: %w", err)
	}

	users := make([]User, 0, len(minecraft))
	for rows.Next() {
		var user User
		if err := scanUser(rows, &user); err != nil {
			rows.Close()
			return nil, fmt.Errorf("store: read a linked user: %w", err)
		}
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("store: read the linked users: %w", err)
	}
	rows.Close()

	skinIDs := make([]int64, 0, len(users))
	for _, user := range users {
		if user.Minecraft == nil {
			continue
		}
		profiles[*user.Minecraft] = Profile{User: user}
		if user.CurrentSkin.Valid {
			skinIDs = append(skinIDs, user.CurrentSkin.Int64)
		}
	}
	if len(skinIDs) == 0 {
		return profiles, nil
	}

	skins, err := d.skinsByID(ctx, skinIDs)
	if err != nil {
		return nil, err
	}
	for key, profile := range profiles {
		if !profile.User.CurrentSkin.Valid {
			continue
		}
		if skin, found := skins[profile.User.CurrentSkin.Int64]; found {
			current := skin
			profile.Skin = &current
			profiles[key] = profile
		}
	}
	return profiles, nil
}

// CreateLinkCode records one linking attempt (§6.2).
func (d *DB) CreateLinkCode(ctx context.Context, code LinkCode) error {
	if len(code.CodeHash) != 32 {
		return errors.New("store: a linking attempt needs the digest of its code")
	}
	if _, err := d.db.ExecContext(ctx,
		`INSERT INTO link_codes (state_hash, code_hash, minecraft_uuid, display_name, return_url, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		code.StateHash, code.CodeHash, code.Minecraft[:], code.DisplayName,
		code.ReturnURL, code.ExpiresAt.UTC()); err != nil {
		return fmt.Errorf("store: create the linking attempt: %w", err)
	}
	return nil
}

// linkCodeBy reads one linking attempt with one condition of this package.
func (d *DB) linkCodeBy(ctx context.Context, where string, arg any) (LinkCode, error) {
	var code LinkCode
	var minecraft []byte
	row := d.db.QueryRowContext(ctx,
		`SELECT state_hash, code_hash, minecraft_uuid, display_name, return_url,
		        created_at, expires_at, confirmed_by, consumed_at
		 FROM link_codes WHERE `+where, arg)
	if err := row.Scan(&code.StateHash, &code.CodeHash, &minecraft, &code.DisplayName,
		&code.ReturnURL, &code.CreatedAt, &code.ExpiresAt, &code.ConfirmedBy,
		&code.ConsumedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return LinkCode{}, ErrNotFound
		}
		return LinkCode{}, fmt.Errorf("store: read the linking attempt: %w", err)
	}
	parsed, ok := uuidFromBytes(minecraft)
	if !ok {
		return LinkCode{}, fmt.Errorf("store: a linking attempt has no usable minecraft_uuid")
	}
	code.Minecraft = parsed
	return code, nil
}

// LinkCodeByState reads the attempt the launcher polls with its state.
func (d *DB) LinkCodeByState(ctx context.Context, stateHash []byte) (LinkCode, error) {
	return d.linkCodeBy(ctx, "state_hash = ?", stateHash)
}

// LinkCodeByCode reads the attempt the site confirms with the user's code.
func (d *DB) LinkCodeByCode(ctx context.Context, codeHash []byte) (LinkCode, error) {
	return d.linkCodeBy(ctx, "code_hash = ?", codeHash)
}

// LinkConfirm binds the identity the site proved to the attempt that code names
// (§6.3), and makes the user if there is none.
//
// The row is locked and one conditional UPDATE marks it confirmed, so two sites
// cannot make two users out of one attempt, and a second confirmation is
// refused with ErrAlreadyLinked instead of being answered twice.
func (d *DB) LinkConfirm(ctx context.Context, codeHash []byte, minecraft id.UUID, displayName string) (User, error) {
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		return User{}, errors.New("store: no display name for the linked user")
	}

	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, fmt.Errorf("store: begin the link confirmation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var confirmedBy sql.NullInt64
	var stored []byte
	var expired, consumed sql.NullInt64
	row := tx.QueryRowContext(ctx,
		`SELECT minecraft_uuid, confirmed_by, (expires_at <= NOW()), (consumed_at IS NOT NULL)
		 FROM link_codes WHERE code_hash = ? FOR UPDATE`, codeHash)
	if err := row.Scan(&stored, &confirmedBy, &expired, &consumed); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrNotFound
		}
		return User{}, fmt.Errorf("store: read the linking attempt: %w", err)
	}

	linked, ok := uuidFromBytes(stored)
	if !ok {
		return User{}, ErrNotFound
	}
	if expired.Int64 != 0 {
		return User{}, ErrExpired
	}
	if consumed.Int64 != 0 {
		return User{}, ErrConsumed
	}
	if linked != minecraft {
		return User{}, ErrMismatch
	}
	if confirmedBy.Valid {
		user, err := readUser(ctx, tx, "u.id = ?", confirmedBy.Int64)
		if err != nil {
			return User{}, err
		}
		return User{}, &ErrAlreadyLinked{User: user}
	}

	nebula, err := id.NewUUID()
	if err != nil {
		return User{}, fmt.Errorf("store: create the Nebula UUID: %w", err)
	}
	result, err := tx.ExecContext(ctx,
		`INSERT INTO users (nebula_uuid, display_name, account_type, minecraft_uuid)
		 VALUES (?, ?, ?, ?)`,
		nebula[:], displayName, AccountMicrosoft, minecraft[:])
	if err != nil {
		if isDuplicate(err, "uq_users_minecraft") {
			// Another confirmation won the race for this Minecraft account.
			// The transaction is released before asking who owns the link.
			_ = tx.Rollback()
			existing, findErr := d.UserByMinecraftUUID(ctx, minecraft)
			if findErr == nil {
				return User{}, &ErrAlreadyLinked{User: existing}
			}
			return User{}, fmt.Errorf("store: the Minecraft account is linked: %w", err)
		}
		return User{}, fmt.Errorf("store: create the linked user: %w", err)
	}
	userID, err := result.LastInsertId()
	if err != nil {
		return User{}, fmt.Errorf("store: the linked user has no id: %w", err)
	}

	update, err := tx.ExecContext(ctx,
		`UPDATE link_codes SET confirmed_by = ?
		 WHERE code_hash = ? AND confirmed_by IS NULL AND consumed_at IS NULL AND expires_at > NOW()`,
		userID, codeHash)
	if err != nil {
		return User{}, fmt.Errorf("store: confirm the linking attempt: %w", err)
	}
	affected, err := update.RowsAffected()
	if err != nil {
		return User{}, fmt.Errorf("store: confirm the linking attempt: %w", err)
	}
	if affected != 1 {
		return User{}, ErrConsumed
	}

	user, err := readUser(ctx, tx, "u.id = ?", userID)
	if err != nil {
		return User{}, err
	}
	if err := tx.Commit(); err != nil {
		return User{}, fmt.Errorf("store: commit the link confirmation: %w", err)
	}
	return user, nil
}

// ClaimLink consumes a confirmed attempt once and issues the launcher's first
// token pair, in one transaction (§6.3): the pair is returned once, and a
// second poll is ErrConsumed.
func (d *DB) ClaimLink(ctx context.Context, stateHash []byte) (Session, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, fmt.Errorf("store: begin the claim: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var confirmedBy sql.NullInt64
	var expired, consumed sql.NullInt64
	row := tx.QueryRowContext(ctx,
		`SELECT confirmed_by, (expires_at <= NOW()), (consumed_at IS NOT NULL)
		 FROM link_codes WHERE state_hash = ? FOR UPDATE`, stateHash)
	if err := row.Scan(&confirmedBy, &expired, &consumed); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Session{}, ErrNotFound
		}
		return Session{}, fmt.Errorf("store: read the linking attempt: %w", err)
	}
	if expired.Int64 != 0 {
		return Session{}, ErrExpired
	}
	if consumed.Int64 != 0 {
		return Session{}, ErrConsumed
	}
	if !confirmedBy.Valid {
		return Session{}, ErrPending
	}

	update, err := tx.ExecContext(ctx,
		`UPDATE link_codes SET consumed_at = NOW() WHERE state_hash = ? AND consumed_at IS NULL`, stateHash)
	if err != nil {
		return Session{}, fmt.Errorf("store: claim the linking attempt: %w", err)
	}
	affected, err := update.RowsAffected()
	if err != nil {
		return Session{}, fmt.Errorf("store: claim the linking attempt: %w", err)
	}
	if affected != 1 {
		return Session{}, ErrConsumed
	}

	user, err := readUser(ctx, tx, "u.id = ?", confirmedBy.Int64)
	if err != nil {
		return Session{}, err
	}
	family, err := id.NewFamily()
	if err != nil {
		return Session{}, fmt.Errorf("store: create the token family: %w", err)
	}
	session, err := issueSession(ctx, tx, user, family, time.Now().UTC())
	if err != nil {
		return Session{}, err
	}
	if err := tx.Commit(); err != nil {
		return Session{}, fmt.Errorf("store: commit the claim: %w", err)
	}
	return session, nil
}

// issueSession records one access token and one refresh token of one family.
func issueSession(ctx context.Context, q execer, user User, family [16]byte, now time.Time) (Session, error) {
	access, err := id.NewToken(id.PrefixAccess)
	if err != nil {
		return Session{}, fmt.Errorf("store: create the access token: %w", err)
	}
	refresh, err := id.NewToken(id.PrefixRefresh)
	if err != nil {
		return Session{}, fmt.Errorf("store: create the refresh token: %w", err)
	}
	accessExpires := now.Add(AccessLifetime).UTC()
	refreshExpires := now.Add(RefreshLifetime).UTC()

	if _, err := q.ExecContext(ctx,
		`INSERT INTO tokens (user_id, token_hash, kind, family, scope, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		user.ID, id.Hash(access), TokenAccess, family[:], TokenScope, accessExpires); err != nil {
		return Session{}, fmt.Errorf("store: record the access token: %w", err)
	}
	if _, err := q.ExecContext(ctx,
		`INSERT INTO tokens (user_id, token_hash, kind, family, scope, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		user.ID, id.Hash(refresh), TokenRefresh, family[:], TokenScope, refreshExpires); err != nil {
		return Session{}, fmt.Errorf("store: record the refresh token: %w", err)
	}
	return Session{
		User:      user,
		Access:    access,
		Refresh:   refresh,
		Family:    family,
		ExpiresAt: accessExpires,
	}, nil
}

// IssueSession issues a pair for a user that already exists, which is the pair
// the site's session gets.
func (d *DB) IssueSession(ctx context.Context, userID int64) (Session, error) {
	user, err := d.UserByID(ctx, userID)
	if err != nil {
		return Session{}, err
	}
	family, err := id.NewFamily()
	if err != nil {
		return Session{}, fmt.Errorf("store: create the token family: %w", err)
	}
	return issueSession(ctx, d.db, user, family, time.Now().UTC())
}

// Authenticate proves an access token (§6.5): a token of another kind, a revoked
// one and an expired one are one and the same refusal.
func (d *DB) Authenticate(ctx context.Context, raw string) (Auth, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Auth{}, ErrUnauthorized
	}
	var auth Auth
	var tokenID int64
	row := d.db.QueryRowContext(ctx,
		`SELECT `+userColumns+`, t.id, t.expires_at
		 FROM tokens t JOIN users u ON u.id = t.user_id
		 WHERE t.token_hash = ? AND t.kind = ? AND t.revoked_at IS NULL AND t.expires_at > NOW()`,
		id.Hash(raw), TokenAccess)
	if err := scanUser(row, &auth.User, &tokenID, &auth.ExpiresAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Auth{}, ErrUnauthorized
		}
		return Auth{}, fmt.Errorf("store: read the access token: %w", err)
	}
	auth.TokenID = tokenID
	return auth, nil
}

// Refresh rotates a refresh token (§7): the old one stops working in the same
// transaction, and a revoked one revokes its whole family before it is refused.
//
// A refresh and a logout of one session take their locks in two orders, so
// MySQL can break one of them as a deadlock. The whole transaction is rolled
// back when that happens, so it is run again: the second run reads the truth,
// and a player never sees the collision.
func (d *DB) Refresh(ctx context.Context, raw string) (Session, error) {
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		session, err := d.refreshOnce(ctx, raw)
		if err == nil {
			return session, nil
		}
		if !isDeadlock(err) {
			return Session{}, err
		}
		last = err
	}
	return Session{}, fmt.Errorf("store: the refresh could not win its locks: %w", last)
}

// refreshOnce is one attempt of Refresh, and holds its whole transaction.
func (d *DB) refreshOnce(ctx context.Context, raw string) (Session, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Session{}, ErrUnauthorized
	}

	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, fmt.Errorf("store: begin the refresh: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var tokenID, userID int64
	var stored []byte
	var expired, revoked sql.NullInt64
	row := tx.QueryRowContext(ctx,
		`SELECT id, user_id, family, (expires_at <= NOW()), (revoked_at IS NOT NULL)
		 FROM tokens WHERE token_hash = ? AND kind = ? FOR UPDATE`,
		id.Hash(raw), TokenRefresh)
	if err := row.Scan(&tokenID, &userID, &stored, &expired, &revoked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Session{}, ErrUnauthorized
		}
		return Session{}, fmt.Errorf("store: read the refresh token: %w", err)
	}
	family, ok := familyOf(stored)
	if !ok {
		return Session{}, ErrUnauthorized
	}

	if revoked.Int64 != 0 {
		// Reuse: the token was rotated or logged out, and someone still has
		// it. The whole family goes, so neither the thief nor the victim
		// keeps a working token.
		if err := revokeFamily(ctx, tx, family); err != nil {
			return Session{}, err
		}
		if err := tx.Commit(); err != nil {
			return Session{}, fmt.Errorf("store: commit the family revocation: %w", err)
		}
		return Session{}, ErrRefreshReused
	}
	if expired.Int64 != 0 {
		return Session{}, ErrUnauthorized
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE tokens SET revoked_at = NOW(), last_used_at = NOW() WHERE id = ? AND revoked_at IS NULL`,
		tokenID); err != nil {
		return Session{}, fmt.Errorf("store: retire the used refresh token: %w", err)
	}

	user, err := readUser(ctx, tx, "u.id = ?", userID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Session{}, ErrUnauthorized
		}
		return Session{}, err
	}
	session, err := issueSession(ctx, tx, user, family, time.Now().UTC())
	if err != nil {
		return Session{}, err
	}
	if err := tx.Commit(); err != nil {
		return Session{}, fmt.Errorf("store: commit the refresh: %w", err)
	}
	return session, nil
}

// Logout revokes the access token and its whole family (§6.5, §7).
//
// A logout that meets a refresh of one session can be broken as a deadlock,
// and is then run again for the reason Refresh gives.
func (d *DB) Logout(ctx context.Context, raw string) error {
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		err := d.logoutOnce(ctx, raw)
		if err == nil {
			return nil
		}
		if !isDeadlock(err) {
			return err
		}
		last = err
	}
	return fmt.Errorf("store: the logout could not win its locks: %w", last)
}

// logoutOnce is one attempt of Logout, and holds its whole transaction.
func (d *DB) logoutOnce(ctx context.Context, raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ErrUnauthorized
	}

	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin the logout: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var tokenID int64
	var stored []byte
	row := tx.QueryRowContext(ctx,
		`SELECT id, family FROM tokens WHERE token_hash = ? AND kind = ? AND revoked_at IS NULL FOR UPDATE`,
		id.Hash(raw), TokenAccess)
	if err := row.Scan(&tokenID, &stored); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrUnauthorized
		}
		return fmt.Errorf("store: read the access token: %w", err)
	}
	family, ok := familyOf(stored)
	if !ok {
		return ErrUnauthorized
	}
	if err := revokeFamily(ctx, tx, family); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit the logout: %w", err)
	}
	return nil
}

// revokeFamily revokes every token of one family that is still live.
func revokeFamily(ctx context.Context, q execer, family [16]byte) error {
	if _, err := q.ExecContext(ctx,
		`UPDATE tokens SET revoked_at = NOW() WHERE family = ? AND revoked_at IS NULL`,
		family[:]); err != nil {
		return fmt.Errorf("store: revoke the token family: %w", err)
	}
	return nil
}

// Prune drops the attempts and the OAuth states that are long past their time,
// so the tables of §3 do not grow without a bound.
//
// An attempt is kept for a day after it expired: a launcher that polls late is
// then told the attempt is over (410) instead of that it never existed (404),
// which is the difference between starting again and a report of a bug. A
// consumed attempt is kept for the same day, for the same reason.
func (d *DB) Prune(ctx context.Context) error {
	if _, err := d.db.ExecContext(ctx,
		`DELETE FROM link_codes WHERE expires_at < NOW() - INTERVAL 1 DAY`); err != nil {
		return fmt.Errorf("store: prune the linking attempts: %w", err)
	}
	if _, err := d.db.ExecContext(ctx,
		`DELETE FROM oauth_states WHERE created_at < NOW() - INTERVAL 1 HOUR`); err != nil {
		return fmt.Errorf("store: prune the OAuth states: %w", err)
	}
	return nil
}
