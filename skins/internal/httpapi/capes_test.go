package httpapi

// The cape catalog: the owner publishes, a member chooses, and a profile shows
// it. Every test runs against the real MySQL of the skins job, through the same
// handler the binary serves.

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"strconv"
	"testing"

	"github.com/nebula-client/installer/skins/internal/id"
	"github.com/nebula-client/installer/skins/internal/siteauth"
)

// capePNG is one 64×32 cape texture.
func capePNG(t *testing.T) []byte {
	t.Helper()
	pixels := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 64; x++ {
			pixels.SetNRGBA(x, y, color.NRGBA{R: 0x16, G: 0x8c, B: 0xff, A: 0xff})
		}
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, pixels); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buffer.Bytes()
}

// skinSizedPNG is one 64×64 skin: a skin is a valid PNG, and it is not a cape.
func skinSizedPNG(t *testing.T) []byte {
	t.Helper()
	pixels := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			pixels.SetNRGBA(x, y, color.NRGBA{R: 0x10, G: 0x17, B: 0x22, A: 0xff})
		}
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, pixels); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buffer.Bytes()
}

// containsSlug reports whether the catalog holds one slug. The tests share one
// database, so a list is asked about its own entry and never about its length.
func containsSlug(capes []capeJSON, slug string) bool {
	for _, cape := range capes {
		if cape.Slug == slug {
			return true
		}
	}
	return false
}

// linkOne links one Minecraft account through the site mock, and answers the
// access token of that account and its Nebula UUID.
func linkOne(t *testing.T, h *harness, minecraft id.UUID, name string) (string, string) {
	t.Helper()
	h.site.set(siteauth.Verified{MinecraftUUID: minecraft, DisplayName: name})

	started := h.request(t, http.MethodPost, "/v1/link/start", map[string]any{
		"minecraftUuid": minecraft.String(),
		"name":          name,
		"return":        "http://127.0.0.1:51234/nebula",
	}, nil)
	wantStatus(t, started, http.StatusCreated)
	begin := decodeBody[linkStartResponse](t, started)

	confirmed := h.request(t, http.MethodPost, "/v1/link/confirm",
		map[string]any{"code": begin.Code}, nil, siteCookie("site-session-"+name))
	wantStatus(t, confirmed, http.StatusOK)

	polled := h.get(t, "/v1/link/"+begin.State, nil)
	wantStatus(t, polled, http.StatusOK)
	poll := decodeBody[linkPollResponse](t, polled)
	if poll.Status != "confirmed" || poll.Tokens == nil || poll.User == nil {
		t.Fatalf("the link did not confirm: %+v", poll)
	}
	return poll.Tokens.Access, poll.User.UUID
}

// TestTheOwnerPublishesTheCatalog is §4: the owner adds an entry, a member
// reads the catalog and the file, and a second entry with the same slug is
// refused.
func TestTheOwnerPublishesTheCatalog(t *testing.T) {
	base := newHarness(t)
	memberToken, _ := linkOne(t, base, randomUUID(t), "Kirill")
	ownerToken, ownerUUID := linkOne(t, base, randomUUID(t), "Owner")
	secondToken, secondUUID := linkOne(t, base, randomUUID(t), "Second")
	admin := newHarnessOver(t, base, []string{ownerUUID, secondUUID})

	created := admin.request(t, http.MethodPost,
		"/v1/admin/capes?slug=nebula-blue&name=Nebula%20Blue&kind=nebula",
		capePNG(t), map[string]string{
			"Content-Type":  "image/png",
			"Authorization": "Bearer " + ownerToken,
		})
	wantStatus(t, created, http.StatusCreated)
	published := decodeBody[capeChoiceJSON](t, created)
	if published.Cape == nil {
		t.Fatal("the published entry is missing")
	}
	cape := published.Cape
	if cape.Slug != "nebula-blue" || cape.Kind != "nebula" || !cape.Available || cape.ID == 0 {
		t.Fatalf("the published cape is %+v", cape)
	}
	imagePath := "/v1/capes/" + strconv.FormatInt(cape.ID, 10) + "/image.png"
	if want := "https://skins.example.test" + imagePath; cape.URL != want {
		t.Fatalf("the cape's address is %q, want %q", cape.URL, want)
	}

	// A member reads the catalog and the file, and the file answers a
	// matching If-None-Match with its 304.
	listed := base.get(t, "/v1/capes", bearer(memberToken))
	wantStatus(t, listed, http.StatusOK)
	catalog := decodeBody[capesJSON](t, listed)
	if !containsSlug(catalog.Capes, "nebula-blue") {
		t.Fatalf("the member's catalog does not list the entry: %+v", catalog.Capes)
	}
	served := base.get(t, imagePath, nil)
	wantStatus(t, served, http.StatusOK)
	if got := served.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("the cape's content type is %q", got)
	}
	etag := served.Header().Get("ETag")
	if etag == "" {
		t.Fatal("the cape's answer carries no ETag")
	}
	again := base.get(t, imagePath, map[string]string{"If-None-Match": etag})
	wantStatus(t, again, http.StatusNotModified)

	// The same slug from another owner is refused: one entry, one slug.
	duplicate := admin.request(t, http.MethodPost,
		"/v1/admin/capes?slug=nebula-blue&name=Nebula%20Blue&kind=nebula",
		capePNG(t), map[string]string{
			"Content-Type":  "image/png",
			"Authorization": "Bearer " + secondToken,
		})
	wantStatus(t, duplicate, http.StatusConflict)
}

