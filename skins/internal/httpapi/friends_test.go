package httpapi

// The friends list at the HTTP surface: the token it needs, the methods each
// route serves, the lifecycle the launcher runs, and the concurrency of two
// adds of one name. Every answer is the caller's own list, so the launcher
// shows one document and never reconciles a value with what it had.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/nebula-client/installer/skins/internal/health"
	"github.com/nebula-client/installer/skins/internal/id"
	"github.com/nebula-client/installer/skins/internal/secret"
	"github.com/nebula-client/installer/skins/internal/store"
)

// namedAccount inserts one Nebula Account and issues its session, which is the
// identity a friends list belongs to.
func (h *harness) namedAccount(t *testing.T, nick string) (store.User, store.Session) {
	t.Helper()
	uuid, err := id.NewUUID()
	if err != nil {
		t.Fatalf("id.NewUUID: %v", err)
	}
	hash, err := secret.Hash("correct horse " + nick)
	if err != nil {
		t.Fatalf("secret.Hash: %v", err)
	}
	user, err := h.database.CreateRegisteredAccount(context.Background(), uuid,
		id.OfflineUUID(nick), nick, hash)
	if err != nil {
		t.Fatalf("CreateRegisteredAccount(%q): %v", nick, err)
	}
	return user, h.seedSession(t, user.ID)
}

// bare sends one request to a handler that has no database behind it.
func bare(handler http.Handler, method, path string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(method, path, nil))
	return recorder
}

// TestFriendsNeedAToken: every friends route proves the caller before it reads
// or writes anything, so a request without a token touches no list.
func TestFriendsNeedAToken(t *testing.T) {
	handler := newBare(health.Checker{})
	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/v1/friends"},
		{http.MethodPost, "/v1/friends"},
		{http.MethodDelete, "/v1/friends/somebody"},
	}
	for _, testCase := range cases {
		recorder := bare(handler, testCase.method, testCase.path)
		wantStatus(t, recorder, http.StatusUnauthorized)
		if code := errorCode(t, recorder); code != "unauthorized" {
			t.Fatalf("%s %s: error = %q, want unauthorized", testCase.method, testCase.path, code)
		}
		if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("%s %s: Cache-Control = %q, want no-store", testCase.method, testCase.path, got)
		}
	}
}

// TestFriendsRefuseTheWrongMethod is §6.6 on the new routes: the answer names
// the methods the route serves.
func TestFriendsRefuseTheWrongMethod(t *testing.T) {
	handler := newBare(health.Checker{})
	cases := []struct {
		method string
		path   string
		allow  string
	}{
		{http.MethodPatch, "/v1/friends", "GET, POST"},
		{http.MethodGet, "/v1/friends/somebody", "DELETE"},
	}
	for _, testCase := range cases {
		recorder := bare(handler, testCase.method, testCase.path)
		wantStatus(t, recorder, http.StatusMethodNotAllowed)
		if got := recorder.Header().Get("Allow"); got != testCase.allow {
			t.Fatalf("%s %s: Allow = %q, want %q", testCase.method, testCase.path, got, testCase.allow)
		}
	}
}

