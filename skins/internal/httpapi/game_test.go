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
	var user store.User
	var err error
	// The type is the row's own, not the type the lookup folds it into:
	// `guest` is read as a Nebula account by a lookup, and it is still a
	// different row, which is what the uniqueness of a name allows and what
	// the ambiguous-name test needs.
	if accountType == store.AccountNebula {
		user, err = h.database.CreateNebulaAccount(context.Background(), randomUUID(t), nick)
	} else {
		user, err = h.database.CreateUser(context.Background(), store.User{
			NebulaUUID:  randomUUID(t),
			DisplayName: nick,
			AccountType: accountType,
			Minecraft:   &minecraft,
		})
	}
	if err != nil {
		t.Fatalf("create game test user: %v", err)
	}
	return user, h.seedSession(t, user.ID)
}

func TestGameCosmeticsAnswersTheChosenProfile(t *testing.T) {
	// A Microsoft account shows the official cosmetics its launcher recorded:
	// the service keeps them, and the answer names them instead of a catalog
	// skin that account never had.
	microsoft := newHarness(t)
	microsoftNick := gameNick(t)
	_, microsoftSession := seedGameUser(t, microsoft, microsoftNick, store.AccountMicrosoft)
	officialSkin := "https://textures.minecraft.net/texture/1111111111111111111111111111111111111111111111111111111111111111"
	officialCape := "https://textures.minecraft.net/texture/2222222222222222222222222222222222222222222222222222222222222222"
	// The route records them and has nothing to answer with, so the success is
	// a 204 with no body, as every other write of this service answers.
	wantStatus(t, microsoft.request(t, http.MethodPost, "/v1/me/official",
		map[string]string{"skin": officialSkin, "cape": officialCape},
		bearer(microsoftSession.Access)), http.StatusNoContent)

	answer := microsoft.get(t, "/client/cosmetics?nick="+microsoftNick, nil)
	wantStatus(t, answer, http.StatusOK)
	body := decodeBody[gameCosmeticsJSON](t, answer)
	if body.Nick != microsoftNick {
		t.Fatalf("nick = %q, want %q", body.Nick, microsoftNick)
	}
	if body.AccountType != store.AccountMicrosoft {
		t.Fatalf("account_type = %q, want microsoft", body.AccountType)
	}
	if body.OfficialSkin != officialSkin || body.OfficialCape != officialCape {
		t.Fatalf("official skin = %q, cape = %q, want the two recorded",
			body.OfficialSkin, body.OfficialCape)
	}
	if body.SkinURL != "" || body.CapeURL != "" {
		t.Fatalf("skin_url = %q, cape_url = %q, want no catalog cosmetic",
			body.SkinURL, body.CapeURL)
	}
	if got := answer.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache", got)
	}
	if answer.Header().Get("ETag") == "" {
		t.Fatal("the answer carries no ETag: a client could not revalidate it")
	}

	// A Nebula Account shows the catalog's skin it uploaded, and never an
	// official address: the two identities are not mixed.
	nebula := newHarness(t)
	nebulaNick := gameNick(t)
	nebulaUser, nebulaSession := seedGameUser(t, nebula, nebulaNick, store.AccountNebula)
	skin := pngBytes(t, 64, 64, true, 0x31)
	wantStatus(t, nebula.upload(t, nebulaSession.Access, "slim", skin, "image/png"), http.StatusOK)

	catalog := nebula.get(t, "/client/cosmetics?nick="+nebulaNick+"&type=nebula", nil)
	wantStatus(t, catalog, http.StatusOK)
	catalogBody := decodeBody[gameCosmeticsJSON](t, catalog)
	if catalogBody.AccountType != store.AccountNebula {
		t.Fatalf("account_type = %q, want nebula", catalogBody.AccountType)
	}
	if want := "https://skins.example.test/v1/users/" + nebulaUser.NebulaUUID.String() +
		"/skin.png"; catalogBody.SkinURL != want {
		t.Fatalf("skin_url = %q, want %q", catalogBody.SkinURL, want)
	}
	if catalogBody.SkinModel != "slim" || len(catalogBody.SkinSHA256) != 64 {
		t.Fatalf("skin_model = %q, sha256 = %q, want slim and one digest",
			catalogBody.SkinModel, catalogBody.SkinSHA256)
	}
	if catalogBody.OfficialSkin != "" || catalogBody.OfficialCape != "" {
		t.Fatalf("official skin = %q, cape = %q, want none",
			catalogBody.OfficialSkin, catalogBody.OfficialCape)
	}
	if catalogBody.CapeURL != "" || catalogBody.CapeKind != "" {
		t.Fatalf("cape_url = %q, cape_kind = %q, want no cape",
			catalogBody.CapeURL, catalogBody.CapeKind)
	}
	if catalogBody.Version == "" {
		t.Fatal("the answer carries no version")
	}

	// The same answer with the ETag a client holds is a 304, and no body.
	etag := catalog.Header().Get("ETag")
	if etag == "" {
		t.Fatal("the answer carries no ETag")
	}
	again := nebula.get(t, "/client/cosmetics?nick="+nebulaNick+"&type=nebula",
		map[string]string{"If-None-Match": etag})
	wantStatus(t, again, http.StatusNotModified)
	if again.Body.Len() != 0 {
		t.Fatalf("a 304 carries a body: %s", again.Body.String())
	}

	// The answer follows the account: a skin removed in the Dashboard is no
	// skin here.
	wantStatus(t, nebula.request(t, http.MethodDelete, "/v1/me/skin", nil,
		bearer(nebulaSession.Access)), http.StatusOK)
	label := nebula.get(t, "/client/cosmetics?nick="+nebulaNick+"&type=nebula",
		map[string]string{"If-None-Match": etag})
	wantStatus(t, label, http.StatusOK)
	if fresh := decodeBody[gameCosmeticsJSON](t, label); fresh.SkinURL != "" {
		t.Fatalf("the answer kept a skin the account no longer shows: %q", fresh.SkinURL)
	}
	if fresh := label.Header().Get("ETag"); fresh == etag {
		t.Fatal("the changed answer carries the version of the one before it")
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
	// One name, two rows of the same identity: the earlier release's type for an
	// account without Minecraft and this one's are read as the same Nebula
	// Account, so which of the two a player is cannot be known and no answer is
	// given. A Microsoft account of the same name is not part of this: the type
	// in the question is what tells the two identities apart, and the lookup
	// filters by it.
	seedGameUser(t, h, nick, store.AccountNebula)
	seedGameUser(t, h, nick, store.AccountGuest)

	// Two rows hold one name inside the identity that was asked about: the
	// answer names neither of them.
	resp := h.get(t, "/client/cosmetics?nick="+nick+"&type=nebula", nil)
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
	// word there is not the profile the game asked about. Its row is the
	// earlier release's type for an account without Minecraft.
	seedGameUser(t, h, nick, store.AccountGuest)

	resp := h.get(t, "/client/cosmetics?nick="+nick, nil)
	wantStatus(t, resp, http.StatusNotFound)
	if code := errorCode(t, resp); code != "player_not_found" {
		t.Fatalf("error = %q, want player_not_found", code)
	}
}
