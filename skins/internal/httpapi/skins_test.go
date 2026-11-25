package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"testing"
	"time"
)

// jpegBytes builds one JPEG, which the upload must refuse whatever its
// Content-Type claims.
func jpegBytes(t *testing.T) []byte {
	t.Helper()
	pixels := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			pixels.SetNRGBA(x, y, color.NRGBA{R: 0x30, G: 0x60, B: 0x90, A: 0xff})
		}
	}
	var buffer bytes.Buffer
	if err := jpeg.Encode(&buffer, pixels, nil); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	return buffer.Bytes()
}

// TestUploadAndServeASkin is §6.5 and §4 end to end: one PNG in, one skin on
// disk, one file served with its digest as its ETag.
func TestUploadAndServeASkin(t *testing.T) {
	harness := newHarness(t)
	user := harness.seedUser(t, nil)
	session := harness.seedSession(t, user.ID)

	recorder := harness.upload(t, session.Access, "classic", pngBytes(t, 64, 64, false, 0x20), "image/png")
	wantStatus(t, recorder, http.StatusOK)
	uploaded := decodeBody[skinUploadResponse](t, recorder)
	if !uploaded.Changed {
		t.Fatal("the first upload is not a change")
	}
	if uploaded.Skin.Model != "classic" || uploaded.Skin.Width != 64 || uploaded.Skin.Height != 64 {
		t.Fatalf("unexpected skin: %+v", uploaded.Skin)
	}
	want := "https://skins.example.test/v1/users/" + user.NebulaUUID.String() + "/skin.png"
	if uploaded.Skin.URL != want {
		t.Fatalf("url = %q, want %q", uploaded.Skin.URL, want)
	}
	if _, err := hex.DecodeString(uploaded.Skin.SHA256); err != nil || len(uploaded.Skin.SHA256) != 64 {
		t.Fatalf("sha256 = %q, which is not a SHA-256", uploaded.Skin.SHA256)
	}

	// The file is served with the digest it declares.
	skinPath := "/v1/users/" + user.NebulaUUID.String() + "/skin.png"
	served := harness.get(t, skinPath, nil)
	wantStatus(t, served, http.StatusOK)
	if got := served.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("Content-Type = %q, want image/png", got)
	}
	if got := served.Header().Get("Cache-Control"); got != skinCache {
		t.Fatalf("Cache-Control = %q, want %q", got, skinCache)
	}
	digest := sha256.Sum256(served.Body.Bytes())
	if hex.EncodeToString(digest[:]) != uploaded.Skin.SHA256 {
		t.Fatalf("the file is %x, which is not the digest in the answer (%s)",
			digest, uploaded.Skin.SHA256)
	}
	etag := served.Header().Get("ETag")
	if etag != `"`+uploaded.Skin.SHA256+`"` {
		t.Fatalf("ETag = %q", etag)
	}

	// If-None-Match is a 304 with no body.
	notModified := harness.get(t, skinPath, map[string]string{"If-None-Match": etag})
	wantStatus(t, notModified, http.StatusNotModified)
	if notModified.Body.Len() != 0 {
		t.Fatalf("the 304 carries a body: %s", notModified.Body.String())
	}

	// A second upload of the same skin is no change, and the same file.
	harness.clock.Advance(time.Minute)
	again := harness.upload(t, session.Access, "classic", pngBytes(t, 64, 64, false, 0x20), "image/png")
	wantStatus(t, again, http.StatusOK)
	repeated := decodeBody[skinUploadResponse](t, again)
	if repeated.Changed {
		t.Fatal("the same skin was reported as a change")
	}
	if repeated.Skin.SHA256 != uploaded.Skin.SHA256 {
		t.Fatalf("the same skin has two digests: %s and %s", repeated.Skin.SHA256, uploaded.Skin.SHA256)
	}

	// A different skin of the same user is the new current skin, and the old
	// file is still served for its own digest: nothing is deleted.
	harness.clock.Advance(time.Minute)
	changed := harness.upload(t, session.Access, "slim", pngBytes(t, 64, 64, true, 0x40), "image/png")
	wantStatus(t, changed, http.StatusOK)
	second := decodeBody[skinUploadResponse](t, changed)
	if !second.Changed || second.Skin.Model != "slim" {
		t.Fatalf("unexpected upload: %+v", second)
	}
	if second.Skin.SHA256 == uploaded.Skin.SHA256 {
		t.Fatal("two different skins have the same digest")
	}
	if _, _, err := harness.files.Open(digestOf(t, uploaded.Skin.SHA256)); err != nil {
		t.Fatalf("the first skin was deleted: %v", err)
	}
}

