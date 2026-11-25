package store

// The capes of docs/CONTRACT-SKINS.md §3 and §4: a catalog the owner
// publishes, and one chosen cape per user.
//
// A cape is not a file one user owns: the owner adds it once, every Nebula
// account may choose it, and a member can neither publish one nor give itself
// an entry that is not in the catalog. The PNG is a file named by its digest,
// so this schema never holds image bytes (§3).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// The two kinds §4 names: a cape that looks like a Minecraft one, and an
// exclusive Nebula design. The column is an ENUM of exactly these.
const (
	CapeVanilla = "vanilla"
	CapeNebula  = "nebula"
)

// Refusals of the catalog that the handler maps to its own answers.
var (
	// ErrAlreadyExists is a slug the catalog already holds.
	ErrAlreadyExists = errors.New("store: the catalog already holds that slug")
	// ErrNotAvailable is an entry the owner has taken out of the catalog.
	ErrNotAvailable = errors.New("store: that cape is not available")
)

// Cape is one row of capes.
type Cape struct {
	ID   int64
	Slug string
	Name string
	// Kind is CapeVanilla or CapeNebula.
	Kind string
	// SHA256 names the file on disk.
	SHA256 [32]byte
	Bytes  int64
	Width  int
	Height int
	// Available is what the owner switches off to hide an entry.
	Available bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// CapeUpload is what one validated cape measured, and what the owner named it.
type CapeUpload struct {
	Slug   string
	Name   string
	Kind   string
	SHA256 [32]byte
	Bytes  int
	Width  int
	Height int
}

// capeColumns is the column list scanCape reads, in this order.
const capeColumns = "c.id, c.slug, c.name, c.kind, c.sha256, c.bytes, c.width, c.height, " +
	"c.available, c.created_at, c.updated_at"

// scanCape reads one cape.
func scanCape(row rowScanner, c *Cape) error {
	var digest []byte
	if err := row.Scan(&c.ID, &c.Slug, &c.Name, &c.Kind, &digest, &c.Bytes,
		&c.Width, &c.Height, &c.Available, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return err
	}
	if len(digest) != len(c.SHA256) {
		return fmt.Errorf("store: cape %d has no sha256", c.ID)
	}
	copy(c.SHA256[:], digest)
	return nil
}

// readCape reads one cape with one condition of this package.
func readCape(ctx context.Context, q queryer, where string, args ...any) (Cape, error) {
	var cape Cape
	row := q.QueryRowContext(ctx, "SELECT "+capeColumns+" FROM capes c WHERE "+where, args...)
	if err := scanCape(row, &cape); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Cape{}, ErrNotFound
		}
		return Cape{}, fmt.Errorf("store: read the cape: %w", err)
	}
	return cape, nil
}

// Capes is the catalog a member may choose from: the available entries only,
// in the order the owner published them.
func (d *DB) Capes(ctx context.Context) ([]Cape, error) {
	return d.capes(ctx, "c.available = TRUE", nil)
}

// AllCapes is the catalog the owner manages, available or not.
func (d *DB) AllCapes(ctx context.Context) ([]Cape, error) {
	return d.capes(ctx, "1 = 1", nil)
}

func (d *DB) capes(ctx context.Context, where string, args []any) ([]Cape, error) {
	rows, err := d.db.QueryContext(ctx,
		"SELECT "+capeColumns+" FROM capes c WHERE "+where+" ORDER BY c.id", args...)
	if err != nil {
		return nil, fmt.Errorf("store: read the cape catalog: %w", err)
	}
	defer rows.Close()

	capes := make([]Cape, 0, 16)
	for rows.Next() {
		var cape Cape
		if err := scanCape(rows, &cape); err != nil {
			return nil, fmt.Errorf("store: read a cape of the catalog: %w", err)
		}
		capes = append(capes, cape)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: read the cape catalog: %w", err)
	}
	return capes, nil
}

// Cape reads one entry by its id.
func (d *DB) Cape(ctx context.Context, id int64) (Cape, error) {
	return readCape(ctx, d.db, "c.id = ?", id)
}

