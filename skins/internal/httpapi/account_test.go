package httpapi

import (
	"context"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nebula-client/installer/skins/internal/store"
)

// TestMySkinsIsTheHistory is GET /v1/me/skins: the last skins the caller
// showed, newest first, with the current one marked, and nothing of anybody
// else's.
func TestMySkinsIsTheHistory(t *testing.T) {
	ctx := context.Background()
	harness := newHarness(t)
	user := harness.seedUser(t, nil)
	session := harness.seedSession(t, user.ID)

	first, _, err := harness.database.SetCurrentSkin(ctx, user.ID, store.SkinUpload{
		SHA256: digestOf(t, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
		Bytes:  64, Width: 64, Height: 64, Model: "classic",
	})
	if err != nil {
		t.Fatalf("SetCurrentSkin: %v", err)
	}
	second, _, err := harness.database.SetCurrentSkin(ctx, user.ID, store.SkinUpload{
		SHA256: digestOf(t, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"),
		Bytes:  64, Width: 64, Height: 64, Model: "slim",
	})
	if err != nil {
		t.Fatalf("SetCurrentSkin: %v", err)
	}
	// Another user's skin is not in this history.
	stranger := harness.seedUser(t, nil)
	if _, _, err := harness.database.SetCurrentSkin(ctx, stranger.ID, store.SkinUpload{
		SHA256: digestOf(t, "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"),
		Bytes:  64, Width: 64, Height: 64, Model: "classic",
	}); err != nil {
		t.Fatalf("SetCurrentSkin: %v", err)
	}

	recorder := harness.get(t, "/v1/me/skins", bearer(session.Access))
	wantStatus(t, recorder, http.StatusOK)
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	answer := decodeBody[historyJSON](t, recorder)
	if len(answer.Skins) != 2 {
		t.Fatalf("the history holds %d skins, want 2", len(answer.Skins))
	}
	if answer.Skins[0].SHA256 != hex.EncodeToString(second.SHA256[:]) || !answer.Skins[0].Current {
		t.Fatalf("the first entry is %+v, want the newest and current", answer.Skins[0])
	}
	if answer.Skins[1].SHA256 != hex.EncodeToString(first.SHA256[:]) || answer.Skins[1].Current {
		t.Fatalf("the second entry is %+v, want the older one", answer.Skins[1])
	}
	for _, item := range answer.Skins {
		if item.URL == "" || item.Model == "" || item.Width != 64 {
			t.Fatalf("an entry is incomplete: %+v", item)
		}
	}

	// The history is the caller's own: no token is no history.
	unauthorized := harness.get(t, "/v1/me/skins", nil)
	wantStatus(t, unauthorized, http.StatusUnauthorized)
}

// TestMeRefusesWhatIsNotAnAccessToken is §6.5: one refusal for a missing, a
// wrong and an expired token.
func TestMeRefusesWhatIsNotAnAccessToken(t *testing.T) {
	harness := newHarness(t)
	user := harness.seedUser(t, nil)
	session := harness.seedSession(t, user.ID)

	cases := []struct {
		name    string
		headers map[string]string
	}{
		{"no header", nil},
		{"no scheme", map[string]string{"Authorization": session.Access}},
		{"an empty value", map[string]string{"Authorization": "Bearer "}},
		{"another scheme", map[string]string{"Authorization": "Basic " + session.Access}},
		{"a refresh token", bearer(session.Refresh)},
		{"an unknown token", bearer("nb_at_this-was-never-issued")},
	}
	for _, testCase := range cases {
		recorder := harness.get(t, "/v1/me", testCase.headers)
		wantStatus(t, recorder, http.StatusUnauthorized)
		if code := errorCode(t, recorder); code != "unauthorized" {
			t.Fatalf("%s: error = %q, want unauthorized", testCase.name, code)
		}
	}
}

func TestMeAnswersTheCallersProfile(t *testing.T) {
	harness := newHarness(t)
	user := harness.seedUser(t, nil)
	session := harness.seedSession(t, user.ID)

	recorder := harness.get(t, "/v1/me", bearer(session.Access))
	wantStatus(t, recorder, http.StatusOK)
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	answer := decodeBody[meResponse](t, recorder)
 audit/code-fixes
	// The answer names the account the token belongs to, under the name the
	// harness gave it: the shared database keeps one account of a type per name,
	// so a fixed one would already be taken.

 main
	if answer.User.UUID != user.NebulaUUID.String() || answer.User.Name != user.DisplayName {
		t.Fatalf("unexpected user: %+v", answer.User)
	}
	if answer.User.AccountType != store.AccountMicrosoft || answer.User.Skin != nil {
		t.Fatalf("unexpected user: %+v", answer.User)
	}
	expires, err := time.Parse(time.RFC3339, answer.Tokens.ExpiresAt)
	if err != nil {
		t.Fatalf("expiresAt = %q, which is not RFC 3339: %v", answer.Tokens.ExpiresAt, err)
	}
	if !expires.After(harness.clock.Now()) {
		t.Fatalf("expiresAt = %s, which is not in the future of %s", expires, harness.clock.Now())
	}
}

// TestRefreshRotatesAndReuseRevokes is §7 through the HTTP surface.
func TestRefreshRotatesAndReuseRevokes(t *testing.T) {
	harness := newHarness(t)
	user := harness.seedUser(t, nil)
	session := harness.seedSession(t, user.ID)

	rotated := harness.request(t, http.MethodPost, "/v1/tokens/refresh",
		map[string]any{"refresh": session.Refresh}, nil)
	wantStatus(t, rotated, http.StatusOK)
	first := decodeBody[tokensJSON](t, rotated)
	if first.Access == "" || first.Refresh == "" || first.Access == session.Access {
		t.Fatalf("unexpected pair: %+v", first)
	}
	if first.ExpiresIn <= 0 {
		t.Fatalf("expiresIn = %d", first.ExpiresIn)
	}
	if me := harness.get(t, "/v1/me", bearer(first.Access)); me.Code != http.StatusOK {
		t.Fatalf("the rotated access token is refused: %d (%s)", me.Code, me.Body.String())
	}

	// The old refresh token is reuse, and its family goes with it.
	reused := harness.request(t, http.MethodPost, "/v1/tokens/refresh",
		map[string]any{"refresh": session.Refresh}, nil)
	wantStatus(t, reused, http.StatusUnauthorized)
	if code := errorCode(t, reused); code != "refresh_reused" {
		t.Fatalf("error = %q, want refresh_reused", code)
	}
	if me := harness.get(t, "/v1/me", bearer(first.Access)); me.Code != http.StatusUnauthorized {
		t.Fatalf("after the reuse the access token still works: %d", me.Code)
	}

	// Another login of the same user is untouched, and its logout revokes the
	// family it belongs to.
	fresh := harness.seedSession(t, user.ID)
	loggedOut := harness.request(t, http.MethodPost, "/v1/logout", nil, bearer(fresh.Access))
	wantStatus(t, loggedOut, http.StatusNoContent)
	if loggedOut.Body.Len() != 0 {
		t.Fatalf("the 204 carries a body: %s", loggedOut.Body.String())
	}
	if me := harness.get(t, "/v1/me", bearer(fresh.Access)); me.Code != http.StatusUnauthorized {
		t.Fatalf("the access token survives the logout: %d", me.Code)
	}
	if refreshed := harness.request(t, http.MethodPost, "/v1/tokens/refresh",
		map[string]any{"refresh": fresh.Refresh}, nil); refreshed.Code != http.StatusUnauthorized {
		t.Fatalf("the refresh token survives the logout: %d", refreshed.Code)
	}
}

func TestRefreshRefusesBadBodies(t *testing.T) {
	harness := newHarness(t)
	user := harness.seedUser(t, nil)
	session := harness.seedSession(t, user.ID)

	malformed := harness.request(t, http.MethodPost, "/v1/tokens/refresh", "this is not JSON", nil)
	wantStatus(t, malformed, http.StatusBadRequest)
	if code := errorCode(t, malformed); code != "invalid_request" {
		t.Fatalf("error = %q, want invalid_request", code)
	}

	// A body without the field is an empty refresh token: a refusal, and not
	// a new pair.
	empty := harness.request(t, http.MethodPost, "/v1/tokens/refresh", map[string]any{}, nil)
	wantStatus(t, empty, http.StatusUnauthorized)

	unknown := harness.request(t, http.MethodPost, "/v1/tokens/refresh",
		map[string]any{"refresh": "nb_rt_this-was-never-issued"}, nil)
	wantStatus(t, unknown, http.StatusUnauthorized)

	// The access token of the same login is not a refresh token.
	wrongKind := harness.request(t, http.MethodPost, "/v1/tokens/refresh",
		map[string]any{"refresh": session.Access}, nil)
	wantStatus(t, wrongKind, http.StatusUnauthorized)
}

// TestTheLogCarriesNoToken is §9.9 for the account endpoints: a request log
// line names the route, and never the token.
func TestTheLogCarriesNoToken(t *testing.T) {
	harness := newHarness(t)
	user := harness.seedUser(t, nil)
	session := harness.seedSession(t, user.ID)

	if recorder := harness.get(t, "/v1/me", bearer(session.Access)); recorder.Code != http.StatusOK {
		t.Fatalf("GET /v1/me: %d", recorder.Code)
	}
	rotated := harness.request(t, http.MethodPost, "/v1/tokens/refresh",
		map[string]any{"refresh": session.Refresh}, nil)
	wantStatus(t, rotated, http.StatusOK)
	first := decodeBody[tokensJSON](t, rotated)

	logs := harness.logs.String()
	if logs == "" {
		t.Fatal("the service wrote no log at all")
	}
	for name, secret := range map[string]string{
		"the access token":  session.Access,
		"the refresh token": session.Refresh,
		"the rotated token": first.Access,
	} {
		if strings.Contains(logs, secret) {
			t.Fatalf("the log carries %s", name)
		}
	}
}