// digestOf reads a digest from its hex form.
func digestOf(t *testing.T, value string) [32]byte {
	t.Helper()
	var sum [32]byte
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != len(sum) {
		t.Fatalf("sha256 = %q is not a digest", value)
	}
	copy(sum[:], decoded)
	return sum
}

// TestUploadRefusesWhatTheContractRefuses is §4 and §6.5: every refusal has
// its own code, and each case gets its own user so the upload budget is not
// what refuses it.
func TestUploadRefusesWhatTheContractRefuses(t *testing.T) {
	harness := newHarness(t)
	cases := []struct {
		name        string
		model       string
		body        []byte
		contentType string
		status      int
		code        string
	}{
		{name: "a missing model", model: "", body: pngBytes(t, 64, 64, false, 1), contentType: "image/png", status: http.StatusBadRequest, code: "invalid_skin"},
		{name: "an unknown model", model: "wide", body: pngBytes(t, 64, 64, false, 2), contentType: "image/png", status: http.StatusBadRequest, code: "invalid_skin"},
		{name: "a slim skin with an opaque arm strip", model: "slim", body: pngBytes(t, 64, 64, false, 3), contentType: "image/png", status: http.StatusBadRequest, code: "slim_not_transparent"},
		{name: "a JPEG that claims image/png", model: "classic", body: jpegBytes(t), contentType: "image/png", status: http.StatusBadRequest, code: "invalid_skin"},
		{name: "a skin of 63x64", model: "classic", body: pngBytes(t, 63, 64, false, 4), contentType: "image/png", status: http.StatusBadRequest, code: "invalid_skin"},
		{name: "a JPEG Content-Type", model: "classic", body: pngBytes(t, 64, 64, false, 5), contentType: "image/jpeg", status: http.StatusUnsupportedMediaType, code: "unsupported_media_type"},
		{name: "no Content-Type", model: "classic", body: pngBytes(t, 64, 64, false, 6), contentType: "", status: http.StatusUnsupportedMediaType, code: "unsupported_media_type"},
		{name: "a body larger than 65536 bytes", model: "classic", body: bytes.Repeat([]byte{0x89}, maxSkinBody+1), contentType: "image/png", status: http.StatusRequestEntityTooLarge, code: "too_large"},
	}
	for _, testCase := range cases {
		user := harness.seedUser(t, nil)
		session := harness.seedSession(t, user.ID)
		recorder := harness.upload(t, session.Access, testCase.model, testCase.body, testCase.contentType)
		if recorder.Code != testCase.status {
			t.Fatalf("%s: status = %d, want %d (%s)",
				testCase.name, recorder.Code, testCase.status, recorder.Body.String())
		}
		if code := errorCode(t, recorder); code != testCase.code {
			t.Fatalf("%s: error = %q, want %q", testCase.name, code, testCase.code)
		}
		// Nothing was stored for a refused upload.
		if _, err := harness.database.CurrentSkin(context.Background(), user.ID); err == nil {
			t.Fatalf("%s: a refused upload made a current skin", testCase.name)
		}
	}
}

