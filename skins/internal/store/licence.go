package store

// The licence of docs/LICENCE-SERVICE.md: one licence per Nebula account, its
// seats, and the devices that hold them.
//
// A licence is not an account: a link to the game's own account proves who a
// player is, and a licence is the row an operator granted afterwards. A device
// is one activation, keyed by the hash of the identifier the launcher
// generated, so nothing the launcher holds is stored here in the clear.
//
// The reads and writes are bounded: the seats are checked inside the
// transaction that inserts the device, so two launchers activating at the same
// moment cannot both take the last seat.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const (
	// LicenceActive may be activated and may issue a ticket.
	LicenceActive = "active"
	// LicenceRevoked refuses both, and nothing is deleted.
	LicenceRevoked = "revoked"
	// MaxSeats is what one licence can carry: a number this service can
	// answer in one row, and a typo in a grant stops at it.
	MaxSeats = 32
)

// ErrSeatLimit is an activation with every seat taken.
var ErrSeatLimit = errors.New("store: every seat of this licence is taken")

// ErrLicenceRevoked is an activation or a ticket for a licence that is
// revoked.
var ErrLicenceRevoked = errors.New("store: that licence is revoked")

// Licence is one row of licences.
type Licence struct {
	ID        int64
	UserID    int64
	Status    string
	Seats     int
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Active reports whether this licence may be activated and may issue a ticket.
func (l Licence) Active() bool {
	return l.Status == LicenceActive
}

// Device is one activated device of a licence.
type Device struct {
	ID          int64
	Name        string
	ActivatedAt time.Time
	LastSeenAt  *time.Time
	RevokedAt   *time.Time
}

// Active reports whether this device may launch.
func (d Device) Active() bool {
	return d.RevokedAt == nil
}

// LicenceByUser reads one user's licence.
func (d *DB) LicenceByUser(ctx context.Context, userID int64) (Licence, error) {
	var licence Licence
	row := d.db.QueryRowContext(ctx,
		`SELECT id, user_id, status, seats, created_at, updated_at
		 FROM licences WHERE user_id = ?`, userID)
	if err := row.Scan(&licence.ID, &licence.UserID, &licence.Status, &licence.Seats,
		&licence.CreatedAt, &licence.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Licence{}, ErrNotFound
		}
		return Licence{}, fmt.Errorf("store: read the licence: %w", err)
	}
	return licence, nil
}

// DevicesOf reads the devices of one licence, newest first.
func (d *DB) DevicesOf(ctx context.Context, licenceID int64) ([]Device, error) {
	rows, err := d.db.QueryContext(ctx,
		`SELECT id, name, activated_at, last_seen_at, revoked_at
		 FROM licence_devices WHERE licence_id = ? ORDER BY activated_at DESC, id DESC`, licenceID)
	if err != nil {
		return nil, fmt.Errorf("store: read the licence's devices: %w", err)
	}
	defer rows.Close()
	devices := make([]Device, 0, 4)
	for rows.Next() {
		var device Device
		if err := scanDevice(rows, &device); err != nil {
			return nil, fmt.Errorf("store: read the licence's devices: %w", err)
		}
		devices = append(devices, device)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: read the licence's devices: %w", err)
	}
	return devices, nil
}

// scanDevice reads one row of licence_devices.
func scanDevice(row rowScanner, device *Device) error {
	var lastSeen, revoked sql.NullTime
	if err := row.Scan(&device.ID, &device.Name, &device.ActivatedAt, &lastSeen, &revoked); err != nil {
		return err
	}
	if lastSeen.Valid {
		value := lastSeen.Time
		device.LastSeenAt = &value
	}
	if revoked.Valid {
		value := revoked.Time
		device.RevokedAt = &value
	}
	return nil
}

// ActivateDevice records one device on one user's licence.
//
// The licence row is locked and the active devices are counted inside the
// same transaction: two launchers activating at once cannot both take the last
// seat. A device that was revoked before its own seat again, which is what a
// reinstall is; a licence that is revoked refuses every activation.
func (d *DB) ActivateDevice(ctx context.Context, userID int64, hash [32]byte, name string) (Device, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return Device{}, fmt.Errorf("store: begin the activation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var licenceID int64
	var status string
	var seats int
	row := tx.QueryRowContext(ctx,
		`SELECT id, status, seats FROM licences WHERE user_id = ? FOR UPDATE`, userID)
	if err := row.Scan(&licenceID, &status, &seats); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Device{}, ErrNotFound
		}
		return Device{}, fmt.Errorf("store: read the licence: %w", err)
	}
	if status != LicenceActive {
		return Device{}, ErrLicenceRevoked
	}

	var deviceID int64
	var revoked sql.NullTime
	existing := tx.QueryRowContext(ctx,
		`SELECT id, revoked_at FROM licence_devices WHERE licence_id = ? AND device_hash = ?`,
		licenceID, hash[:])
	if err := existing.Scan(&deviceID, &revoked); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Device{}, fmt.Errorf("store: read the device: %w", err)
	}

	active := 0
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM licence_devices WHERE licence_id = ? AND revoked_at IS NULL`,
		licenceID).Scan(&active); err != nil {
		return Device{}, fmt.Errorf("store: count the devices: %w", err)
	}

	switch {
	case deviceID == 0:
		if active >= seats {
			return Device{}, ErrSeatLimit
		}
		result, err := tx.ExecContext(ctx,
			`INSERT INTO licence_devices (licence_id, device_hash, name, last_seen_at)
			 VALUES (?, ?, ?, NOW())`, licenceID, hash[:], name)
		if err != nil {
			return Device{}, fmt.Errorf("store: record the device: %w", err)
		}
		if deviceID, err = result.LastInsertId(); err != nil {
			return Device{}, fmt.Errorf("store: the device has no id: %w", err)
		}
	case !revoked.Valid:
		if _, err := tx.ExecContext(ctx,
			`UPDATE licence_devices SET name = ?, last_seen_at = NOW() WHERE id = ?`,
			name, deviceID); err != nil {
			return Device{}, fmt.Errorf("store: update the device: %w", err)
		}
	default:
		// A revoked device that is activated again takes a free seat: the
		// count above already excludes it, so it is the same rule.
		if active >= seats {
			return Device{}, ErrSeatLimit
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE licence_devices SET revoked_at = NULL, name = ?, last_seen_at = NOW()
			 WHERE id = ?`, name, deviceID); err != nil {
			return Device{}, fmt.Errorf("store: reactivate the device: %w", err)
		}
	}

	device, err := readDevice(ctx, tx, deviceID)
	if err != nil {
		return Device{}, err
	}
	if err := tx.Commit(); err != nil {
		return Device{}, fmt.Errorf("store: commit the activation: %w", err)
	}
	return device, nil
}

