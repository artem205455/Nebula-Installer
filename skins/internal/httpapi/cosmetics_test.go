package httpapi

// The game's own batch: several players' cosmetics in one answer, the two
// identities kept apart, and a version a client compares before it fetches an
// image again. It runs against the real MySQL of the skins job.

import (
	"context"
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

// TestTheBatchIsBoundedAndRefusesWhatItCannotRead is the contract of the batch
// itself: no UUIDs, too many, and a value that is not a UUID.
func TestTheBatchIsBoundedAndRefusesWhatItCannotRead(t *testing.T) {
	base := newHarness(t)

	empty := base.request(t, http.MethodPost, "/v1/cosmetics",
		map[string]any{"nebulaUuids": []string{}}, map[string]string{"Content-Type": "application/json"})
	wantStatus(t, empty, http.StatusBadRequest)

	tooMany := make([]string, 0, 65)
	for i := 0; i < 65; i++ {
		tooMany = append(tooMany, randomUUID(t).String())
	}
	over := base.request(t, http.MethodPost, "/v1/cosmetics",
		map[string]any{"nebulaUuids": tooMany}, map[string]string{"Content-Type": "application/json"})
	wantStatus(t, over, http.StatusBadRequest)

	notAUUID := base.request(t, http.MethodPost, "/v1/cosmetics",
		map[string]any{"nebulaUuids": []string{"not-a-uuid"}}, map[string]string{"Content-Type": "application/json"})
	wantStatus(t, notAUUID, http.StatusBadRequest)
}