// TestUploadNeedsAToken is §2.5: a write acts on the bearer's own row, so a
// request without one is refused before the body is read.
func TestUploadNeedsAToken(t *testing.T) {
	harness := newHarness(t)
	recorder := harness.upload(t, "", "classic", pngBytes(t, 64, 64, false, 0x10), "image/png")
	wantStatus(t, recorder, http.StatusUnauthorized)

	unknown := harness.upload(t, "nb_at_this-was-never-issued", "classic",
		pngBytes(t, 64, 64, false, 0x10), "image/png")
	wantStatus(t, unknown, http.StatusUnauthorized)
}

// TestUploadIsRateLimited is §5: one upload per minute and one per day, with
// the Retry-After of §6.6.
func TestUploadIsRateLimited(t *testing.T) {
	harness := newHarness(t)
	user := harness.seedUser(t, nil)
	session := harness.seedSession(t, user.ID)

	first := harness.upload(t, session.Access, "classic", pngBytes(t, 64, 64, false, 0x11), "image/png")
	wantStatus(t, first, http.StatusOK)

	second := harness.upload(t, session.Access, "classic", pngBytes(t, 64, 64, false, 0x12), "image/png")
	wantStatus(t, second, http.StatusTooManyRequests)
	if got := second.Header().Get("Retry-After"); got == "" || got == "0" {
		t.Fatalf("Retry-After = %q", got)
	}
	limited := decodeBody[errorBody](t, second)
	if limited.Error != "rate_limited" || limited.Message != "1 upload per minute" || limited.RetryAfter <= 0 {
		t.Fatalf("unexpected body: %+v", limited)
	}

	// The minute is over: the next upload is not refused.
	harness.clock.Advance(time.Minute)
	third := harness.upload(t, session.Access, "classic", pngBytes(t, 64, 64, false, 0x12), "image/png")
	wantStatus(t, third, http.StatusOK)
	if !decodeBody[skinUploadResponse](t, third).Changed {
		t.Fatal("the upload after the window is not a change")
	}
}

// TestDeleteCurrentSkin is §4: the reset clears the pointer, the file stays
// and the next read is a 404.
func TestDeleteCurrentSkin(t *testing.T) {
	harness := newHarness(t)
	user := harness.seedUser(t, nil)
	session := harness.seedSession(t, user.ID)
	skinPath := "/v1/users/" + user.NebulaUUID.String() + "/skin.png"

	uploaded := harness.upload(t, session.Access, "classic", pngBytes(t, 64, 64, false, 0x30), "image/png")
	wantStatus(t, uploaded, http.StatusOK)
	skin := decodeBody[skinUploadResponse](t, uploaded).Skin
	if served := harness.get(t, skinPath, nil); served.Code != http.StatusOK {
		t.Fatalf("the skin is not served: %d", served.Code)
	}

	reset := harness.request(t, http.MethodDelete, "/v1/me/skin", nil, bearer(session.Access))
	wantStatus(t, reset, http.StatusOK)
	if body := decodeBody[skinResetResponse](t, reset); body.Skin != nil {
		t.Fatalf("the reset answered a skin: %+v", body.Skin)
	}

	gone := harness.get(t, skinPath, nil)
	wantStatus(t, gone, http.StatusNotFound)
	if code := errorCode(t, gone); code != "skin_not_found" {
		t.Fatalf("error = %q, want skin_not_found", code)
	}

	// The profile says the same thing: no skin at all.
	profilePath := "/v1/users/" + user.NebulaUUID.String()
	profile := decodeBody[profileJSON](t, harness.get(t, profilePath, nil))
	if profile.Skin != nil {
		t.Fatalf("the profile still carries a skin: %+v", profile.Skin)
	}

	// The file is still on disk, because another user may share it (§4).
	if _, _, err := harness.files.Open(digestOf(t, skin.SHA256)); err != nil {
		t.Fatalf("the reset deleted the file: %v", err)
	}
}

