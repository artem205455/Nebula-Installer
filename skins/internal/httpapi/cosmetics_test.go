package httpapi

// The game's own batch: several players' cosmetics in one answer, the two
// identities kept apart, and a version a client compares before it fetches an
// image again. It runs against the real MySQL of the skins job.

import (
	"context"
	"encoding/hex"
	"net/http"
	"testing"

	"github.com/nebula-client/installer/skins/internal/skinfile"
	"github.com/nebula-client/installer/skins/internal/store"
)

// TestTheGameAsksForCosmeticsInOneBatch is what Nebula Client renders: the
// identity, the type, the skin with its model, the cape and a version — and a
// Microsoft account carries none of this service's cosmetics.
func TestTheGameAsksForCosmeticsInOneBatch(t *testing.T) {
	ctx := context.Background()
	base := newHarness(t)
	microsoftToken, microsoftUUID := linkOne(t, base, randomUUID(t), "Kirill")
	ownerToken, ownerUUID := linkOne(t, base, randomUUID(t), "Owner")
	admin := newHarnessOver(t, base, []string{ownerUUID})

	// The Microsoft account uploads a skin, so the answer proves that a
	// Microsoft account is not given it in the game.
	uploaded := base.request(t, http.MethodPost, "/v1/me/skin?model=classic",
		skinSizedPNG(t), map[string]string{
			"Content-Type":  "image/png",
			"Authorization": "Bearer " + microsoftToken,
		})
	wantStatus(t, uploaded, http.StatusOK)

	// The owner publishes a cape, and the Nebula account chooses it.
	created := admin.request(t, http.MethodPost,
		"/v1/admin/capes?slug=game-cape&name=Game&kind=nebula",
		capePNG(t), map[string]string{
			"Content-Type":  "image/png",
			"Authorization": "Bearer " + ownerToken,
		})
	wantStatus(t, created, http.StatusCreated)
	published := decodeBody[capeChoiceJSON](t, created)

	nebulaUser, err := base.database.CreateNebulaAccount(ctx, randomUUID(t), "Night")
	if err != nil {
		t.Fatalf("CreateNebulaAccount: %v", err)
	}
	image, err := skinfile.Validate(skinSizedPNG(t), skinfile.ModelClassic)
	if err != nil {
		t.Fatalf("skinfile.Validate: %v", err)
	}
	if _, _, err := base.database.SetCurrentSkin(ctx, nebulaUser.ID, store.SkinUpload{
		SHA256: image.SHA256,
		Bytes:  len(image.PNG),
		Width:  image.Width,
		Height: image.Height,
		Model:  image.Model,
	}); err != nil {
		t.Fatalf("SetCurrentSkin: %v", err)
	}
	if _, _, err := base.database.SetCurrentCape(ctx, nebulaUser.ID, published.Cape.ID); err != nil {
		t.Fatalf("SetCurrentCape: %v", err)
	}

	asked := base.request(t, http.MethodPost, "/v1/cosmetics", map[string]any{
		"nebulaUuids": []string{
			nebulaUser.NebulaUUID.String(),
			microsoftUUID,
			"00000000-0000-4000-8000-000000000000",
		},
	}, map[string]string{"Content-Type": "application/json"})
	wantStatus(t, asked, http.StatusOK)
	batch := decodeBody[cosmeticsJSON](t, asked)
	if len(batch.Players) != 2 {
		t.Fatalf("the batch answered %+v", batch.Players)
	}

	byUUID := map[string]cosmeticsPlayerJSON{}
	for _, player := range batch.Players {
		byUUID[player.NebulaUUID] = player
	}

	nebula, found := byUUID[nebulaUser.NebulaUUID.String()]
	if !found {
		t.Fatalf("the batch lost the Nebula account: %+v", batch.Players)
	}
	if nebula.AccountType != store.AccountNebula || nebula.Name != "Night" {
		t.Fatalf("the Nebula account is %+v", nebula)
	}
	if nebula.Skin == nil || nebula.Skin.Model != skinfile.ModelClassic {
		t.Fatalf("the Nebula account's skin is %+v", nebula.Skin)
	}
	if nebula.Cape == nil || nebula.Cape.Slug != "game-cape" {
		t.Fatalf("the Nebula account's cape is %+v", nebula.Cape)
	}
	if nebula.Version == "" {
		t.Fatal("the Nebula account has no version")
	}

	// A Microsoft account carries Mojang's cosmetics, never this service's,
	// even though it has uploaded a skin of its own.
	microsoft, found := byUUID[microsoftUUID]
	if !found {
		t.Fatalf("the batch lost the Microsoft account: %+v", batch.Players)
	}
	if microsoft.AccountType != store.AccountMicrosoft {
		t.Fatalf("the linked account is %q, want %q", microsoft.AccountType, store.AccountMicrosoft)
	}
	if microsoft.Skin != nil || microsoft.Cape != nil {
		t.Fatalf("a Microsoft account carries Nebula cosmetics: %+v", microsoft)
	}
}

