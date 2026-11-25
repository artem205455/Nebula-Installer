package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nebula-client/installer/skins/internal/id"
	"github.com/nebula-client/installer/skins/internal/siteauth"
	"github.com/nebula-client/installer/skins/internal/store"
)

// siteCookie is the cookie the site's session travels in (§5).
func siteCookie(session string) *http.Cookie {
	return &http.Cookie{Name: siteSessionCookie, Value: session}
}

// TestTheRoutesAreRegistered is the wiring check: every path of §6 is asked
// and none of them may answer the unknown endpoint, which is what a pattern
// that was never registered answers.
func TestTheRoutesAreRegistered(t *testing.T) {
	harness := newHarness(t)
	uuid := "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/healthz"},
		{http.MethodPost, "/v1/link/start"},
		{http.MethodGet, "/v1/link/a-state-that-was-never-made"},
		{http.MethodPost, "/v1/link/confirm"},
		{http.MethodGet, "/v1/me"},
		{http.MethodPost, "/v1/me/skin"},
		{http.MethodDelete, "/v1/me/skin"},
		{http.MethodPost, "/v1/tokens/refresh"},
		{http.MethodPost, "/v1/logout"},
		{http.MethodGet, "/v1/users/" + uuid},
		{http.MethodGet, "/v1/users/" + uuid + "/skin.png"},
		{http.MethodGet, "/v1/lookup/minecraft/" + uuid},
		{http.MethodPost, "/v1/lookup/minecraft"},
	}
	for _, testCase := range cases {
		recorder := harness.request(t, testCase.method, testCase.path, nil, nil)
		if recorder.Code == http.StatusNotFound {
			if body := decodeBody[errorBody](t, recorder); body.Message == "no such endpoint" {
				t.Fatalf("%s %s is not registered", testCase.method, testCase.path)
			}
		}
	}
}

// TestTheLinkLifecycle is §6.2 and §6.3 end to end: one attempt, one
// confirmation from the site, one pair, and nothing twice.
func TestTheLinkLifecycle(t *testing.T) {
	harness := newHarness(t)
	minecraft := randomUUID(t)
	harness.site.set(siteauth.Verified{MinecraftUUID: minecraft, DisplayName: "Kirill"})

	started := harness.request(t, http.MethodPost, "/v1/link/start", map[string]any{
		"minecraftUuid": minecraft.String(),
		"name":          "Kirill",
		"return":        "http://127.0.0.1:51234/nebula",
	}, nil)
	wantStatus(t, started, http.StatusCreated)
	if got := started.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	begin := decodeBody[linkStartResponse](t, started)
	if begin.State == "" || !validCode(begin.Code) {
		t.Fatalf("unexpected answer: %+v", begin)
	}
	if begin.ExpiresIn != int(store.LinkLifetime/time.Second) {
		t.Fatalf("expiresIn = %d, want 600", begin.ExpiresIn)
	}
	// The page a player confirms the code on is the website's own address,
	// and the API is a prefix on the distribution server: the two are never
	// the same address.
	if want := "https://nebula.example.test/link?code=" + begin.Code; begin.URL != want {
		t.Fatalf("url = %q, want %q", begin.URL, want)
	}

	pending := harness.get(t, "/v1/link/"+begin.State, nil)
	wantStatus(t, pending, http.StatusOK)
	if poll := decodeBody[linkPollResponse](t, pending); poll.Status != "pending" || poll.Tokens != nil {
		t.Fatalf("unexpected poll: %+v", poll)
	}

	confirmed := harness.request(t, http.MethodPost, "/v1/link/confirm",
		map[string]any{"code": begin.Code}, nil, siteCookie("site-session-1"))
	wantStatus(t, confirmed, http.StatusOK)
	link := decodeBody[linkConfirmResponse](t, confirmed)
	if !link.Linked || link.MinecraftUUID != minecraft.String() || link.NebulaUUID == "" {
		t.Fatalf("unexpected link: %+v", link)
	}
	if calls := harness.site.callCount(); calls != 1 {
		t.Fatalf("the site verifier was asked %d times, want 1", calls)
	}

	polled := harness.get(t, "/v1/link/"+begin.State, nil)
	wantStatus(t, polled, http.StatusOK)
	answer := decodeBody[linkPollResponse](t, polled)
	if answer.Status != "confirmed" || answer.Tokens == nil || answer.User == nil {
		t.Fatalf("unexpected poll: %+v", answer)
	}
	if answer.User.UUID != link.NebulaUUID || answer.User.Name != "Kirill" {
		t.Fatalf("unexpected user: %+v", answer.User)
	}
	if answer.User.AccountType != store.AccountMicrosoft || answer.User.Skin != nil {
		t.Fatalf("unexpected user: %+v", answer.User)
	}
	if !strings.HasPrefix(answer.Tokens.Access, id.PrefixAccess) ||
		!strings.HasPrefix(answer.Tokens.Refresh, id.PrefixRefresh) {
		t.Fatalf("unexpected tokens: %+v", answer.Tokens)
	}
	if answer.Tokens.ExpiresIn <= 0 || answer.Tokens.ExpiresIn > int(store.AccessLifetime/time.Second) {
		t.Fatalf("expiresIn = %d", answer.Tokens.ExpiresIn)
	}

	// The pair is returned once: the attempt is over.
	gone := harness.get(t, "/v1/link/"+begin.State, nil)
	wantStatus(t, gone, http.StatusGone)
	if poll := decodeBody[linkPollResponse](t, gone); poll.Status != "expired" || poll.Tokens != nil {
		t.Fatalf("unexpected poll: %+v", poll)
	}

	// The pair works.
	me := harness.get(t, "/v1/me", bearer(answer.Tokens.Access))
	wantStatus(t, me, http.StatusOK)
	if profile := decodeBody[meResponse](t, me); profile.User.UUID != link.NebulaUUID {
		t.Fatalf("unexpected me: %+v", profile)
	}

	// The same Minecraft account refuses a second attempt with the link it
	// already has.
	again := harness.request(t, http.MethodPost, "/v1/link/start", map[string]any{
		"minecraftUuid": minecraft.String(),
		"name":          "Kirill",
		"return":        "http://127.0.0.1:51234/nebula",
	}, nil)
	wantStatus(t, again, http.StatusConflict)
	conflict := decodeBody[errorBody](t, again)
	if conflict.Error != "already_linked" || conflict.NebulaUUID != link.NebulaUUID {
		t.Fatalf("unexpected conflict: %+v", conflict)
	}
}

