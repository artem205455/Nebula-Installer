package store

// The licence's seats: one seat at a time, and a revocation that refuses the
// next activation and the next ticket. The database is the real one the other
// tests use, so these checks skip locally without SKINS_TEST_DSN.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/nebula-client/installer/skins/internal/id"
)

// licenceUser records one account and grants it a licence with these seats.
func licenceUser(t *testing.T, database *DB, seats int) User {
	t.Helper()
	ctx := context.Background()
	var nebula id.UUID
	if _, err := rand.Read(nebula[:]); err != nil {
		t.Fatalf("crypto/rand: %v", err)
	}
	user, err := database.CreateUser(ctx, User{
		NebulaUUID:  nebula,
		DisplayName: "licensed",
		AccountType: AccountGuest,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := database.SQL().Exec(
		`INSERT INTO licences (user_id, seats) VALUES (?, ?)`, user.ID, seats); err != nil {
		t.Fatalf("grant a licence: %v", err)
	}
	return user
}

// deviceHash is one device's hash, so a test names four of them.
func deviceHash(name string) [32]byte {
	return sha256.Sum256([]byte(name))
}

func TestActivationTakesOneSeatAtATime(t *testing.T) {
	database := newTestDB(t)
	ctx := context.Background()
	user := licenceUser(t, database, 1)

	// Four launchers activate at the same moment, and one seat exists: one
	// of them wins, and the other three are refused. This is what the
	// transaction that counts the seats is for.
	var wait sync.WaitGroup
	results := make([]error, 4)
	for index := 0; index < 4; index++ {
		wait.Add(1)
		go func(position int) {
			defer wait.Done()
			_, results[position] = database.ActivateDevice(ctx, user.ID,
				deviceHash(fmt.Sprintf("device-%d", position)), "a machine")
		}(index)
	}
	wait.Wait()

	activated := 0
	refused := 0
	for _, err := range results {
		switch {
		case err == nil:
			activated++
		case errors.Is(err, ErrSeatLimit):
			refused++
		default:
			t.Fatalf("unexpected activation error: %v", err)
		}
	}
	if activated != 1 || refused != 3 {
		t.Fatalf("activated = %d, refused = %d, want 1 and 3", activated, refused)
	}

	licence, err := database.LicenceByUser(ctx, user.ID)
	if err != nil {
		t.Fatalf("LicenceByUser: %v", err)
	}
	devices, err := database.DevicesOf(ctx, licence.ID)
	if err != nil {
		t.Fatalf("DevicesOf: %v", err)
	}
	if len(devices) != 1 {
		t.Fatalf("%d devices were recorded, want 1", len(devices))
	}
}

func TestRevokingALicenceRefusesTheNextActivationAndTicket(t *testing.T) {
	database := newTestDB(t)
	ctx := context.Background()
	user := licenceUser(t, database, 2)

	first := deviceHash("the laptop")
	if _, err := database.ActivateDevice(ctx, user.ID, first, "the laptop"); err != nil {
		t.Fatalf("ActivateDevice: %v", err)
	}
	// A ticket is issued while the licence is active.
	if _, _, err := database.ActiveDevice(ctx, user.ID, first); err != nil {
		t.Fatalf("ActiveDevice: %v", err)
	}

	if err := database.RevokeLicence(ctx, user.ID); err != nil {
		t.Fatalf("RevokeLicence: %v", err)
	}
	// The device that was activated holds no ticket any more, and a second
	// device cannot take a seat.
	if _, _, err := database.ActiveDevice(ctx, user.ID, first); !errors.Is(err, ErrLicenceRevoked) {
		t.Fatalf("ActiveDevice after revocation = %v, want ErrLicenceRevoked", err)
	}
	if _, err := database.ActivateDevice(ctx, user.ID, deviceHash("another"), "another"); !errors.Is(err, ErrLicenceRevoked) {
		t.Fatalf("ActivateDevice after revocation = %v, want ErrLicenceRevoked", err)
	}
	// A second revocation is not an error the caller cannot explain.
	if err := database.RevokeLicence(ctx, user.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RevokeLicence twice = %v, want ErrNotFound", err)
	}
}

func TestRevokingOneDeviceFreesItsSeatOnly(t *testing.T) {
	database := newTestDB(t)
	ctx := context.Background()
	user := licenceUser(t, database, 1)

	first := deviceHash("the laptop")
	if _, err := database.ActivateDevice(ctx, user.ID, first, "the laptop"); err != nil {
		t.Fatalf("ActivateDevice: %v", err)
	}
	// The seat is taken, so a second device is refused.
	if _, err := database.ActivateDevice(ctx, user.ID, deviceHash("the desktop"), "the desktop"); !errors.Is(err, ErrSeatLimit) {
		t.Fatalf("a second device = %v, want ErrSeatLimit", err)
	}
	// Revoking the seat frees it for the other device.
	if err := database.RevokeDevice(ctx, user.ID, first); err != nil {
		t.Fatalf("RevokeDevice: %v", err)
	}
	if _, err := database.ActivateDevice(ctx, user.ID, deviceHash("the desktop"), "the desktop"); err != nil {
		t.Fatalf("ActivateDevice after a revocation: %v", err)
	}
	// The revoked device gets no ticket back.
	if _, _, err := database.ActiveDevice(ctx, user.ID, first); !errors.Is(err, ErrLicenceRevoked) {
		t.Fatalf("ActiveDevice of a revoked device = %v, want ErrLicenceRevoked", err)
	}
}