// readDevice reads one device by its row id.
func readDevice(ctx context.Context, q queryer, deviceID int64) (Device, error) {
	var device Device
	row := q.QueryRowContext(ctx,
		`SELECT id, name, activated_at, last_seen_at, revoked_at
		 FROM licence_devices WHERE id = ?`, deviceID)
	if err := scanDevice(row, &device); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Device{}, ErrNotFound
		}
		return Device{}, fmt.Errorf("store: read the device: %w", err)
	}
	return device, nil
}

// ActiveDevice reads the licence and the device a ticket is asked for.
//
// The device must be one of the licence's seats and must not be revoked, and
// the licence itself must be active: a ticket is issued for nothing else. The
// device's last_seen_at is stamped here, so the operator sees when a seat was
// last used.
func (d *DB) ActiveDevice(ctx context.Context, userID int64, hash [32]byte) (Licence, Device, error) {
	var licence Licence
	var device Device
	var lastSeen, revoked sql.NullTime
	row := d.db.QueryRowContext(ctx,
		`SELECT l.id, l.user_id, l.status, l.seats, l.created_at, l.updated_at,
		        d.id, d.name, d.activated_at, d.last_seen_at, d.revoked_at
		 FROM licences l JOIN licence_devices d ON d.licence_id = l.id
		 WHERE l.user_id = ? AND d.device_hash = ?`, userID, hash[:])
	if err := row.Scan(&licence.ID, &licence.UserID, &licence.Status, &licence.Seats,
		&licence.CreatedAt, &licence.UpdatedAt,
		&device.ID, &device.Name, &device.ActivatedAt, &lastSeen, &revoked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Licence{}, Device{}, ErrNotFound
		}
		return Licence{}, Device{}, fmt.Errorf("store: read the licensed device: %w", err)
	}
	if lastSeen.Valid {
		value := lastSeen.Time
		device.LastSeenAt = &value
	}
	if revoked.Valid {
		value := revoked.Time
		device.RevokedAt = &value
	}
	if !licence.Active() {
		return Licence{}, Device{}, ErrLicenceRevoked
	}
	if !device.Active() {
		return Licence{}, Device{}, ErrLicenceRevoked
	}
	if _, err := d.db.ExecContext(ctx,
		`UPDATE licence_devices SET last_seen_at = NOW() WHERE id = ?`, device.ID); err != nil {
		return Licence{}, Device{}, fmt.Errorf("store: stamp the device: %w", err)
	}
	return licence, device, nil
}

// RevokeLicence revokes a licence with all its seats.
//
// It is the operator's action, and it is not the same as revoking a device: a
// revoked licence refuses every activation and every ticket, so a machine that
// is still activated stops launching at its next ticket.
func (d *DB) RevokeLicence(ctx context.Context, userID int64) error {
	result, err := d.db.ExecContext(ctx,
		`UPDATE licences SET status = ? WHERE user_id = ? AND status = ?`,
		LicenceRevoked, userID, LicenceActive)
	if err != nil {
		return fmt.Errorf("store: revoke the licence: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: revoke the licence: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// RevokeDevice revokes one seat. A device that is already revoked, or one this
// user's licence does not hold, is ErrNotFound, so a caller cannot revoke a
// seat of an account it does not own.
func (d *DB) RevokeDevice(ctx context.Context, userID int64, hash [32]byte) error {
	result, err := d.db.ExecContext(ctx,
		`UPDATE licence_devices d JOIN licences l ON l.id = d.licence_id
		 SET d.revoked_at = NOW()
		 WHERE l.user_id = ? AND d.device_hash = ? AND d.revoked_at IS NULL`, userID, hash[:])
	if err != nil {
		return fmt.Errorf("store: revoke the device: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: revoke the device: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}