// TestTheLogCarriesNoSecret is §9.9: the state, the code and the pair never
// reach the service's own output.
func TestTheLogCarriesNoSecret(t *testing.T) {
	harness := newHarness(t)
	minecraft := randomUUID(t)
	harness.site.set(siteauth.Verified{MinecraftUUID: minecraft, DisplayName: "Kirill"})

	started := harness.request(t, http.MethodPost, "/v1/link/start", map[string]any{
		"minecraftUuid": minecraft.String(),
		"name":          "Kirill",
		"return":        "http://127.0.0.1:51234/nebula",
	}, map[string]string{
		// A header the client wrote never becomes a log line: the log keeps
		// the method, the route, the status and the duration (§9.9).
		"X-Forwarded-For": "203.0.113.99",
		"X-Real-IP":       "198.51.100.99",
	})
	wantStatus(t, started, http.StatusCreated)
	begin := decodeBody[linkStartResponse](t, started)

	confirmed := harness.request(t, http.MethodPost, "/v1/link/confirm",
		map[string]any{"code": begin.Code}, nil, siteCookie("site-session-secret"))
	wantStatus(t, confirmed, http.StatusOK)

	polled := harness.get(t, "/v1/link/"+begin.State, nil)
	wantStatus(t, polled, http.StatusOK)
	answer := decodeBody[linkPollResponse](t, polled)
	if answer.Tokens == nil {
		t.Fatalf("unexpected poll: %+v", answer)
	}

	logs := harness.logs.String()
	if logs == "" {
		t.Fatal("the service wrote no log at all")
	}
	secrets := []struct {
		name   string
		secret string
	}{
		{"the state", begin.State},
		{"the code", begin.Code},
		{"the access token", answer.Tokens.Access},
		{"the refresh token", answer.Tokens.Refresh},
		{"the site session", "site-session-secret"},
		{"the Minecraft UUID", minecraft.String()},
		{"a forwarded header", "203.0.113.99"},
		{"a real address header", "198.51.100.99"},
	}
	for _, secret := range secrets {
		if strings.Contains(logs, secret.secret) {
			t.Fatalf("the log carries %s", secret.name)
		}
	}
	// The route is what the log carries, which is what makes it useful and
	// safe at once.
	if !strings.Contains(logs, "/v1/link/{state}") {
		t.Fatalf("the log does not name the route: %s", logs)
	}
}