// TestTheFriendsLifecycle is the launcher's own flow: one adds, both follow,
// one removes, and the list is the caller's own at every step.
func TestTheFriendsLifecycle(t *testing.T) {
	harness := newHarness(t)
	_, sessionA := harness.namedAccount(t, "lifecycle-a")
	_, sessionB := harness.namedAccount(t, "lifecycle-b")

	empty := harness.get(t, "/v1/friends", bearer(sessionA.Access))
	wantStatus(t, empty, http.StatusOK)
	if list := decodeBody[friendsJSON](t, empty); len(list.Friends) != 0 {
		t.Fatalf("a new account's list is %+v, want empty", list.Friends)
	}

	added := harness.request(t, http.MethodPost, "/v1/friends",
		map[string]any{"nick": "lifecycle-b"}, bearer(sessionA.Access))
	wantStatus(t, added, http.StatusOK)
	list := decodeBody[friendsJSON](t, added)
	if len(list.Friends) != 1 {
		t.Fatalf("the list is %+v, want one player", list.Friends)
	}
	friend := list.Friends[0]
	if friend.Name != "lifecycle-b" || friend.Mutual || !friend.Online || friend.Since == "" {
		t.Fatalf("the entry is %+v, want a followed player with a live session", friend)
	}
	if friend.UUID == "" {
		t.Fatal("the entry carries no UUID for its avatar")
	}

	if recorder := harness.request(t, http.MethodPost, "/v1/friends",
		map[string]any{"nick": "lifecycle-a"}, bearer(sessionB.Access)); recorder.Code != http.StatusOK {
		t.Fatalf("B adding A = %d (%s)", recorder.Code, recorder.Body.String())
	}
	after := decodeBody[friendsJSON](t, harness.get(t, "/v1/friends", bearer(sessionA.Access)))
	if len(after.Friends) != 1 || !after.Friends[0].Mutual {
		t.Fatalf("the list is %+v, want one mutual friend", after.Friends)
	}

	removed := harness.request(t, http.MethodDelete, "/v1/friends/lifecycle-b", nil,
		bearer(sessionA.Access))
	wantStatus(t, removed, http.StatusOK)
	if left := decodeBody[friendsJSON](t, removed); len(left.Friends) != 0 {
		t.Fatalf("the list is %+v, want empty", left.Friends)
	}
	// B's own row is still there: only the caller's row was removed.
	theirs := decodeBody[friendsJSON](t, harness.get(t, "/v1/friends", bearer(sessionB.Access)))
	if len(theirs.Friends) != 1 || theirs.Friends[0].Mutual {
		t.Fatalf("B's list is %+v, want A and no mutual follow", theirs.Friends)
	}
	if again := harness.request(t, http.MethodDelete, "/v1/friends/lifecycle-b", nil,
		bearer(sessionA.Access)); again.Code != http.StatusNotFound {
		t.Fatalf("the second removal = %d, want 404", again.Code)
	}
}

func TestFriendsAddRefusesTheOwnAccount(t *testing.T) {
	harness := newHarness(t)
	_, session := harness.namedAccount(t, "own-account")
	recorder := harness.request(t, http.MethodPost, "/v1/friends",
		map[string]any{"nick": "own-account"}, bearer(session.Access))
	wantStatus(t, recorder, http.StatusBadRequest)
	if code := errorCode(t, recorder); code != "own_account" {
		t.Fatalf("error = %q, want own_account", code)
	}
}

func TestFriendsAddRefusesAnUnknownName(t *testing.T) {
	harness := newHarness(t)
	_, session := harness.namedAccount(t, "unknown-add")
	recorder := harness.request(t, http.MethodPost, "/v1/friends",
		map[string]any{"nick": "nobody-here"}, bearer(session.Access))
	wantStatus(t, recorder, http.StatusNotFound)
	if code := errorCode(t, recorder); code != "not_found" {
		t.Fatalf("error = %q, want not_found", code)
	}
}

func TestFriendsRefuseAMalformedBody(t *testing.T) {
	harness := newHarness(t)
	_, session := harness.namedAccount(t, "malformed-body")
	recorder := harness.request(t, http.MethodPost, "/v1/friends", "{not json",
		bearer(session.Access))
	wantStatus(t, recorder, http.StatusBadRequest)
	if code := errorCode(t, recorder); code != "invalid_request" {
		t.Fatalf("error = %q, want invalid_request", code)
	}
}

// TestTwoAddsOfOneNameMakeOneFriend is the race at the HTTP surface: two adds
// of one name arrive at once, both answer, and the table holds one row.
func TestTwoAddsOfOneNameMakeOneFriend(t *testing.T) {
	harness := newHarness(t)
	a, sessionA := harness.namedAccount(t, "race-a")
	harness.namedAccount(t, "race-b")

	var wait sync.WaitGroup
	statuses := make([]int, 2)
	for i := 0; i < 2; i++ {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			recorder := harness.request(t, http.MethodPost, "/v1/friends",
				map[string]any{"nick": "race-b"}, bearer(sessionA.Access))
			statuses[index] = recorder.Code
		}(i)
	}
	wait.Wait()
	for i, status := range statuses {
		if status != http.StatusOK {
			t.Fatalf("add %d = %d, want 200", i, status)
		}
	}
	var rows int
	if err := harness.database.SQL().QueryRow(
		`SELECT COUNT(*) FROM friends WHERE user_id = ?`, a.ID).Scan(&rows); err != nil {
		t.Fatalf("count the rows: %v", err)
	}
	if rows != 1 {
		t.Fatalf("the table holds %d rows, want 1", rows)
	}
}