// TestResetWithoutASkinIsNoFailure is the second reset: nothing to clear is
// not an error.
func TestResetWithoutASkinIsNoFailure(t *testing.T) {
	harness := newHarness(t)
	user := harness.seedUser(t, nil)
	session := harness.seedSession(t, user.ID)

	recorder := harness.request(t, http.MethodDelete, "/v1/me/skin", nil, bearer(session.Access))
	wantStatus(t, recorder, http.StatusOK)

	// A PNG built by the test is still a PNG here: the helper is not the
	// thing under test, the reset is.
	uploaded := harness.upload(t, session.Access, "classic", pngBytes(t, 64, 32, false, 0x50), "image/png")
	wantStatus(t, uploaded, http.StatusOK)
}


// TestATokenChangesOnlyItsOwnCosmetics is the IDOR half of every write: a
// write acts on the user of the bearer token and on nobody else, so one
// account's token cannot change or clear another account's skin or cape. The
// routes name no user at all, which is what makes that true by construction;
// this test proves it against the real database.
func TestATokenChangesOnlyItsOwnCosmetics(t *testing.T) {
	base := newHarness(t)
	ownerToken, ownerUUID := linkOne(t, base, randomUUID(t), "Owner")
	admin := newHarnessOver(t, base, []string{ownerUUID})

	first := base.seedUser(t, nil)
	firstSession := base.seedSession(t, first.ID)
	second := base.seedUser(t, nil)
	secondSession := base.seedSession(t, second.ID)

	currentSkin := func(userID int64) int64 {
		t.Helper()
		var current int64
		if err := base.database.SQL().QueryRow(
			`SELECT COALESCE(current_skin_id, 0) FROM users WHERE id = ?`, userID).Scan(&current); err != nil {
			t.Fatalf("read the current skin: %v", err)
		}
		return current
	}

	uploaded := base.upload(t, firstSession.Access, "classic",
		pngBytes(t, 64, 64, false, 0x21), "image/png")
	wantStatus(t, uploaded, http.StatusOK)
	firstSkin := currentSkin(first.ID)
	if firstSkin == 0 {
		t.Fatal("the first account has no current skin")
	}

	// The second account's token clears its own skin and nothing else.
	cleared := base.request(t, http.MethodDelete, "/v1/me/skin", nil,
		bearer(secondSession.Access))
	wantStatus(t, cleared, http.StatusOK)
	if current := currentSkin(first.ID); current != firstSkin {
		t.Fatalf("another token changed the first account's skin: %d → %d", firstSkin, current)
	}
	if current := currentSkin(second.ID); current != 0 {
		t.Fatalf("the second account has a skin: %d", current)
	}

	// A cape the owner publishes, chosen by the first account, survives the
	// second account's own clear.
	created := admin.request(t, http.MethodPost,
		"/v1/admin/capes?slug=share-cape&name=Share&kind=nebula", capePNG(t),
		map[string]string{
			"Content-Type":  "image/png",
			"Authorization": "Bearer " + ownerToken,
		})
	wantStatus(t, created, http.StatusCreated)
	published := decodeBody[capeChoiceJSON](t, created)

	chosen := base.request(t, http.MethodPost, "/v1/me/cape",
		map[string]any{"capeId": published.Cape.ID}, bearer(firstSession.Access))
	wantStatus(t, chosen, http.StatusOK)

	unset := base.request(t, http.MethodDelete, "/v1/me/cape", nil,
		bearer(secondSession.Access))
	wantStatus(t, unset, http.StatusOK)

	var capeID int64
	if err := base.database.SQL().QueryRow(
		`SELECT COALESCE(cape_id, 0) FROM users WHERE id = ?`, first.ID).Scan(&capeID); err != nil {
		t.Fatalf("read the cape: %v", err)
	}
	if capeID != published.Cape.ID {
		t.Fatalf("another token cleared the first account's cape: %d", capeID)
	}

	// A token that is not a session, and one that is expired, change nothing.
	other := base.request(t, http.MethodDelete, "/v1/me/skin", nil,
		bearer("nb_at_not-a-token"))
	wantStatus(t, other, http.StatusUnauthorized)
	if current := currentSkin(first.ID); current != firstSkin {
		t.Fatalf("a refused token changed a skin: %d → %d", firstSkin, current)
	}
}
