package httpapi

// The Nebula licence of docs/LICENCE-SERVICE.md: the seats a player's devices
// hold, the ticket a launch is verified with, and the refusals in between.
//
// A licence is never an account: the bearer token proves who the player is,
// and the licence row is what an operator granted that account afterwards. A
// ticket is issued only when the licence is active and the device is one of its
// seats, it lives for five minutes, and it is signed with a key only this
// deployment holds — the launcher verifies the signature and needs no second
// request to start the game.
//
// Three refusals are the whole security of this file: a licence this player
// does not hold is a 404, a licence or a device that is revoked is a 403, and a
// seat that is taken is a 409. No handler here reads a device of somebody
// else's licence, because every read is by the caller's own user id.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"

	"github.com/nebula-client/installer/skins/internal/licence"
	"github.com/nebula-client/installer/skins/internal/store"
)

const (
	minDeviceID   = 16
	maxDeviceID   = 128
	maxDeviceName = 64
)

// licenceDeviceJSON is one seat of a licence.
type licenceDeviceJSON struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	ActivatedAt string `json:"activatedAt"`
	LastSeenAt  string `json:"lastSeenAt,omitempty"`
	RevokedAt   string `json:"revokedAt,omitempty"`
}

// licenceJSON is the body of GET /v1/licence.
type licenceJSON struct {
	// Status is active or revoked.
	Status string `json:"status"`
	// Seats is what the licence carries.
	Seats int `json:"seats"`
	// Devices are the rows of the seats, revoked ones included.
	Devices []licenceDeviceJSON `json:"devices"`
}

// deviceRequest is the body of activate, revoke and ticket.
type deviceRequest struct {
	DeviceID string `json:"deviceId"`
	Name     string `json:"name"`
}

// activateResponse is the answer of POST /v1/licence/activate.
type activateResponse struct {
	// Licence is the licence after the activation.
	Licence licenceJSON `json:"licence"`
	// Device is the seat that was taken, or refreshed.
	Device licenceDeviceJSON `json:"device"`
}

// ticketResponse is the answer of POST /v1/licence/ticket.
type ticketResponse struct {
	Ticket    string `json:"ticket"`
	ExpiresIn int    `json:"expiresIn"`
}

// handleLicence answers GET /v1/licence: the caller's licence and its seats,
// and DELETE /v1/licence: the caller gives up the licence itself.
func (s *Server) handleLicence(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete {
		s.revokeLicence(w, r)
		return
	}
	if !allowed(w, r, http.MethodGet) {
		return
	}
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	licenceRow, err := s.db.LicenceByUser(r.Context(), auth.User.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "licence_not_found",
				"this account holds no Nebula licence")
			return
		}
		s.fail(w, r, err)
		return
	}
	devices, err := s.db.DevicesOf(r.Context(), licenceRow.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, licenceView(licenceRow, devices))
}

// revokeLicence answers DELETE /v1/licence: the licence is revoked with every
// seat of it, and no ticket is issued for it afterwards.
func (s *Server) revokeLicence(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	if !s.allow(w, "licence:"+auth.User.NebulaUUID.String(), ruleAuth, 1) {
		return
	}
	if err := s.db.RevokeLicence(r.Context(), auth.User.ID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "licence_not_found",
				"this account holds no Nebula licence")
			return
		}
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// handleLicenceActivate answers POST /v1/licence/activate: one device takes a
// seat of the caller's licence, or its own seat again.
func (s *Server) handleLicenceActivate(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodPost) {
		return
	}
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	if !s.allow(w, "licence:"+auth.User.NebulaUUID.String(), ruleAuth, 1) {
		return
	}
	hash, name, ok := s.deviceBody(w, r)
	if !ok {
		return
	}

	device, err := s.db.ActivateDevice(r.Context(), auth.User.ID, hash, name)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "licence_not_found",
				"this account holds no Nebula licence")
		case errors.Is(err, store.ErrLicenceRevoked):
			writeError(w, http.StatusForbidden, "licence_revoked",
				"this licence is revoked")
		case errors.Is(err, store.ErrSeatLimit):
			writeError(w, http.StatusConflict, "seat_limit",
				"every seat of this licence is taken; revoke a device first")
		default:
			s.fail(w, r, err)
		}
		return
	}
	licenceRow, err := s.db.LicenceByUser(r.Context(), auth.User.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	devices, err := s.db.DevicesOf(r.Context(), licenceRow.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, activateResponse{
		Licence: licenceView(licenceRow, devices),
		Device:  deviceView(device),
	})
}