func TestLinkStartRefusesBadInput(t *testing.T) {
	harness := newHarness(t)
	minecraft := randomUUID(t)
	good := minecraft.String()
	cases := []struct {
		name string
		body any
	}{
		{"a Minecraft UUID that is not a UUID", map[string]any{"minecraftUuid": "not-a-uuid", "name": "Kirill", "return": "http://127.0.0.1:1/nebula"}},
		{"an empty name", map[string]any{"minecraftUuid": good, "name": "", "return": "http://127.0.0.1:1/nebula"}},
		{"a name that is too long", map[string]any{"minecraftUuid": good, "name": "seventeen_chars_x", "return": "http://127.0.0.1:1/nebula"}},
		{"a name with a dash", map[string]any{"minecraftUuid": good, "name": "Kir-ill", "return": "http://127.0.0.1:1/nebula"}},
		{"a return that is not an address", map[string]any{"minecraftUuid": good, "name": "Kirill", "return": "not an address"}},
		{"a return with another scheme", map[string]any{"minecraftUuid": good, "name": "Kirill", "return": "file:///etc/passwd"}},
		{"a return to another host", map[string]any{"minecraftUuid": good, "name": "Kirill", "return": "http://example.com:51234/nebula"}},
		{"a return to a public address", map[string]any{"minecraftUuid": good, "name": "Kirill", "return": "http://8.8.8.8:53/nebula"}},
		{"a return without a port", map[string]any{"minecraftUuid": good, "name": "Kirill", "return": "http://localhost/nebula"}},
		{"a return with a fragment", map[string]any{"minecraftUuid": good, "name": "Kirill", "return": "http://localhost:51234/nebula#evil"}},
		{"a body that is not JSON", "this is not JSON"},
	}
	for _, testCase := range cases {
		recorder := harness.request(t, http.MethodPost, "/v1/link/start", testCase.body, nil)
		wantStatus(t, recorder, http.StatusBadRequest)
		if code := errorCode(t, recorder); code != "invalid_request" {
			t.Fatalf("%s: error = %q, want invalid_request", testCase.name, code)
		}
	}
}

// TestTheJSONBodyIsBounded is §9: a JSON body larger than the endpoint
// accepts is a 413 with the contract's shape, and it is never decoded.
func TestTheJSONBodyIsBounded(t *testing.T) {
	harness := newHarness(t)
	huge := `{"minecraftUuid":"` + strings.Repeat("a", int(maxLinkBody)) +
		`","name":"Kirill","return":"http://127.0.0.1:1/nebula"}`
	recorder := harness.request(t, http.MethodPost, "/v1/link/start", huge, nil)
	wantStatus(t, recorder, http.StatusRequestEntityTooLarge)
	if code := errorCode(t, recorder); code != "too_large" {
		t.Fatalf("error = %q, want too_large", code)
	}

	// The refresh endpoint reads its own, larger, body: eight kibibytes.
	refresh := `{"refresh":"` + strings.Repeat("a", int(maxJSONBody)) + `"}`
	bigger := harness.request(t, http.MethodPost, "/v1/tokens/refresh", refresh, nil)
	wantStatus(t, bigger, http.StatusRequestEntityTooLarge)
	if code := errorCode(t, bigger); code != "too_large" {
		t.Fatalf("error = %q, want too_large", code)
	}
}

