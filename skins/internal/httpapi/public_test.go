package httpapi

import (
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/nebula-client/installer/skins/internal/id"
)

// TestProfileCache is §6.4 and §8: one profile, one ETag from updatedAt, and a
// 304 for a request that already holds it.
func TestProfileCache(t *testing.T) {
	harness := newHarness(t)
	user := harness.seedUser(t, nil)
	session := harness.seedSession(t, user.ID)
	if uploaded := harness.upload(t, session.Access, "slim", pngBytes(t, 64, 64, true, 0x33), "image/png"); uploaded.Code != http.StatusOK {
		t.Fatalf("the upload was refused: %d (%s)", uploaded.Code, uploaded.Body.String())
	}

	path := "/v1/users/" + user.NebulaUUID.String()
	first := harness.get(t, path, nil)
	wantStatus(t, first, http.StatusOK)
	if got := first.Header().Get("Cache-Control"); got != profileCache {
		t.Fatalf("Cache-Control = %q, want %q", got, profileCache)
	}
	etag := first.Header().Get("ETag")
	if etag == "" {
		t.Fatal("the profile has no ETag")
	}
	profile := decodeBody[profileJSON](t, first)
 audit/code-fixes
	// The profile is the account that was seeded, under the name the harness
	// minted for it: names are unique inside one type in the shared database.
 main
	if profile.UUID != user.NebulaUUID.String() || profile.Name != user.DisplayName {
		t.Fatalf("unexpected profile: %+v", profile)
	}
	if profile.AccountType != "microsoft" {
		t.Fatalf("accountType = %q, want microsoft", profile.AccountType)
	}
	if profile.Skin == nil || profile.Skin.Model != "slim" || profile.Skin.Width != 64 {
		t.Fatalf("the profile carries no skin: %+v", profile.Skin)
	}
	// No token, no session and no internal id reaches a public profile.
	if strings.Contains(first.Body.String(), "nb_") {
		t.Fatalf("the profile carries a token: %s", first.Body.String())
	}

	notModified := harness.get(t, path, map[string]string{"If-None-Match": etag})
	wantStatus(t, notModified, http.StatusNotModified)
	if notModified.Body.Len() != 0 {
		t.Fatalf("the 304 carries a body: %s", notModified.Body.String())
	}
	// A weak ETag is the same representation.
	weak := harness.get(t, path, map[string]string{"If-None-Match": "W/" + etag})
	wantStatus(t, weak, http.StatusNotModified)
	// Another value is not a match.
	other := harness.get(t, path, map[string]string{"If-None-Match": `"not-this-one"`})
	wantStatus(t, other, http.StatusOK)

	unknown := harness.get(t, "/v1/users/"+randomUUID(t).String(), nil)
	wantStatus(t, unknown, http.StatusNotFound)
	if code := errorCode(t, unknown); code != "user_not_found" {
		t.Fatalf("error = %q, want user_not_found", code)
	}
	malformed := harness.get(t, "/v1/users/not-a-uuid", nil)
	wantStatus(t, malformed, http.StatusBadRequest)
	if code := errorCode(t, malformed); code != "invalid_request" {
		t.Fatalf("error = %q, want invalid_request", code)
	}
}

// TestSkinFileOfAUserWithoutASkin is the 404 of §6.4, which is not the 500 of
// a row that names a file the disk does not have.
func TestSkinFileOfAUserWithoutASkin(t *testing.T) {
	harness := newHarness(t)
	user := harness.seedUser(t, nil)

	recorder := harness.get(t, "/v1/users/"+user.NebulaUUID.String()+"/skin.png", nil)
	wantStatus(t, recorder, http.StatusNotFound)
	if code := errorCode(t, recorder); code != "skin_not_found" {
		t.Fatalf("error = %q, want skin_not_found", code)
	}
	unknown := harness.get(t, "/v1/users/"+randomUUID(t).String()+"/skin.png", nil)
	wantStatus(t, unknown, http.StatusNotFound)
	if code := errorCode(t, unknown); code != "user_not_found" {
		t.Fatalf("error = %q, want user_not_found", code)
	}
}