// CreateCape publishes one validated cape, and answers the row. A slug the
// catalog already holds is ErrAlreadyExists, which is what the handler answers
// a 409 with.
func (d *DB) CreateCape(ctx context.Context, upload CapeUpload) (Cape, error) {
	result, err := d.db.ExecContext(ctx,
		`INSERT INTO capes (slug, name, kind, sha256, bytes, width, height)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		upload.Slug, upload.Name, upload.Kind, upload.SHA256[:],
		upload.Bytes, upload.Width, upload.Height)
	if err != nil {
		if isDuplicate(err, "uq_capes_slug") {
			return Cape{}, ErrAlreadyExists
		}
		return Cape{}, fmt.Errorf("store: record the cape: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return Cape{}, fmt.Errorf("store: the cape row has no id: %w", err)
	}
	return d.Cape(ctx, id)
}

// UpdateCape changes the metadata of one entry: its name, its kind and whether
// it is in the catalog. The file and the digest are not touched.
func (d *DB) UpdateCape(ctx context.Context, id int64, name, kind string, available bool) (Cape, error) {
	result, err := d.db.ExecContext(ctx,
		`UPDATE capes SET name = ?, kind = ?, available = ? WHERE id = ?`,
		name, kind, available, id)
	if err != nil {
		return Cape{}, fmt.Errorf("store: update the cape: %w", err)
	}
	if _, err := result.RowsAffected(); err != nil {
		return Cape{}, fmt.Errorf("store: update the cape: %w", err)
	}
	return d.Cape(ctx, id)
}

// DeleteCape removes one entry and clears it from every user in the same
// transaction, so no user keeps a choice that is no longer in the catalog. The
// file stays on disk: another entry may share its digest, and the files are
// content-addressed by design.
func (d *DB) DeleteCape(ctx context.Context, id int64) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin the cape removal: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	result, err := tx.ExecContext(ctx, `DELETE FROM capes WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: remove the cape: %w", err)
	}
	removed, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: remove the cape: %w", err)
	}
	if removed == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET cape_id = NULL WHERE cape_id = ?`, id); err != nil {
		return fmt.Errorf("store: clear the removed cape: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit the cape removal: %w", err)
	}
	return nil
}

// SetCurrentCape makes one available entry the user's cape, and answers
// whether that changed anything.
//
// The user's row is taken first, as a skin upload does, so two choices queue
// rather than race. An entry the owner has taken out of the catalog is refused
// here, on the server: a client cannot choose what the catalog does not offer.
func (d *DB) SetCurrentCape(ctx context.Context, owner, capeID int64) (Cape, bool, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return Cape{}, false, fmt.Errorf("store: begin the cape choice: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var current sql.NullInt64
	row := tx.QueryRowContext(ctx, `SELECT cape_id FROM users WHERE id = ? FOR UPDATE`, owner)
	if err := row.Scan(&current); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Cape{}, false, ErrNotFound
		}
		return Cape{}, false, fmt.Errorf("store: read the current cape: %w", err)
	}
	cape, err := readCape(ctx, tx, "c.id = ?", capeID)
	if err != nil {
		return Cape{}, false, err
	}
	if !cape.Available {
		return Cape{}, false, ErrNotAvailable
	}

	changed := !current.Valid || current.Int64 != cape.ID
	if changed {
		if _, err := tx.ExecContext(ctx,
			`UPDATE users SET cape_id = ? WHERE id = ?`, cape.ID, owner); err != nil {
			return Cape{}, false, fmt.Errorf("store: set the current cape: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return Cape{}, false, fmt.Errorf("store: commit the cape choice: %w", err)
	}
	return cape, changed, nil
}

// ClearCurrentCape takes the user's cape off. It is not an error when there is
// none: the answer is the same "no cape" a second clear would give.
func (d *DB) ClearCurrentCape(ctx context.Context, owner int64) error {
	result, err := d.db.ExecContext(ctx, `UPDATE users SET cape_id = NULL WHERE id = ?`, owner)
	if err != nil {
		return fmt.Errorf("store: clear the current cape: %w", err)
	}
	if _, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("store: clear the current cape: %w", err)
	}
	return nil
}

// CurrentCape is the cape the user shows now, or ErrNotFound.
//
// An entry the owner has taken out of the catalog is not shown: the choice is
// kept, so switching the entry back on restores the cape the user picked, and
// while it is off the answer is the same "no cape" as a user who chose none.
func (d *DB) CurrentCape(ctx context.Context, owner int64) (Cape, error) {
	return readCape(ctx, d.db,
		"c.available = TRUE AND c.id = (SELECT cape_id FROM users WHERE id = ? AND cape_id IS NOT NULL)",
		owner)
}