func TestLinkConfirmNeedsTheSiteSession(t *testing.T) {
	harness := newHarness(t)
	minecraft := randomUUID(t)
	harness.site.set(siteauth.Verified{MinecraftUUID: minecraft, DisplayName: "Kirill"})

	started := harness.request(t, http.MethodPost, "/v1/link/start", map[string]any{
		"minecraftUuid": minecraft.String(),
		"name":          "Kirill",
		"return":        "http://127.0.0.1:51234/nebula",
	}, nil)
	wantStatus(t, started, http.StatusCreated)
	begin := decodeBody[linkStartResponse](t, started)

	// No cookie: the site's session is the proof, and there is none.
	withoutCookie := harness.request(t, http.MethodPost, "/v1/link/confirm",
		map[string]any{"code": begin.Code}, nil)
	wantStatus(t, withoutCookie, http.StatusUnauthorized)
	if calls := harness.site.callCount(); calls != 0 {
		t.Fatalf("the verifier was asked without a session: %d calls", calls)
	}

	// An empty cookie is no session either.
	emptyCookie := harness.request(t, http.MethodPost, "/v1/link/confirm",
		map[string]any{"code": begin.Code}, nil, siteCookie(""))
	wantStatus(t, emptyCookie, http.StatusUnauthorized)

	// A code that no attempt has is a 404.
	unknown := harness.request(t, http.MethodPost, "/v1/link/confirm",
		map[string]any{"code": "NBL-AAAA-AAAA"}, nil, siteCookie("site-session-1"))
	wantStatus(t, unknown, http.StatusNotFound)
	if code := errorCode(t, unknown); code != "code_unknown" {
		t.Fatalf("error = %q, want code_unknown", code)
	}

	// A code of the wrong shape is refused before the site is asked.
	malformed := harness.request(t, http.MethodPost, "/v1/link/confirm",
		map[string]any{"code": "hello"}, nil, siteCookie("site-session-1"))
	wantStatus(t, malformed, http.StatusBadRequest)

	// The site proves another Minecraft account: the attempt is refused and
	// nothing is created.
	other := randomUUID(t)
	harness.site.set(siteauth.Verified{MinecraftUUID: other, DisplayName: "Kirill"})
	mismatch := harness.request(t, http.MethodPost, "/v1/link/confirm",
		map[string]any{"code": begin.Code}, nil, siteCookie("site-session-1"))
	wantStatus(t, mismatch, http.StatusConflict)
	if code := errorCode(t, mismatch); code != "uuid_mismatch" {
		t.Fatalf("error = %q, want uuid_mismatch", code)
	}

	// The right account completes the same attempt.
	harness.site.set(siteauth.Verified{MinecraftUUID: minecraft, DisplayName: "Kirill"})
	confirmed := harness.request(t, http.MethodPost, "/v1/link/confirm",
		map[string]any{"code": begin.Code}, nil, siteCookie("site-session-1"))
	wantStatus(t, confirmed, http.StatusOK)

	// A second confirmation is refused, and makes no second user.
	second := harness.request(t, http.MethodPost, "/v1/link/confirm",
		map[string]any{"code": begin.Code}, nil, siteCookie("site-session-1"))
	wantStatus(t, second, http.StatusConflict)
	if code := errorCode(t, second); code != "already_linked" {
		t.Fatalf("error = %q, want already_linked", code)
	}
	var users int
	if err := harness.database.SQL().QueryRow(
		`SELECT COUNT(*) FROM users WHERE minecraft_uuid = ?`, minecraft[:]).Scan(&users); err != nil {
		t.Fatalf("count the users: %v", err)
	}
	if users != 1 {
		t.Fatalf("the database holds %d users for the account, want 1", users)
	}
}

func TestLinkConfirmRefusesExpiredCode(t *testing.T) {
	harness := newHarness(t)
	minecraft := randomUUID(t)
	harness.site.set(siteauth.Verified{MinecraftUUID: minecraft, DisplayName: "Kirill"})

	state, err := id.NewState()
	if err != nil {
		t.Fatalf("NewState: %v", err)
	}
	code, err := id.NewCode()
	if err != nil {
		t.Fatalf("NewCode: %v", err)
	}
	harness.insertAttempt(t, state, code, minecraft, "Kirill", time.Now().UTC().Add(-time.Minute))

	expired := harness.request(t, http.MethodPost, "/v1/link/confirm",
		map[string]any{"code": code}, nil, siteCookie("site-session-1"))
	wantStatus(t, expired, http.StatusGone)
	if got := errorCode(t, expired); got != "code_expired" {
		t.Fatalf("error = %q, want code_expired", got)
	}

	polled := harness.get(t, "/v1/link/"+state, nil)
	wantStatus(t, polled, http.StatusGone)
}