// TestLookupOne is the mod's single lookup (§2.4).
func TestLookupOne(t *testing.T) {
	harness := newHarness(t)
	minecraft := randomUUID(t)
	user := harness.seedUser(t, &minecraft)
	session := harness.seedSession(t, user.ID)
	if uploaded := harness.upload(t, session.Access, "classic", pngBytes(t, 64, 64, false, 0x34), "image/png"); uploaded.Code != http.StatusOK {
		t.Fatalf("the upload was refused: %d", uploaded.Code)
	}

	path := "/v1/lookup/minecraft/" + minecraft.String()
	found := harness.get(t, path, nil)
	wantStatus(t, found, http.StatusOK)
	if got := found.Header().Get("Cache-Control"); got != lookupCache {
		t.Fatalf("Cache-Control = %q, want %q", got, lookupCache)
	}
	answer := decodeBody[lookupOneJSON](t, found)
	if answer.NebulaUUID != user.NebulaUUID.String() {
		t.Fatalf("nebulaUuid = %q, want %q", answer.NebulaUUID, user.NebulaUUID.String())
	}
	if answer.Skin == nil || answer.Skin.Model != "classic" {
		t.Fatalf("the answer carries no skin: %+v", answer.Skin)
	}

	stranger := harness.get(t, "/v1/lookup/minecraft/"+randomUUID(t).String(), nil)
	wantStatus(t, stranger, http.StatusNotFound)
	if code := errorCode(t, stranger); code != "not_linked" {
		t.Fatalf("error = %q, want not_linked", code)
	}
	malformed := harness.get(t, "/v1/lookup/minecraft/not-a-uuid", nil)
	wantStatus(t, malformed, http.StatusBadRequest)
}

// TestLookupBatch is the tab list's lookup (§2.4): the results follow the
// request, one entry per distinct UUID, and a UUID that is not linked is
// absent rather than invented.
func TestLookupBatch(t *testing.T) {
	harness := newHarness(t)
	first := randomUUID(t)
	second := randomUUID(t)
	firstUser := harness.seedUser(t, &first)
	secondUser := harness.seedUser(t, &second)
	stranger := randomUUID(t)

	body := map[string]any{
		"minecraftUuids": []string{first.String(), second.String(), first.String(), stranger.String()},
	}
	recorder := harness.request(t, http.MethodPost, "/v1/lookup/minecraft", body, nil)
	wantStatus(t, recorder, http.StatusOK)
	if got := recorder.Header().Get("Cache-Control"); got != lookupCache {
		t.Fatalf("Cache-Control = %q, want %q", got, lookupCache)
	}
	answer := decodeBody[lookupBatchResponse](t, recorder)
	if len(answer.Results) != 2 {
		t.Fatalf("the answer holds %d results, want 2: %+v", len(answer.Results), answer.Results)
	}
	if answer.Results[0].MinecraftUUID != first.String() || answer.Results[0].NebulaUUID != firstUser.NebulaUUID.String() {
		t.Fatalf("the first result is %+v, want %s", answer.Results[0], first.String())
	}
	if answer.Results[1].MinecraftUUID != second.String() || answer.Results[1].NebulaUUID != secondUser.NebulaUUID.String() {
		t.Fatalf("the second result is %+v, want %s", answer.Results[1], second.String())
	}
	// A user without a skin is still linked, and its skin is null.
	if answer.Results[0].Skin != nil || answer.Results[1].Skin != nil {
		t.Fatalf("a user without a skin answered one: %+v", answer.Results)
	}

	// A batch counts as 64 lookups, so the next one in the same minute is
	// refused with the contract's 429.
	limited := harness.request(t, http.MethodPost, "/v1/lookup/minecraft", body, nil)
	wantStatus(t, limited, http.StatusTooManyRequests)
	if got := limited.Header().Get("Retry-After"); got == "" || got == "0" {
		t.Fatalf("Retry-After = %q", got)
	}
	if code := errorCode(t, limited); code != "rate_limited" {
		t.Fatalf("error = %q, want rate_limited", code)
	}

	// The next minute allows one batch again.
	harness.clock.Advance(time.Minute)
	again := harness.request(t, http.MethodPost, "/v1/lookup/minecraft", body, nil)
	wantStatus(t, again, http.StatusOK)
}

// TestLookupBatchRefusesBadInput is §6.4 and §9: the batch is capped at 64,
// and every UUID is validated before the database is asked.
func TestLookupBatchRefusesBadInput(t *testing.T) {
	harness := newHarness(t)
	tooMany := make([]string, 0, maxLookupUUIDs+1)
	for i := 0; i < maxLookupUUIDs+1; i++ {
		tooMany = append(tooMany, randomUUID(t).String())
	}

	cases := []struct {
		name string
		body any
		code string
	}{
		{"an empty list", map[string]any{"minecraftUuids": []string{}}, "invalid_request"},
		{"no field at all", map[string]any{}, "invalid_request"},
		{"a UUID that is not a UUID", map[string]any{"minecraftUuids": []string{"not-a-uuid"}}, "invalid_request"},
		{"more than 64 UUIDs", map[string]any{"minecraftUuids": tooMany}, "too_many"},
		{"a body that is not JSON", "this is not JSON", "invalid_request"},
	}
	for _, testCase := range cases {
		// Every case gets its own window, because a batch spends the whole
		// budget of one.
		harness.clock.Advance(time.Minute)
		recorder := harness.request(t, http.MethodPost, "/v1/lookup/minecraft", testCase.body, nil)
		wantStatus(t, recorder, http.StatusBadRequest)
		if code := errorCode(t, recorder); code != testCase.code {
			t.Fatalf("%s: error = %q, want %q", testCase.name, code, testCase.code)
		}
	}
}