// TestAMemberChoosesACapeAndTakesItOff is §4: a choice, the profile that shows
// it, and a clear that leaves no cape.
func TestAMemberChoosesACapeAndTakesItOff(t *testing.T) {
	base := newHarness(t)
	memberToken, _ := linkOne(t, base, randomUUID(t), "Kirill")
	ownerToken, ownerUUID := linkOne(t, base, randomUUID(t), "Owner")
	admin := newHarnessOver(t, base, []string{ownerUUID})

	created := admin.request(t, http.MethodPost,
		"/v1/admin/capes?slug=vanilla-black&name=Black&kind=vanilla",
		capePNG(t), map[string]string{
			"Content-Type":  "image/png",
			"Authorization": "Bearer " + ownerToken,
		})
	wantStatus(t, created, http.StatusCreated)
	published := decodeBody[capeChoiceJSON](t, created)

	chosen := base.request(t, http.MethodPost, "/v1/me/cape",
		map[string]any{"capeId": published.Cape.ID}, bearer(memberToken))
	wantStatus(t, chosen, http.StatusOK)
	if choice := decodeBody[capeChoiceJSON](t, chosen); choice.Cape == nil ||
		choice.Cape.ID != published.Cape.ID {
		t.Fatalf("the chosen cape is %+v", choice.Cape)
	}

	me := base.get(t, "/v1/me", bearer(memberToken))
	wantStatus(t, me, http.StatusOK)
	account := decodeBody[meResponse](t, me)
	if account.User.Cape == nil || account.User.Cape.Slug != "vanilla-black" {
		t.Fatalf("the profile carries %+v", account.User.Cape)
	}

	cleared := base.request(t, http.MethodDelete, "/v1/me/cape", nil, bearer(memberToken))
	wantStatus(t, cleared, http.StatusOK)
	if after := decodeBody[capeChoiceJSON](t, cleared); after.Cape != nil {
		t.Fatalf("the cleared cape is %+v", after.Cape)
	}
	me = base.get(t, "/v1/me", bearer(memberToken))
	account = decodeBody[meResponse](t, me)
	if account.User.Cape != nil {
		t.Fatalf("the profile still carries %+v", account.User.Cape)
	}
}

// TestAMemberCannotManageTheCatalog is §4: an instance that names no owner
// accepts no administrative call, and a member is not the owner whatever it
// sends.
func TestAMemberCannotManageTheCatalog(t *testing.T) {
	base := newHarness(t)
	memberToken, _ := linkOne(t, base, randomUUID(t), "Kirill")
	admin := newHarnessOver(t, base, nil)

	calls := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/v1/admin/capes", nil},
		{http.MethodPost, "/v1/admin/capes?slug=x&name=X&kind=nebula", map[string]any{}},
		{http.MethodPatch, "/v1/admin/capes/1", map[string]any{"available": false}},
		{http.MethodDelete, "/v1/admin/capes/1", nil},
	}
	for _, call := range calls {
		refused := admin.request(t, call.method, call.path, call.body, map[string]string{
			"Content-Type":  "application/json",
			"Authorization": "Bearer " + memberToken,
		})
		wantStatus(t, refused, http.StatusForbidden)
	}

	// Without a token the same call is not even a member's.
	anonymous := admin.get(t, "/v1/admin/capes", nil)
	wantStatus(t, anonymous, http.StatusUnauthorized)
}