func TestLinkConfirmWithoutAVerifier(t *testing.T) {
	harness := newHarnessWithSite(t, siteauth.Unconfigured{})
	minecraft := randomUUID(t)

	started := harness.request(t, http.MethodPost, "/v1/link/start", map[string]any{
		"minecraftUuid": minecraft.String(),
		"name":          "Kirill",
		"return":        "http://127.0.0.1:51234/nebula",
	}, nil)
	wantStatus(t, started, http.StatusCreated)
	begin := decodeBody[linkStartResponse](t, started)

	confirmed := harness.request(t, http.MethodPost, "/v1/link/confirm",
		map[string]any{"code": begin.Code}, nil, siteCookie("site-session-1"))
	wantStatus(t, confirmed, http.StatusServiceUnavailable)
	if code := errorCode(t, confirmed); code != "site_auth_unavailable" {
		t.Fatalf("error = %q, want site_auth_unavailable", code)
	}
	var users int
	if err := harness.database.SQL().QueryRow(
		`SELECT COUNT(*) FROM users WHERE minecraft_uuid = ?`, minecraft[:]).Scan(&users); err != nil {
		t.Fatalf("count the users: %v", err)
	}
	if users != 0 {
		t.Fatalf("a confirmation without a verifier made %d users", users)
	}
}

// TestLinkConfirmRefusesAnUnusableName is the site's own data being wrong: a
// name this service cannot store is a refusal, never a stored one.
func TestLinkConfirmRefusesAnUnusableName(t *testing.T) {
	harness := newHarness(t)
	minecraft := randomUUID(t)
	harness.site.set(siteauth.Verified{MinecraftUUID: minecraft, DisplayName: "not a minecraft name"})

	started := harness.request(t, http.MethodPost, "/v1/link/start", map[string]any{
		"minecraftUuid": minecraft.String(),
		"name":          "Kirill",
		"return":        "http://127.0.0.1:51234/nebula",
	}, nil)
	wantStatus(t, started, http.StatusCreated)
	begin := decodeBody[linkStartResponse](t, started)

	confirmed := harness.request(t, http.MethodPost, "/v1/link/confirm",
		map[string]any{"code": begin.Code}, nil, siteCookie("site-session-1"))
	wantStatus(t, confirmed, http.StatusServiceUnavailable)
}

func TestLinkStateUnknown(t *testing.T) {
	harness := newHarness(t)
	recorder := harness.get(t, "/v1/link/a-state-that-was-never-made", nil)
	wantStatus(t, recorder, http.StatusNotFound)
	if code := errorCode(t, recorder); code != "not_found" {
		t.Fatalf("error = %q, want not_found", code)
	}
	// A state that is far too long is refused without a database lookup.
	long := harness.get(t, "/v1/link/"+strings.Repeat("a", maxState+1), nil)
	wantStatus(t, long, http.StatusNotFound)
}

// TestLinkPollDoesNotHandOutThePairTwice is the single-use rule of §6.3 under
// concurrency: one poll gets the pair, the rest are refused.
func TestLinkPollDoesNotHandOutThePairTwice(t *testing.T) {
	harness := newHarness(t)
	minecraft := randomUUID(t)
	harness.site.set(siteauth.Verified{MinecraftUUID: minecraft, DisplayName: "Kirill"})

	started := harness.request(t, http.MethodPost, "/v1/link/start", map[string]any{
		"minecraftUuid": minecraft.String(),
		"name":          "Kirill",
		"return":        "http://127.0.0.1:51234/nebula",
	}, nil)
	wantStatus(t, started, http.StatusCreated)
	begin := decodeBody[linkStartResponse](t, started)

	confirmed := harness.request(t, http.MethodPost, "/v1/link/confirm",
		map[string]any{"code": begin.Code}, nil, siteCookie("site-session-1"))
	wantStatus(t, confirmed, http.StatusOK)

	var wait sync.WaitGroup
	var mu sync.Mutex
	pairs := 0
	for i := 0; i < 4; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			recorder := harness.get(t, "/v1/link/"+begin.State, nil)
			if recorder.Code != http.StatusOK {
				return
			}
			var poll linkPollResponse
			if err := json.Unmarshal(recorder.Body.Bytes(), &poll); err != nil {
				t.Errorf("the body is not JSON: %v", err)
				return
			}
			if poll.Tokens == nil {
				return
			}
			mu.Lock()
			pairs++
			mu.Unlock()
		}()
	}
	wait.Wait()
	if pairs != 1 {
		t.Fatalf("%d polls returned a token pair, want exactly 1", pairs)
	}
}