// TestTheBatchAndTheSingleLookupHaveSeparateBudgets is §5: the batch and the
// single lookup are two keys of one limiter, and neither spends the other's
// budget. A refused batch spends its own window before its body is read, so a
// client that sends a broken body cannot flood this service.
func TestTheBatchAndTheSingleLookupHaveSeparateBudgets(t *testing.T) {
	harness := newHarness(t)
	single := "/v1/lookup/minecraft/" + randomUUID(t).String()
	batch := map[string]any{"minecraftUuids": []string{randomUUID(t).String()}}
	oneBatch := func() int {
		return harness.request(t, http.MethodPost, "/v1/lookup/minecraft", batch, nil).Code
	}
	oneLookup := func() int {
		return harness.get(t, single, nil).Code
	}

	// The batch spends its window, and the lookup keeps its own.
	if code := oneBatch(); code != http.StatusOK {
		t.Fatalf("the first batch = %d, want 200", code)
	}
	if code := oneBatch(); code != http.StatusTooManyRequests {
		t.Fatalf("the second batch = %d, want 429", code)
	}
	if code := oneLookup(); code != http.StatusNotFound {
		t.Fatalf("a spent batch took the lookup budget: %d", code)
	}

	// A batch that is refused spends the same window, because the window is
	// spent before the body is read.
	harness.clock.Advance(time.Minute)
	empty := harness.request(t, http.MethodPost, "/v1/lookup/minecraft",
		map[string]any{"minecraftUuids": []string{}}, nil)
	wantStatus(t, empty, http.StatusBadRequest)
	if code := oneBatch(); code != http.StatusTooManyRequests {
		t.Fatalf("a refused batch did not spend its window: %d", code)
	}

	// The other way round: sixty single lookups do not take the batch's
	// window.
	harness.clock.Advance(time.Minute)
	for i := 0; i < ruleLookup.Count; i++ {
		if code := oneLookup(); code != http.StatusNotFound {
			t.Fatalf("lookup %d = %d, want 404", i+1, code)
		}
	}
	wantStatus(t, harness.get(t, single, nil), http.StatusTooManyRequests)
	if code := oneBatch(); code != http.StatusOK {
		t.Fatalf("a spent lookup took the batch budget: %d", code)
	}
}

// TestPublicReadsAreLimited is §5: the lookup rule is 60 per minute per
// address, and the refusal carries the Retry-After of §6.6.
func TestPublicReadsAreLimited(t *testing.T) {
	harness := newHarness(t)
	stranger := randomUUID(t)
	path := "/v1/lookup/minecraft/" + stranger.String()

	for i := 0; i < ruleLookup.Count; i++ {
		if recorder := harness.get(t, path, nil); recorder.Code != http.StatusNotFound {
			t.Fatalf("request %d = %d, want 404", i+1, recorder.Code)
		}
	}
	limited := harness.get(t, path, nil)
	wantStatus(t, limited, http.StatusTooManyRequests)
	if code := errorCode(t, limited); code != "rate_limited" {
		t.Fatalf("error = %q, want rate_limited", code)
	}
	if got := limited.Header().Get("Retry-After"); got == "" || got == "0" {
		t.Fatalf("Retry-After = %q", got)
	}

	// The public profile has its own budget, so it is still served.
	user := harness.seedUser(t, nil)
	if recorder := harness.get(t, "/v1/users/"+user.NebulaUUID.String(), nil); recorder.Code != http.StatusOK {
		t.Fatalf("the profile was refused by the lookup budget: %d", recorder.Code)
	}
}

// TestThePublicProfileNeverCarriesALink is §9.1: a public read is by Nebula
// UUID, and it never answers another user's Minecraft link, email or token.
func TestThePublicProfileNeverCarriesALink(t *testing.T) {
	harness := newHarness(t)
	minecraft := randomUUID(t)
	user := harness.seedUser(t, &minecraft)
	session := harness.seedSession(t, user.ID)

	recorder := harness.get(t, "/v1/users/"+user.NebulaUUID.String(), nil)
	wantStatus(t, recorder, http.StatusOK)
	body := recorder.Body.String()
	if strings.Contains(body, minecraft.String()) {
		t.Fatalf("the public profile carries the Minecraft UUID: %s", body)
	}
	if strings.Contains(body, "nb_at_") || strings.Contains(body, "nb_rt_") {
		t.Fatalf("the public profile carries a token: %s", body)
	}
	if strings.Contains(body, session.Access) || strings.Contains(body, session.Refresh) {
		t.Fatalf("the public profile carries the caller's token: %s", body)
	}
	if strings.Contains(body, "email") {
		t.Fatalf("the public profile names an email: %s", body)
	}
}

