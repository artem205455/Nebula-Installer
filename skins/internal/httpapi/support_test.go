package httpapi

// The harness of the HTTP tests: the real handler, the real store, the real skin
// directory and a mock site verifier. The database is a real MySQL, so the
// tests skip locally without SKINS_TEST_DSN and fail in CI without it, exactly
// like the store's integration test.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nebula-client/installer/skins/internal/config"
	"github.com/nebula-client/installer/skins/internal/health"
	"github.com/nebula-client/installer/skins/internal/id"
	"github.com/nebula-client/installer/skins/internal/logx"
	"github.com/nebula-client/installer/skins/internal/ratelimit"
	"github.com/nebula-client/installer/skins/internal/siteauth"
	"github.com/nebula-client/installer/skins/internal/storage"
	"github.com/nebula-client/installer/skins/internal/store"
)

// testDatabase opens the test database and applies the migrations.
func testDatabase(t *testing.T) *store.DB {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("SKINS_TEST_DSN"))
	if dsn == "" {
		if strings.TrimSpace(os.Getenv("SKINS_REQUIRE_DB")) == "1" {
			t.Fatal("SKINS_REQUIRE_DB=1 but SKINS_TEST_DSN is empty: the HTTP tests must run in CI")
		}
		t.Skip("SKINS_TEST_DSN is not set: the HTTP tests need a MySQL server")
	}
	cfg := config.Config{
		DSN:               dsn,
		StorageDir:        t.TempDir(),
		DBMaxOpen:         5,
		DBMaxIdle:         2,
		DBConnMaxLifetime: time.Minute,
		ShutdownTimeout:   time.Second,
	}
	database, err := store.Open(context.Background(), cfg)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := store.Migrate(context.Background(), database); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	// The database outlives one run on the project's own runner: a row of an
	// earlier job is not this test's, and a name it holds would be a duplicate
	// key here. The rows go in the order the foreign keys require, and the
	// migrations are left alone.
	for _, table := range []string{
		"friends", "skin_history", "tokens", "oauth_states", "link_codes", "skins", "users",
	} {
		if _, err := database.SQL().ExecContext(context.Background(), "DELETE FROM "+table); err != nil {
			t.Fatalf("empty %s: %v", table, err)
		}
	}
	return database
}

// testClock is a clock a test moves by hand.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock() *testClock {
	return &testClock{now: time.Now().UTC()}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// siteMock is the site's verifier in a test. It is a _test.go file on purpose:
// nothing in the service can reach it.
type siteMock struct {
	mu       sync.Mutex
	verified siteauth.Verified
	err      error
	calls    int
	sessions []string
}

func (m *siteMock) Verify(_ context.Context, session string) (siteauth.Verified, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	m.sessions = append(m.sessions, session)
	if m.err != nil {
		return siteauth.Verified{}, m.err
	}
	return m.verified, nil
}

func (m *siteMock) set(verified siteauth.Verified) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.verified = verified
}

func (m *siteMock) fail(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.err = err
}

func (m *siteMock) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

// harness is one handler with everything behind it.
type harness struct {
	handler  http.Handler
	database *store.DB
	files    *storage.Store
	clock    *testClock
	site     *siteMock
	logs     *bytes.Buffer
}

// newHarness builds the handler with a mock site verifier and no trusted
// proxy, so a forwarded header is never read.
func newHarness(t *testing.T) *harness {
	t.Helper()
	site := &siteMock{}
	built := newHarnessWith(t, site, nil)
	built.site = site
	return built
}

// newHarnessWithSite builds the handler with the verifier a test chooses.
func newHarnessWithSite(t *testing.T, site siteauth.Provider) *harness {
	t.Helper()
	return newHarnessWith(t, site, nil)
}

// newHarnessWith builds the handler with a verifier and a trusted proxy list:
// nil trusts no proxy, so the peer of the connection is the address counted.
func newHarnessWith(t *testing.T, site siteauth.Provider, trusted []netip.Prefix) *harness {
	t.Helper()
	database := testDatabase(t)
	files, err := storage.Prepare(t.TempDir())
	if err != nil {
		t.Fatalf("storage.Prepare: %v", err)
	}
	clock := newTestClock()
	logs := &bytes.Buffer{}
	handler := New(Config{
		Checks:         health.Checker{Version: "test"},
		Store:          database,
		Files:          files,
		Site:           site,
		Logger:         logx.NewWith(logs, false),
		PublicBaseURL:  "https://skins.example.test",
		SiteURL:        "https://nebula.example.test",
		Owners:         harnessOwners,
		Now:            clock.Now,
		Limiter:        ratelimit.New(clock.Now),
		TrustedProxies: trusted,
	})
	return &harness{
		handler:  handler,
		database: database,
		files:    files,
		clock:    clock,
		logs:     logs,
	}
}

// harnessOwners is the cape catalog's owner list a test chooses. It is empty
// for every other test, so an instance that names no owner refuses every
// administrative call, which is the deployment this service starts with.
var harnessOwners []string