// TestTheSiteVerifierFailureIsAnswered is the verifier's own refusals.
func TestTheSiteVerifierFailureIsAnswered(t *testing.T) {
	harness := newHarness(t)
	minecraft := randomUUID(t)
	harness.site.set(siteauth.Verified{MinecraftUUID: minecraft, DisplayName: "Kirill"})

	started := harness.request(t, http.MethodPost, "/v1/link/start", map[string]any{
		"minecraftUuid": minecraft.String(),
		"name":          "Kirill",
		"return":        "http://127.0.0.1:51234/nebula",
	}, nil)
	wantStatus(t, started, http.StatusCreated)
	begin := decodeBody[linkStartResponse](t, started)

	harness.site.fail(siteauth.ErrUnauthorized)
	refused := harness.request(t, http.MethodPost, "/v1/link/confirm",
		map[string]any{"code": begin.Code}, nil, siteCookie("site-session-1"))
	wantStatus(t, refused, http.StatusUnauthorized)

	harness.site.fail(errors.New("the site does not answer"))
	broken := harness.request(t, http.MethodPost, "/v1/link/confirm",
		map[string]any{"code": begin.Code}, nil, siteCookie("site-session-1"))
	wantStatus(t, broken, http.StatusInternalServerError)
	if code := errorCode(t, broken); code != "internal" {
		t.Fatalf("error = %q, want internal", code)
	}

	// Nothing was created by a failure.
	var users int
	if err := harness.database.SQL().QueryRow(
		`SELECT COUNT(*) FROM users WHERE minecraft_uuid = ?`, minecraft[:]).Scan(&users); err != nil {
		t.Fatalf("count the users: %v", err)
	}
	if users != 0 {
		t.Fatalf("a failed confirmation made %d users", users)
	}
}

// TestTheLinkCodeIsFoundByItsCode is the store's half of §6.3 asked through
// the HTTP surface: the code the site types finds the attempt the launcher
// made, and the state finds the same row.
func TestTheLinkCodeIsFoundByItsCode(t *testing.T) {
	ctx := context.Background()
	harness := newHarness(t)
	minecraft := randomUUID(t)
	harness.site.set(siteauth.Verified{MinecraftUUID: minecraft, DisplayName: "Kirill"})

	started := harness.request(t, http.MethodPost, "/v1/link/start", map[string]any{
		"minecraftUuid": minecraft.String(),
		"name":          "Kirill",
		"return":        "http://127.0.0.1:51234/nebula",
	}, nil)
	wantStatus(t, started, http.StatusCreated)
	begin := decodeBody[linkStartResponse](t, started)

	byState, err := harness.database.LinkCodeByState(ctx, id.Hash(begin.State))
	if err != nil {
		t.Fatalf("LinkCodeByState: %v", err)
	}
	byCode, err := harness.database.LinkCodeByCode(ctx, id.Hash(begin.Code))
	if err != nil {
		t.Fatalf("LinkCodeByCode: %v", err)
	}
	if byState.StateHash == nil || string(byState.StateHash) != string(byCode.StateHash) {
		t.Fatal("the state and the code name two different attempts")
	}
	if byCode.Minecraft != minecraft {
		t.Fatalf("the attempt names %s, want %s", byCode.Minecraft.String(), minecraft.String())
	}
}


