package httpapi

// The licence routes: one seat, a seat limit, a ticket, and a revocation. The
// database is the real one the other tests use, so these checks skip locally
// without SKINS_TEST_DSN and run in CI.

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"net/http"
	"testing"

	"github.com/nebula-client/installer/skins/internal/health"
	"github.com/nebula-client/installer/skins/internal/licence"
	"github.com/nebula-client/installer/skins/internal/logx"
	"github.com/nebula-client/installer/skins/internal/ratelimit"
	"github.com/nebula-client/installer/skins/internal/store"
)

// newLicenceHarness builds a handler that issues tickets with this signer.
func newLicenceHarness(t *testing.T, signer *licence.Signer) *harness {
	t.Helper()
	base := newHarness(t)
	logs := &bytes.Buffer{}
	handler := New(Config{
		Checks:        health.Checker{Version: "test"},
		Store:         base.database,
		Files:         base.files,
		Site:          base.site,
		Logger:        logx.NewWith(logs, false),
		PublicBaseURL: "https://skins.example.test",
		SiteURL:       "https://nebula.example.test",
		Now:           base.clock.Now,
		Limiter:       ratelimit.New(base.clock.Now),
		Licences:      signer,
	})
	return &harness{
		handler:  handler,
		database: base.database,
		files:    base.files,
		clock:    base.clock,
		site:     base.site,
		logs:     logs,
	}
}

// licenceSigner is one signer whose key a test owns.
func licenceSigner(t *testing.T) *licence.Signer {
	t.Helper()
	seed := make([]byte, ed25519.SeedSize)
	for index := range seed {
		seed[index] = 0x2b
	}
	signer, err := licence.NewSigner(base64.StdEncoding.EncodeToString(seed), nil)
	if err != nil {
		t.Fatalf("licence.NewSigner: %v", err)
	}
	return signer
}

func TestLicenceSeatLimitAndTicket(t *testing.T) {
	signer := licenceSigner(t)
	h := newLicenceHarness(t, signer)
	nick := gameNick(t)
	user, session := seedGameUser(t, h, nick, store.AccountMicrosoft)

	// A licence is not an account: before an operator grants one, the route
	// answers that there is none.
	wantStatus(t, h.get(t, "/v1/licence", bearer(session.Access)), http.StatusNotFound)

	// The operator's grant is one row, and one seat.
	if _, err := h.database.SQL().Exec(
		`INSERT INTO licences (user_id, seats) VALUES (?, 1)`, user.ID); err != nil {
		t.Fatalf("grant a licence: %v", err)
	}
	granted := h.get(t, "/v1/licence", bearer(session.Access))
	wantStatus(t, granted, http.StatusOK)
	view := decodeBody[licenceJSON](t, granted)
	if view.Status != store.LicenceActive || view.Seats != 1 || len(view.Devices) != 0 {
		t.Fatalf("unexpected licence: %+v", view)
	}

	first := randomDevice(t)
	activated := h.request(t, http.MethodPost, "/v1/licence/activate",
		map[string]any{"deviceId": first, "name": "the laptop"}, bearer(session.Access))
	wantStatus(t, activated, http.StatusOK)
	if body := decodeBody[activateResponse](t, activated); len(body.Licence.Devices) != 1 {
		t.Fatalf("the activation answered %d devices", len(body.Licence.Devices))
	}

	// The only seat is taken: a second device is a 409, not a silent reuse.
	second := randomDevice(t)
	taken := h.request(t, http.MethodPost, "/v1/licence/activate",
		map[string]any{"deviceId": second}, bearer(session.Access))
	wantStatus(t, taken, http.StatusConflict)
	if code := errorCode(t, taken); code != "seat_limit" {
		t.Fatalf("error = %q, want seat_limit", code)
	}

	// A ticket for the activated device verifies against the public key the
	// launcher embeds, and names the licence and the device.
	issued := h.request(t, http.MethodPost, "/v1/licence/ticket",
		map[string]any{"deviceId": first}, bearer(session.Access))
	wantStatus(t, issued, http.StatusOK)
	answer := decodeBody[ticketResponse](t, issued)
	if answer.Ticket == "" || answer.ExpiresIn <= 0 {
		t.Fatalf("unexpected ticket: %+v", answer)
	}
	parsed, err := licence.Verify(signer.PublicKey(), answer.Ticket, nil)
	if err != nil {
		t.Fatalf("the issued ticket does not verify: %v", err)
	}
	if parsed.Subject != user.NebulaUUID.String() || parsed.Licence == 0 {
		t.Fatalf("unexpected ticket body: %+v", parsed)
	}

	// The public key is public data, and a build reads it without a token.
	key := h.get(t, "/v1/licence/key", nil)
	wantStatus(t, key, http.StatusOK)
	if decodeBody[map[string]string](t, key)["key"] != signer.PublicKey() {
		t.Fatalf("the key route answered another key")
	}

	// A revoked device holds no seat and gets no ticket.
	wantStatus(t, h.request(t, http.MethodPost, "/v1/licence/revoke",
		map[string]any{"deviceId": first}, bearer(session.Access)), http.StatusNoContent)
	revoked := h.request(t, http.MethodPost, "/v1/licence/ticket",
		map[string]any{"deviceId": first}, bearer(session.Access))
	wantStatus(t, revoked, http.StatusForbidden)
	if code := errorCode(t, revoked); code != "licence_revoked" {
		t.Fatalf("error = %q, want licence_revoked", code)
	}

	// The licence itself can be revoked, and the row says so afterwards.
	wantStatus(t, h.request(t, http.MethodDelete, "/v1/licence", nil,
		bearer(session.Access)), http.StatusNoContent)
	after := h.get(t, "/v1/licence", bearer(session.Access))
	wantStatus(t, after, http.StatusOK)
	if view := decodeBody[licenceJSON](t, after); view.Status != store.LicenceRevoked {
		t.Fatalf("the licence is %q after the revocation", view.Status)
	}
}

func TestLicenceRoutesRefuseAnotherAccount(t *testing.T) {
	h := newLicenceHarness(t, licenceSigner(t))
	nick := gameNick(t)
	owner, _ := seedGameUser(t, h, nick, store.AccountMicrosoft)
	_, other := seedGameUser(t, h, gameNick(t), store.AccountMicrosoft)

	if _, err := h.database.SQL().Exec(
		`INSERT INTO licences (user_id, seats) VALUES (?, 2)`, owner.ID); err != nil {
		t.Fatalf("grant a licence: %v", err)
	}
	device := randomDevice(t)
	wantStatus(t, h.request(t, http.MethodPost, "/v1/licence/activate",
		map[string]any{"deviceId": device}, bearer(other.Access)), http.StatusNotFound)

	// A device of somebody else's licence is not a device this caller can
	// revoke, and the answer does not say whether it exists.
	wantStatus(t, h.request(t, http.MethodPost, "/v1/licence/revoke",
		map[string]any{"deviceId": device}, bearer(other.Access)), http.StatusNotFound)
}

// randomDevice is one identifier a launcher generates: a UUID, which is longer
// than the minimum the route accepts.
func randomDevice(t *testing.T) string {
	t.Helper()
	return randomUUID(t).String()
}