// newHarnessOver builds a second handler over the same database and files.
//
// It is how a test proves the two sides of the catalog: the first handler links
// accounts, and this one names the owner those accounts produced, so the owner
// list is decided exactly as a deployment decides it — from a value the server
// holds, never from anything a client sends.
func newHarnessOver(t *testing.T, base *harness, owners []string) *harness {
	t.Helper()
	logs := &bytes.Buffer{}
	handler := New(Config{
		Checks:         health.Checker{Version: "test"},
		Store:          base.database,
		Files:          base.files,
		Site:           base.site,
		Logger:         logx.NewWith(logs, false),
		PublicBaseURL:  "https://skins.example.test",
		SiteURL:        "https://nebula.example.test",
		Now:            base.clock.Now,
		Limiter:        ratelimit.New(base.clock.Now),
		TrustedProxies: nil,
		Owners:         owners,
	})
	return &harness{
		handler:  handler,
		database: base.database,
		files:    base.files,
		clock:    base.clock,
		logs:     logs,
		site:     base.site,
	}
}

// request sends one request. A string body is JSON, a []byte body is raw bytes
// and anything else is marshalled.
func (h *harness) request(t *testing.T, method, path string, body any, headers map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	switch value := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(value)
	case []byte:
		reader = bytes.NewReader(value)
	default:
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("marshal the body: %v", err)
		}
		reader = bytes.NewReader(encoded)
	}

	request := httptest.NewRequest(method, path, reader)
	if reader != nil {
		if _, ok := headers["Content-Type"]; !ok {
			request.Header.Set("Content-Type", "application/json")
		}
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	h.handler.ServeHTTP(recorder, request)
	return recorder
}

// get is one request without a body.
func (h *harness) get(t *testing.T, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	return h.request(t, http.MethodGet, path, nil, headers)
}

// bearer is the header of one token.
func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

// decodeBody decodes one JSON answer.
func decodeBody[T any](t *testing.T, recorder *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(recorder.Body.Bytes(), &value); err != nil {
		t.Fatalf("the body is not JSON: %v (%s)", err, recorder.Body.String())
	}
	return value
}

// errorCode is the code of one error answer.
func errorCode(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	return decodeBody[errorBody](t, recorder).Error
}

// wantStatus fails when the recorder has another status.
func wantStatus(t *testing.T, recorder *httptest.ResponseRecorder, want int) {
	t.Helper()
	if recorder.Code != want {
		t.Fatalf("status = %d, want %d (%s)", recorder.Code, want, recorder.Body.String())
	}
}

// seedNames counts the accounts a run has seeded, so no two share a name.
var seedNames int

// seedUser inserts one user, with or without a Minecraft link.
//
// The name is this seed's own: the service keeps one account of a type per
// name, and a test that seeds two accounts must not insert one row twice.
func (h *harness) seedUser(t *testing.T, minecraft *id.UUID) store.User {
	t.Helper()
	nebula, err := id.NewUUID()
	if err != nil {
		t.Fatalf("id.NewUUID: %v", err)
	}
	seedNames++
	user, err := h.database.CreateUser(context.Background(), store.User{
		NebulaUUID:  nebula,
		DisplayName: fmt.Sprintf("player-%d", seedNames),
		AccountType: store.AccountMicrosoft,
		Minecraft:   minecraft,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	return user
}

// seedSession issues one token pair for a user.
func (h *harness) seedSession(t *testing.T, userID int64) store.Session {
	t.Helper()
	session, err := h.database.IssueSession(context.Background(), userID)
	if err != nil {
		t.Fatalf("IssueSession: %v", err)
	}
	return session
}

// randomUUID is one random UUID for a test.
func randomUUID(t *testing.T) id.UUID {
	t.Helper()
	uuid, err := id.NewUUID()
	if err != nil {
		t.Fatalf("id.NewUUID: %v", err)
	}
	return uuid
}

// insertAttempt records one linking attempt directly, so a test can make one
// that is already expired: the expiry is the database's, not the clock's.
func (h *harness) insertAttempt(t *testing.T, state, code string, minecraft id.UUID, name string, expiresAt time.Time) {
	t.Helper()
	if _, err := h.database.SQL().Exec(
		`INSERT INTO link_codes (state_hash, code_hash, minecraft_uuid, display_name, return_url, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		id.Hash(state), id.Hash(code), minecraft[:], name,
		"http://127.0.0.1:51234/nebula", expiresAt.UTC()); err != nil {
		t.Fatalf("insert a linking attempt: %v", err)
	}
}

// pngBytes builds one skin, with a colour a test can tell apart and an
// optional transparent arm strip.
func pngBytes(t *testing.T, width, height int, slim bool, seed byte) []byte {
	t.Helper()
	pixels := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			pixels.SetNRGBA(x, y, color.NRGBA{R: seed, G: 0x60, B: 0x90, A: 0xff})
		}
	}
	if slim {
		for y := 20; y <= 31; y++ {
			for x := 54; x <= 55; x++ {
				pixels.SetNRGBA(x, y, color.NRGBA{})
			}
		}
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, pixels); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buffer.Bytes()
}

// upload is one skin upload for one token.
func (h *harness) upload(t *testing.T, token string, model string, body []byte, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	path := "/v1/me/skin"
	if model != "" {
		path += "?model=" + model
	}
	return h.request(t, http.MethodPost, path, body, map[string]string{
		"Authorization": "Bearer " + token,
		"Content-Type":  contentType,
	})
}