// TestTwoConfirmsOfOneCodeMakeOneUser is the race at the HTTP surface: two
// confirmations of one attempt arrive at once, exactly one answers, and the
// database holds one user — the attempt is one use of one state, whatever the
// timing is.
func TestTwoConfirmsOfOneCodeMakeOneUser(t *testing.T) {
	harness := newHarness(t)
	minecraft := randomUUID(t)
	harness.site.set(siteauth.Verified{MinecraftUUID: minecraft, DisplayName: "Kirill"})

	started := harness.request(t, http.MethodPost, "/v1/link/start", map[string]any{
		"minecraftUuid": minecraft.String(),
		"name":          "Kirill",
		"return":        "http://127.0.0.1:51234/nebula",
	}, nil)
	wantStatus(t, started, http.StatusCreated)
	begin := decodeBody[linkStartResponse](t, started)

	const callers = 2
	statuses := make([]int, callers)
	var wait sync.WaitGroup
	for index := 0; index < callers; index++ {
		wait.Add(1)
		go func(slot int) {
			defer wait.Done()
			answer := harness.request(t, http.MethodPost, "/v1/link/confirm",
				map[string]any{"code": begin.Code}, nil, siteCookie("site-session-1"))
			statuses[slot] = answer.Code
		}(index)
	}
	wait.Wait()

	confirmed := 0
	for _, status := range statuses {
		switch status {
		case http.StatusOK:
			confirmed++
		case http.StatusConflict, http.StatusGone:
			// The attempt was already confirmed or already over: both are
			// refusals, and neither is a second user.
		default:
			t.Fatalf("a confirmation answered %d", status)
		}
	}
	if confirmed != 1 {
		t.Fatalf("%d confirmations answered 200, want 1", confirmed)
	}

	var users int
	if err := harness.database.SQL().QueryRow(
		`SELECT COUNT(*) FROM users WHERE minecraft_uuid = ?`, minecraft[:]).Scan(&users); err != nil {
		t.Fatalf("count the users: %v", err)
	}
	if users != 1 {
		t.Fatalf("the database holds %d users, want 1", users)
	}

	polled := harness.get(t, "/v1/link/"+begin.State, nil)
	wantStatus(t, polled, http.StatusOK)
	answer := decodeBody[linkPollResponse](t, polled)
	if answer.Status != "confirmed" || answer.Tokens == nil {
		t.Fatalf("unexpected poll: %+v", answer)
	}
	gone := harness.get(t, "/v1/link/"+begin.State, nil)
	wantStatus(t, gone, http.StatusGone)
}

// TestAConfirmAfterThePairIsHandedOutIsOver is the replay the other way
// round: once the launcher has claimed the pair, the attempt is over, and a
// confirmation that arrives after it mints nothing.
func TestAConfirmAfterThePairIsHandedOutIsOver(t *testing.T) {
	harness := newHarness(t)
	minecraft := randomUUID(t)
	harness.site.set(siteauth.Verified{MinecraftUUID: minecraft, DisplayName: "Kirill"})

	started := harness.request(t, http.MethodPost, "/v1/link/start", map[string]any{
		"minecraftUuid": minecraft.String(),
		"name":          "Kirill",
		"return":        "http://127.0.0.1:51234/nebula",
	}, nil)
	wantStatus(t, started, http.StatusCreated)
	begin := decodeBody[linkStartResponse](t, started)

	confirmed := harness.request(t, http.MethodPost, "/v1/link/confirm",
		map[string]any{"code": begin.Code}, nil, siteCookie("site-session-1"))
	wantStatus(t, confirmed, http.StatusOK)
	first := decodeBody[linkConfirmResponse](t, confirmed)

	polled := harness.get(t, "/v1/link/"+begin.State, nil)
	wantStatus(t, polled, http.StatusOK)
	pair := decodeBody[linkPollResponse](t, polled)
	if pair.Tokens == nil || pair.User == nil || pair.User.UUID != first.NebulaUUID {
		t.Fatalf("unexpected pair: %+v", pair)
	}

	after := harness.request(t, http.MethodPost, "/v1/link/confirm",
		map[string]any{"code": begin.Code}, nil, siteCookie("site-session-1"))
	wantStatus(t, after, http.StatusGone)
	if code := errorCode(t, after); code != "code_expired" {
		t.Fatalf("error = %q, want code_expired", code)
	}
	again := harness.get(t, "/v1/link/"+begin.State, nil)
	wantStatus(t, again, http.StatusGone)

	// The pair that was handed out is the only one.
	var families int
	if err := harness.database.SQL().QueryRow(
		`SELECT COUNT(DISTINCT tokens.family) FROM tokens
		 JOIN users ON users.id = tokens.user_id
		 WHERE users.minecraft_uuid = ?`, minecraft[:]).Scan(&families); err != nil {
		t.Fatalf("count the families: %v", err)
	}
	if families != 1 {
		t.Fatalf("the account has %d token families, want 1", families)
	}
}
