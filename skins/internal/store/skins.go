package store

// The skins of docs/CONTRACT-SKINS.md §4: one row for one digest, one current
// skin per user, and a history that is pruned to twenty rows.
//
// The PNG itself is a file named by its digest, and this schema never holds it
// (§3). A change of the current skin is one transaction: the row is
// deduplicated by uq_skins_owner_sha, users.current_skin_id is moved under the
// user's row lock, and the history is appended and pruned in the same
// transaction, so no reader sees a current skin without its history row.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Skin is one row of skins.
type Skin struct {
	ID      int64
	OwnerID int64
	// SHA256 names the file on disk.
	SHA256 [32]byte
	// Bytes is the size of the canonical PNG, which is not this row's size
	// when the same digest is shared. It is the digest's size.
	Bytes     int64
	Width     int
	Height    int
	Model     string
	CreatedAt time.Time
}

// SkinUpload is what one validated PNG measured.
type SkinUpload struct {
	SHA256 [32]byte
	Bytes  int
	Width  int
	Height int
	Model  string
}

// skinColumns is the column list scanSkin reads, in this order.
const skinColumns = "s.id, s.owner_id, s.sha256, s.bytes, s.width, s.height, s.model, s.created_at"

// scanSkin reads one skin.
func scanSkin(row rowScanner, s *Skin) error {
	var digest []byte
	if err := row.Scan(&s.ID, &s.OwnerID, &digest, &s.Bytes, &s.Width, &s.Height,
		&s.Model, &s.CreatedAt); err != nil {
		return err
	}
	if len(digest) != len(s.SHA256) {
		return fmt.Errorf("store: skin %d has no sha256", s.ID)
	}
	copy(s.SHA256[:], digest)
	return nil
}

// readSkin reads one skin with one condition of this package.
func readSkin(ctx context.Context, q queryer, where string, args ...any) (Skin, error) {
	var skin Skin
	row := q.QueryRowContext(ctx, "SELECT "+skinColumns+" FROM skins s WHERE "+where, args...)
	if err := scanSkin(row, &skin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Skin{}, ErrNotFound
		}
		return Skin{}, fmt.Errorf("store: read the skin: %w", err)
	}
	return skin, nil
}