// TestAnUnavailableCapeIsNotShown is §4: the owner takes an entry out of the
// catalog, a member can no longer choose it, and a profile stops showing it
// while keeping the choice.
func TestAnUnavailableCapeIsNotShown(t *testing.T) {
	base := newHarness(t)
	memberToken, _ := linkOne(t, base, randomUUID(t), "Kirill")
	ownerToken, ownerUUID := linkOne(t, base, randomUUID(t), "Owner")
	admin := newHarnessOver(t, base, []string{ownerUUID})

	created := admin.request(t, http.MethodPost,
		"/v1/admin/capes?slug=nebula-gold&name=Gold&kind=nebula",
		capePNG(t), map[string]string{
			"Content-Type":  "image/png",
			"Authorization": "Bearer " + ownerToken,
		})
	wantStatus(t, created, http.StatusCreated)
	published := decodeBody[capeChoiceJSON](t, created)

	chosen := base.request(t, http.MethodPost, "/v1/me/cape",
		map[string]any{"capeId": published.Cape.ID}, bearer(memberToken))
	wantStatus(t, chosen, http.StatusOK)

	entry := "/v1/admin/capes/" + strconv.FormatInt(published.Cape.ID, 10)
	hidden := admin.request(t, http.MethodPatch, entry,
		map[string]any{"available": false}, bearer(ownerToken))
	wantStatus(t, hidden, http.StatusOK)
	if result := decodeBody[capeChoiceJSON](t, hidden); result.Cape == nil || result.Cape.Available {
		t.Fatalf("the entry is %+v", result.Cape)
	}

	list := base.get(t, "/v1/capes", bearer(memberToken))
	wantStatus(t, list, http.StatusOK)
	if catalog := decodeBody[capesJSON](t, list); containsSlug(catalog.Capes, "nebula-gold") {
		t.Fatalf("the catalog still lists the entry: %+v", catalog.Capes)
	}

	refused := base.request(t, http.MethodPost, "/v1/me/cape",
		map[string]any{"capeId": published.Cape.ID}, bearer(memberToken))
	wantStatus(t, refused, http.StatusBadRequest)

	me := base.get(t, "/v1/me", bearer(memberToken))
	wantStatus(t, me, http.StatusOK)
	account := decodeBody[meResponse](t, me)
	if account.User.Cape != nil {
		t.Fatalf("a cape that is out of the catalog is still shown: %+v", account.User.Cape)
	}
}

// TestACapeMustBeA64x32PNG is §4: a skin is not a cape, a body that is not a
// PNG is refused before anything is stored, and a kind the contract does not
// name is refused.
func TestACapeMustBeA64x32PNG(t *testing.T) {
	base := newHarness(t)
	firstToken, firstUUID := linkOne(t, base, randomUUID(t), "First")
	secondToken, secondUUID := linkOne(t, base, randomUUID(t), "Second")
	thirdToken, thirdUUID := linkOne(t, base, randomUUID(t), "Third")
	admin := newHarnessOver(t, base, []string{firstUUID, secondUUID, thirdUUID})

	skinSized := admin.request(t, http.MethodPost,
		"/v1/admin/capes?slug=wrong-size&name=Wrong&kind=nebula",
		skinSizedPNG(t), map[string]string{
			"Content-Type":  "image/png",
			"Authorization": "Bearer " + firstToken,
		})
	wantStatus(t, skinSized, http.StatusBadRequest)

	notPNG := admin.request(t, http.MethodPost,
		"/v1/admin/capes?slug=not-png&name=Not&kind=nebula",
		[]byte("not a png"), map[string]string{
			"Content-Type":  "image/png",
			"Authorization": "Bearer " + secondToken,
		})
	wantStatus(t, notPNG, http.StatusBadRequest)

	badKind := admin.request(t, http.MethodPost,
		"/v1/admin/capes?slug=bad-kind&name=Bad&kind=paid",
		capePNG(t), map[string]string{
			"Content-Type":  "image/png",
			"Authorization": "Bearer " + thirdToken,
		})
	wantStatus(t, badKind, http.StatusBadRequest)

	// Nothing reached the catalog.
	list := admin.get(t, "/v1/admin/capes", map[string]string{"Authorization": "Bearer " + firstToken})
	wantStatus(t, list, http.StatusOK)
	catalog := decodeBody[capesJSON](t, list)
	for _, slug := range []string{"wrong-size", "not-png", "bad-kind"} {
		if containsSlug(catalog.Capes, slug) {
			t.Fatalf("a refused cape reached the catalog: %+v", catalog.Capes)
		}
	}
}