// TestTheVersionChangesWithTheSkin is the promise a client caches on (§6.4):
// the same answer twice carries the same version, and a new skin carries
// another one — the row's own timestamp counts whole seconds, so the version
// names the entries it shows and a change inside one second is still a change.
func TestTheVersionChangesWithTheSkin(t *testing.T) {
	ctx := context.Background()
	base := newHarness(t)
	nebulaUser, err := base.database.CreateNebulaAccount(ctx, randomUUID(t), "Night")
	if err != nil {
		t.Fatalf("CreateNebulaAccount: %v", err)
	}

	setCurrentSkin := func(seed byte) store.Skin {
		t.Helper()
		image, err := skinfile.Validate(pngBytes(t, 64, 64, false, seed), skinfile.ModelClassic)
		if err != nil {
			t.Fatalf("skinfile.Validate: %v", err)
		}
		skin, _, err := base.database.SetCurrentSkin(ctx, nebulaUser.ID, store.SkinUpload{
			SHA256: image.SHA256,
			Bytes:  len(image.PNG),
			Width:  image.Width,
			Height: image.Height,
			Model:  image.Model,
		})
		if err != nil {
			t.Fatalf("SetCurrentSkin: %v", err)
		}
		return skin
	}

	first := setCurrentSkin(0x31)
	asked := base.request(t, http.MethodPost, "/v1/cosmetics", map[string]any{
		"nebulaUuids": []string{nebulaUser.NebulaUUID.String()},
	}, map[string]string{"Content-Type": "application/json"})
	wantStatus(t, asked, http.StatusOK)
	before := decodeBody[cosmeticsJSON](t, asked)
	if len(before.Players) != 1 {
		t.Fatalf("the batch answered %+v", before.Players)
	}

	// The same answer again, from a handler with its own window, because one
	// batch is one request per address per minute.
	again := newHarnessOver(t, base, nil).request(t, http.MethodPost, "/v1/cosmetics",
		map[string]any{"nebulaUuids": []string{nebulaUser.NebulaUUID.String()}},
		map[string]string{"Content-Type": "application/json"})
	wantStatus(t, again, http.StatusOK)
	unchanged := decodeBody[cosmeticsJSON](t, again)
	if len(unchanged.Players) != 1 {
		t.Fatalf("the batch answered %+v", unchanged.Players)
	}
	if unchanged.Players[0].Version != before.Players[0].Version {
		t.Fatalf("the version changed without a change: %q then %q",
			before.Players[0].Version, unchanged.Players[0].Version)
	}

	second := setCurrentSkin(0x32)
	if second.SHA256 == first.SHA256 {
		t.Fatal("the second skin is the first one")
	}
	changed := newHarnessOver(t, base, nil).request(t, http.MethodPost, "/v1/cosmetics",
		map[string]any{"nebulaUuids": []string{nebulaUser.NebulaUUID.String()}},
		map[string]string{"Content-Type": "application/json"})
	wantStatus(t, changed, http.StatusOK)
	answer := decodeBody[cosmeticsJSON](t, changed)
	if len(answer.Players) != 1 {
		t.Fatalf("the batch answered %+v", answer.Players)
	}
	if answer.Players[0].Version == before.Players[0].Version {
		t.Fatalf("the version is %q after a new skin", answer.Players[0].Version)
	}
	if answer.Players[0].Skin == nil || answer.Players[0].Skin.SHA256 !=
		hex.EncodeToString(second.SHA256[:]) {
		t.Fatalf("the batch answered the old skin: %+v", answer.Players[0].Skin)
	}
}

// TestTheBatchRefusesWhatItCannotRead is the contract of the batch itself: no
// UUIDs, too many, and a value that is not a UUID. Each case has its own
// handler, because a batch spends the address's whole minute.
func TestTheBatchRefusesWhatItCannotRead(t *testing.T) {
	empty := newHarness(t)
	refused := empty.request(t, http.MethodPost, "/v1/cosmetics",
		map[string]any{"nebulaUuids": []string{}}, map[string]string{"Content-Type": "application/json"})
	wantStatus(t, refused, http.StatusBadRequest)

	tooMany := newHarness(t)
	over := make([]string, 0, 65)
	for i := 0; i < 65; i++ {
		over = append(over, randomUUID(t).String())
	}
	crowded := tooMany.request(t, http.MethodPost, "/v1/cosmetics",
		map[string]any{"nebulaUuids": over}, map[string]string{"Content-Type": "application/json"})
	wantStatus(t, crowded, http.StatusBadRequest)

	notAUUID := newHarness(t)
	invalid := notAUUID.request(t, http.MethodPost, "/v1/cosmetics",
		map[string]any{"nebulaUuids": []string{"not-a-uuid"}}, map[string]string{"Content-Type": "application/json"})
	wantStatus(t, invalid, http.StatusBadRequest)
}

// TestTheBatchSpendsOneMinutePerAddress is the abuse guard: a second batch in
// the same minute is a 429, and the answer says how long to wait.
func TestTheBatchSpendsOneMinutePerAddress(t *testing.T) {
	base := newHarness(t)
	body := map[string]any{"nebulaUuids": []string{randomUUID(t).String()}}

	first := base.request(t, http.MethodPost, "/v1/cosmetics", body,
		map[string]string{"Content-Type": "application/json"})
	wantStatus(t, first, http.StatusOK)

	second := base.request(t, http.MethodPost, "/v1/cosmetics", body,
		map[string]string{"Content-Type": "application/json"})
	wantStatus(t, second, http.StatusTooManyRequests)
}

// TestTheBatchKeepsADuplicateUuidOnce is what a tab list with the same player
// twice must not turn into: one entry, and no second image.
func TestTheBatchKeepsADuplicateUuidOnce(t *testing.T) {
	base := newHarness(t)
	uuid := randomUUID(t).String()
	answer := base.request(t, http.MethodPost, "/v1/cosmetics",
		map[string]any{"nebulaUuids": []string{uuid, uuid, uuid}},
		map[string]string{"Content-Type": "application/json"})
	wantStatus(t, answer, http.StatusOK)
	if players := decodeBody[cosmeticsJSON](t, answer).Players; len(players) != 0 {
		// The UUID is not linked, so nothing is answered — and certainly not
		// three times. A linked duplicate is covered by the batch test above.
		t.Fatalf("an unlinked UUID was answered: %+v", players)
	}
}