// SetCurrentSkin makes one validated PNG the user's current skin, and answers
// whether that changed anything (§4).
//
// A skin that is already the user's current one is one row and no change: the
// same bytes uploaded twice answer changed=false and append no history.
func (d *DB) SetCurrentSkin(ctx context.Context, owner int64, upload SkinUpload) (Skin, bool, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return Skin{}, false, fmt.Errorf("store: begin the skin upload: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// The user's row is taken first, so two uploads for one user queue here
	// rather than deadlock on the skins insert.
	var current sql.NullInt64
	row := tx.QueryRowContext(ctx, `SELECT current_skin_id FROM users WHERE id = ? FOR UPDATE`, owner)
	if err := row.Scan(&current); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Skin{}, false, ErrNotFound
		}
		return Skin{}, false, fmt.Errorf("store: read the current skin: %w", err)
	}

	// The same bytes for one owner are one row: uq_skins_owner_sha decides
	// that, and LAST_INSERT_ID carries the existing row's id back.
	result, err := tx.ExecContext(ctx,
		`INSERT INTO skins (owner_id, sha256, bytes, width, height, model)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON DUPLICATE KEY UPDATE id = LAST_INSERT_ID(id)`,
		owner, upload.SHA256[:], upload.Bytes, upload.Width, upload.Height, upload.Model)
	if err != nil {
		return Skin{}, false, fmt.Errorf("store: record the skin: %w", err)
	}
	skinID, err := result.LastInsertId()
	if err != nil {
		return Skin{}, false, fmt.Errorf("store: the skin row has no id: %w", err)
	}

	changed := !current.Valid || current.Int64 != skinID
	if changed {
		if _, err := tx.ExecContext(ctx,
			`UPDATE users SET current_skin_id = ? WHERE id = ?`, skinID, owner); err != nil {
			return Skin{}, false, fmt.Errorf("store: set the current skin: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO skin_history (user_id, skin_id) VALUES (?, ?)`, owner, skinID); err != nil {
			return Skin{}, false, fmt.Errorf("store: record the skin history: %w", err)
		}
		if err := pruneHistory(ctx, tx, owner); err != nil {
			return Skin{}, false, err
		}
	}

	skin, err := readSkin(ctx, tx, "s.id = ?", skinID)
	if err != nil {
		return Skin{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return Skin{}, false, fmt.Errorf("store: commit the skin upload: %w", err)
	}
	return skin, changed, nil
}

// pruneHistory keeps the newest HistoryLimit rows of one user's history (§4).
//
// MySQL does not accept a subquery on the table it deletes from, so the rows to
// keep are read through a derived table, which materialises them first.
func pruneHistory(ctx context.Context, q execer, user int64) error {
	if _, err := q.ExecContext(ctx,
		`DELETE FROM skin_history
		 WHERE user_id = ? AND id NOT IN (
		   SELECT id FROM (
		     SELECT id FROM skin_history WHERE user_id = ?
		     ORDER BY changed_at DESC, id DESC LIMIT ?
		   ) AS keep
		 )`, user, user, HistoryLimit); err != nil {
		return fmt.Errorf("store: prune the skin history: %w", err)
	}
	return nil
}

// DeleteCurrentSkin clears the user's current skin and leaves every file on disk
// (§4), and answers whether there was one.
func (d *DB) DeleteCurrentSkin(ctx context.Context, owner int64) (bool, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("store: begin the skin reset: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var current sql.NullInt64
	row := tx.QueryRowContext(ctx, `SELECT current_skin_id FROM users WHERE id = ? FOR UPDATE`, owner)
	if err := row.Scan(&current); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, ErrNotFound
		}
		return false, fmt.Errorf("store: read the current skin: %w", err)
	}
	if !current.Valid {
		if err := tx.Commit(); err != nil {
			return false, fmt.Errorf("store: commit the skin reset: %w", err)
		}
		return false, nil
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET current_skin_id = NULL WHERE id = ?`, owner); err != nil {
		return false, fmt.Errorf("store: clear the current skin: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("store: commit the skin reset: %w", err)
	}
	return true, nil
}

// CurrentSkin reads the skin a user shows, and ErrNotFound when there is none.
func (d *DB) CurrentSkin(ctx context.Context, owner int64) (Skin, error) {
	return readSkin(ctx, d.db, "s.id = (SELECT current_skin_id FROM users WHERE id = ?)", owner)
}

// History reads the skins one user showed, newest first, up to HistoryLimit
// rows (§4). It is what the window's history list is built from, and it is the
// same rows pruneHistory keeps.
func (d *DB) History(ctx context.Context, owner int64, limit int) ([]Skin, error) {
	if limit < 1 || limit > HistoryLimit {
		limit = HistoryLimit
	}
	rows, err := d.db.QueryContext(ctx,
		`SELECT `+skinColumns+`
		 FROM skin_history h JOIN skins s ON s.id = h.skin_id
		 WHERE h.user_id = ?
		 ORDER BY h.changed_at DESC, h.id DESC
		 LIMIT ?`, owner, limit)
	if err != nil {
		return nil, fmt.Errorf("store: read the skin history: %w", err)
	}
	defer rows.Close()

	skins := make([]Skin, 0, limit)
	for rows.Next() {
		var skin Skin
		if err := scanSkin(rows, &skin); err != nil {
			return nil, fmt.Errorf("store: read a skin of the history: %w", err)
		}
		skins = append(skins, skin)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: read the skin history: %w", err)
	}
	return skins, nil
}

// skinsByID reads the skins named by these row ids.
func (d *DB) skinsByID(ctx context.Context, ids []int64) (map[int64]Skin, error) {
	skins := map[int64]Skin{}
	if len(ids) == 0 {
		return skins, nil
	}
	placeholders := make([]string, 0, len(ids))
	args := make([]any, 0, len(ids))
	for _, value := range ids {
		placeholders = append(placeholders, "?")
		args = append(args, value)
	}
	rows, err := d.db.QueryContext(ctx,
		"SELECT "+skinColumns+" FROM skins s WHERE s.id IN ("+
			strings.Join(placeholders, ", ")+")", args...)
	if err != nil {
		return nil, fmt.Errorf("store: read the skins: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var skin Skin
		if err := scanSkin(rows, &skin); err != nil {
			return nil, fmt.Errorf("store: read a skin: %w", err)
		}
		skins[skin.ID] = skin
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: read the skins: %w", err)
	}
	return skins, nil
}