// TestTheWindowIsTheClientBehindATrustedProxy is §5 and §9.8 over the real
// handler: two clients behind one proxy have two windows.
func TestTheWindowIsTheClientBehindATrustedProxy(t *testing.T) {
	harness := newHarnessWith(t, &siteMock{}, []netip.Prefix{prefixOf(t, "192.0.2.0/24")})
	body := map[string]any{"minecraftUuids": []string{randomUUID(t).String()}}
	batch := func(forwarded string) int {
		headers := map[string]string{"X-Forwarded-For": forwarded}
		return harness.request(t, http.MethodPost, "/v1/lookup/minecraft", body, headers).Code
	}

	// Every httptest request comes from 192.0.2.1, which is on the trusted
	// list, so the forwarded address is read.
	if code := batch("203.0.113.7"); code != http.StatusOK {
		t.Fatalf("the first client = %d, want 200", code)
	}
	if code := batch("203.0.113.7"); code != http.StatusTooManyRequests {
		t.Fatalf("the same client again = %d, want 429", code)
	}
	if code := batch("203.0.113.8"); code != http.StatusOK {
		t.Fatalf("another client = %d, want 200", code)
	}
}

// TestAForgedHeaderCannotChooseTheWindow is the other half of §9.8: without a
// trusted proxy the header is not read, so two forgeries are one window.
func TestAForgedHeaderCannotChooseTheWindow(t *testing.T) {
	harness := newHarness(t)
	body := map[string]any{"minecraftUuids": []string{randomUUID(t).String()}}
	batch := func(forwarded string) int {
		headers := map[string]string{"X-Forwarded-For": forwarded}
		return harness.request(t, http.MethodPost, "/v1/lookup/minecraft", body, headers).Code
	}

	if code := batch("203.0.113.7"); code != http.StatusOK {
		t.Fatalf("the first batch = %d, want 200", code)
	}
	if code := batch("203.0.113.8"); code != http.StatusTooManyRequests {
		t.Fatalf("a forged header opened a new window: %d, want 429", code)
	}
}

// TestAnUnknownIdentifierIsNotAUser is §9.7: there is no endpoint that lists
// users, so a UUID is the only way in.
func TestAnUnknownIdentifierIsNotAUser(t *testing.T) {
	harness := newHarness(t)
	recorder := harness.get(t, "/v1/users", nil)
	wantStatus(t, recorder, http.StatusNotFound)
	if message := decodeBody[errorBody](t, recorder).Message; message != "no such endpoint" {
		t.Fatalf("GET /v1/users answered %q, which is not the unknown endpoint", message)
	}

	// A batch of one unknown account is a 200 with no results, not a 404: that
	// is what a tab list asks for.
	body := map[string]any{"minecraftUuids": []string{randomUUID(t).String()}}
	empty := harness.request(t, http.MethodPost, "/v1/lookup/minecraft", body, nil)
	wantStatus(t, empty, http.StatusOK)
	if answer := decodeBody[lookupBatchResponse](t, empty); len(answer.Results) != 0 {
		t.Fatalf("the batch invented %d results", len(answer.Results))
	}
}

// TestAMalformedUUIDIsNotAUser is the validation of §9.1: a value that is not
// a UUID is a 400, and never a lookup of something else.
func TestAMalformedUUIDIsNotAUser(t *testing.T) {
	harness := newHarness(t)
	for _, path := range []string{
		"/v1/users/7c9e6679-7425-40de-944b-e07fc1f90ae",
		"/v1/users/zzzz6679-7425-40de-944b-e07fc1f90ae7",
		"/v1/users/%20",
	} {
		recorder := harness.get(t, path, nil)
		wantStatus(t, recorder, http.StatusBadRequest)
		if code := errorCode(t, recorder); code != "invalid_request" {
			t.Fatalf("%s: error = %q, want invalid_request", path, code)
		}
	}
	// A UUID without dashes is accepted, because the contract writes one
	// form and a client may send the other.
	uuid, err := id.ParseUUID("7c9e6679742540de944be07fc1f90ae7")
	if err != nil {
		t.Fatalf("ParseUUID: %v", err)
	}
	recorder := harness.get(t, "/v1/users/"+uuid.String(), nil)
	if recorder.Code == http.StatusBadRequest {
		t.Fatalf("a UUID with dashes was refused: %s", recorder.Body.String())
	}
}