// handleLicenceRevoke answers POST /v1/licence/revoke: one device of the
// caller's own licence stops being a seat.
func (s *Server) handleLicenceRevoke(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodPost) {
		return
	}
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	if !s.allow(w, "licence:"+auth.User.NebulaUUID.String(), ruleAuth, 1) {
		return
	}
	hash, _, ok := s.deviceBody(w, r)
	if !ok {
		return
	}
	if err := s.db.RevokeDevice(r.Context(), auth.User.ID, hash); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			// A device of somebody else's licence is not a device this
			// caller can name, so it is the same 404 as one that is gone.
			writeError(w, http.StatusNotFound, "device_not_found",
				"this account has no such device")
			return
		}
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// handleLicenceTicket answers POST /v1/licence/ticket: the short-lived proof
// the launcher verifies before it starts the client.
func (s *Server) handleLicenceTicket(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodPost) {
		return
	}
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	if !s.allow(w, "licence:"+auth.User.NebulaUUID.String(), ruleAuth, 1) {
		return
	}
	hash, _, ok := s.deviceBody(w, r)
	if !ok {
		return
	}

	licenceRow, _, err := s.db.ActiveDevice(r.Context(), auth.User.ID, hash)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "device_not_found",
				"this device is not one of this licence's seats")
		case errors.Is(err, store.ErrLicenceRevoked):
			writeError(w, http.StatusForbidden, "licence_revoked",
				"this licence or this device is revoked")
		default:
			s.fail(w, r, err)
		}
		return
	}
	ticket, expiresIn, err := s.licences.Issue(auth.User.NebulaUUID.String(),
		hex.EncodeToString(hash[:]), licenceRow.ID)
	if err != nil {
		if errors.Is(err, licence.ErrUnavailable) {
			writeError(w, http.StatusServiceUnavailable, "licence_unavailable",
				"this service does not issue licence tickets")
			return
		}
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, ticketResponse{Ticket: ticket, ExpiresIn: expiresIn})
}

// handleLicenceKey answers GET /v1/licence/key: the public key a build embeds
// to verify a ticket. It is public data, and it is a refusal when this
// deployment issues no ticket.
func (s *Server) handleLicenceKey(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodGet) {
		return
	}
	public := s.licences.PublicKey()
	if public == "" {
		writeError(w, http.StatusServiceUnavailable, "licence_unavailable",
			"this service does not issue licence tickets")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	writeJSON(w, http.StatusOK, map[string]string{"key": public})
}

// deviceBody reads and validates one device identifier and name.
func (s *Server) deviceBody(w http.ResponseWriter, r *http.Request) ([32]byte, string, bool) {
	var request deviceRequest
	if !decodeJSON(w, r, maxJSONBody, &request) {
		return [32]byte{}, "", false
	}
	id := strings.TrimSpace(request.DeviceID)
	if len(id) < minDeviceID || len(id) > maxDeviceID {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"deviceId must be 16 to 128 characters")
		return [32]byte{}, "", false
	}
	for index := 0; index < len(id); index++ {
		character := id[index]
		safe := (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') ||
			character == '-' || character == '_' || character == '.' || character == ':'
		if !safe {
			writeError(w, http.StatusBadRequest, "invalid_request",
				"deviceId carries a character that is not allowed")
			return [32]byte{}, "", false
		}
	}
	name := strings.TrimSpace(request.Name)
	if name == "" {
		name = "a device"
	}
	if len(name) > maxDeviceName {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"the device name is longer than 64 characters")
		return [32]byte{}, "", false
	}
	for index := 0; index < len(name); index++ {
		if name[index] < 0x20 || name[index] > 0x7e {
			writeError(w, http.StatusBadRequest, "invalid_request",
				"the device name is not printable ASCII")
			return [32]byte{}, "", false
		}
	}
	return sha256.Sum256([]byte(id)), name, true
}

// licenceView renders one licence and its devices.
func licenceView(row store.Licence, devices []store.Device) licenceJSON {
	view := licenceJSON{
		Status:  row.Status,
		Seats:   row.Seats,
		Devices: make([]licenceDeviceJSON, 0, len(devices)),
	}
	for _, device := range devices {
		view.Devices = append(view.Devices, deviceView(device))
	}
	return view
}

// deviceView renders one seat.
func deviceView(device store.Device) licenceDeviceJSON {
	view := licenceDeviceJSON{
		ID:          device.ID,
		Name:        device.Name,
		ActivatedAt: formatTime(device.ActivatedAt),
	}
	if device.LastSeenAt != nil {
		view.LastSeenAt = formatTime(*device.LastSeenAt)
	}
	if device.RevokedAt != nil {
		view.RevokedAt = formatTime(*device.RevokedAt)
	}
	return view
}
