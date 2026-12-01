package httpapi

// The game's own cosmetics route: one Minecraft name, and the skin and cape of
// the account that holds it. The database is the real one the other tests use,
// so these checks skip locally without SKINS_TEST_DSN and run in CI.

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/nebula-client/installer/skins/internal/store"
)

// gameNick is a Minecraft name no earlier run of a test can hold. The test
// database is shared, so a fixed name would be two rows on the second run —
// which is a 409, not the answer under test.
func gameNick(t *testing.T) string {
	t.Helper()
	hex := strings.Replace(randomUUID(t).String(), "-", "", -1)
	return "n" + hex[:12]
}

// seedGameUser records one Microsoft account under one Minecraft name, and
// issues it a token pair.
func seedGameUser(t *testing.T, h *harness, nick string, accountType string) (store.User, store.Session) {
	t.Helper()
	minecraft := randomUUID(t)
	user, err := h.database.CreateUser(context.Background(), store.User{
		NebulaUUID:  randomUUID(t),
		DisplayName: nick,
		AccountType: accountType,
		Minecraft:   &minecraft,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	return user, h.seedSession(t, user.ID)
}

func TestGameCosmeticsAnswersTheChosenProfile(t *testing.T) {
	h := newHarness(t)
	nick := gameNick(t)
	user, session := seedGameUser(t, h, nick, store.AccountMicrosoft)

	// One skin, uploaded by the account, is what the profile shows.
	skin := pngBytes(t, 64, 64, true, 0x31)
	wantStatus(t, h.upload(t, session.Access, "slim", skin, "image/png"), http.StatusOK)

	resp := h.get(t, "/client/cosmetics?nick="+nick, nil)
	wantStatus(t, resp, http.StatusOK)
	body := decodeBody[gameCosmeticsJSON](t, resp)

	if body.Nick != nick {
		t.Fatalf("nick = %q, want %q", body.Nick, nick)
	}
	if want := "https://skins.example.test/v1/users/" + user.NebulaUUID.String() + "/skin.png"; body.SkinURL != want {
		t.Fatalf("skin_url = %q, want %q", body.SkinURL, want)
	}
	if body.SkinModel != "slim" {
		t.Fatalf("skin_model = %q, want slim", body.SkinModel)
	}
	if len(body.SkinSHA256) != 64 {
		t.Fatalf("skin_sha256 = %q, want one SHA-256", body.SkinSHA256)
	}
	// A cape is the catalog's entry, and this account chose none.
	if body.CapeURL != "" || body.CapeKind != "" {
		t.Fatalf("cape_url = %q, cape_kind = %q, want no cape", body.CapeURL, body.CapeKind)
	}

	// The answer is never held without a check: it must be revalidated.
	if got := resp.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache", got)
	}
	etag := resp.Header().Get("ETag")
	if etag == "" {
		t.Fatal("the answer carries no ETag: a client could not revalidate it")
	}
	if body.Version == "" {
		t.Fatal("the answer carries no version")
	}

	// The same answer with the ETag a client holds is a 304, and no body.
	again := h.get(t, "/client/cosmetics?nick="+nick, map[string]string{"If-None-Match": etag})
	wantStatus(t, again, http.StatusNotModified)
	if again.Body.Len() != 0 {
		t.Fatalf("a 304 carries a body: %s", again.Body.String())
	}

	// A changed skin is a changed answer: the whole point of the route is
	// that the Dashboard takes effect, so a new skin must not answer 304.
	changed := pngBytes(t, 64, 64, false, 0x32)
	wantStatus(t, h.upload(t, session.Access, "classic", changed, "image/png"), http.StatusOK)
	label := h.get(t, "/client/cosmetics?nick="+nick, map[string]string{"If-None-Match": etag})
	wantStatus(t, label, http.StatusOK)
	if fresh := decodeBody[gameCosmeticsJSON](t, label); fresh.SkinSHA256 == body.SkinSHA256 {
		t.Fatal("the answer kept the skin the account no longer shows")
	}
}

func TestGameCosmeticsWithoutASkin(t *testing.T) {
	h := newHarness(t)
	nick := gameNick(t)
	seedGameUser(t, h, nick, store.AccountMicrosoft)

	resp := h.get(t, "/client/cosmetics?nick="+nick, nil)
	wantStatus(t, resp, http.StatusOK)
	body := decodeBody[gameCosmeticsJSON](t, resp)
	if body.Nick != nick {
		t.Fatalf("nick = %q, want %q", body.Nick, nick)
	}
	// The account shows nothing: the game keeps its own skin, which is a
	// valid answer, not an error.
	if body.SkinURL != "" || body.CapeURL != "" {
		t.Fatalf("skin_url = %q, cape_url = %q, want neither", body.SkinURL, body.CapeURL)
	}
}

func TestGameCosmeticsRefusesNamesItCannotResolve(t *testing.T) {
	h := newHarness(t)

	// A name this service does not know is a 404, not an empty answer: the
	// client must be able to tell a player who left the service from one who
	// shows nothing.
	unknown := h.get(t, "/client/cosmetics?nick="+gameNick(t), nil)
	wantStatus(t, unknown, http.StatusNotFound)
	if code := errorCode(t, unknown); code != "player_not_found" {
		t.Fatalf("error = %q, want player_not_found", code)
	}

	// A value that is not a Minecraft name is refused before a lookup.
	for _, bad := range []string{"", "%20", "a%20b", "abcdefghijklmnopq",
		"name!", "name-dash", "%D0%B8%D0%BC%D1%8F"} {
		resp := h.get(t, "/client/cosmetics?nick="+bad, nil)
		wantStatus(t, resp, http.StatusBadRequest)
		if code := errorCode(t, resp); code != "invalid_request" {
			t.Fatalf("nick %q: error = %q, want invalid_request", bad, code)
		}
	}

	// A method the route does not serve is a 405, as everywhere else.
	wrong := h.request(t, http.MethodPost, "/client/cosmetics?nick=name", "{}", nil)
	wantStatus(t, wrong, http.StatusMethodNotAllowed)
}

func TestGameCosmeticsRefusesAnAmbiguousName(t *testing.T) {
	h := newHarness(t)
	nick := gameNick(t)
	seedGameUser(t, h, nick, store.AccountMicrosoft)
	seedGameUser(t, h, nick, store.AccountMicrosoft)

	// Two accounts hold one name, so which one a player is cannot be known
	// here: the answer names neither of them.
	resp := h.get(t, "/client/cosmetics?nick="+nick, nil)
	wantStatus(t, resp, http.StatusConflict)
	if code := errorCode(t, resp); code != "ambiguous_nick" {
		t.Fatalf("error = %q, want ambiguous_nick", code)
	}
	if strings.Contains(resp.Body.String(), "skin_url") {
		t.Fatalf("a 409 carries an answer: %s", resp.Body.String())
	}
}

func TestGameCosmeticsAnswersOnlyAMinecraftAccount(t *testing.T) {
	h := newHarness(t)
	nick := gameNick(t)
	// A Nebula account has a Nebula name, and no Minecraft profile: the same
	// word there is not the profile the game asked about.
	seedGameUser(t, h, nick, store.AccountNebula)

	resp := h.get(t, "/client/cosmetics?nick="+nick, nil)
	wantStatus(t, resp, http.StatusNotFound)
	if code := errorCode(t, resp); code != "player_not_found" {
		t.Fatalf("error = %q, want player_not_found", code)
	}
}
