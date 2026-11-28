package releaseserve

// The Skins API under SkinsPrefix: one path on the address this server already
// publishes, and every existing route left exactly as it was.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeSkins is the Skins service in a test: it answers every route it is
// given, and it records what reached it, including the header the API's own
// authentication travels in.
type fakeSkins struct {
	*httptest.Server
	mu      sync.Mutex
	methods []string
	paths   []string
	auth    []string
	body    []byte
}

func newFakeSkins(t *testing.T) *fakeSkins {
	t.Helper()
	fake := &fakeSkins{}
	fake.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		fake.mu.Lock()
		fake.methods = append(fake.methods, r.Method)
		fake.paths = append(fake.paths, r.URL.Path)
		fake.auth = append(fake.auth, r.Header.Get("Authorization"))
		fake.body = body
		fake.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"route":"` + r.URL.Path + `"}`))
	}))
	t.Cleanup(fake.Close)
	return fake
}

// last is what reached the service last.
func (f *fakeSkins) last() (method, path, auth string, body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.paths) == 0 {
		return "", "", "", nil
	}
	index := len(f.paths) - 1
	return f.methods[index], f.paths[index], f.auth[index], f.body
}

// TestTheSkinsAPIIsOnePathOnTheExistingServer proves the placement: the API
// answers on the address this server already publishes, under one prefix, and
// the service itself is reached with that prefix removed.
func TestTheSkinsAPIIsOnePathOnTheExistingServer(t *testing.T) {
	skins := newFakeSkins(t)
	s := newTestServer(t, func(c *Config) { c.SkinsURL = skins.URL })

	resp, body := get(t, s.http.URL+SkinsPrefix+"/v1/me", map[string]string{"Authorization": "Bearer nb_at_test"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d (%s)", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"route":"/v1/me"`) {
		t.Fatalf("the prefix did not reach the service removed: %s", body)
	}
	method, path, auth, _ := skins.last()
	if method != http.MethodGet || path != "/v1/me" {
		t.Fatalf("the service saw %s %s", method, path)
	}
	if auth != "Bearer nb_at_test" {
		t.Fatalf("the service saw the header %q", auth)
	}

	// Every existing route still answers on the same address.
	if resp, _ := get(t, s.http.URL+"/healthz", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("/healthz = %d", resp.StatusCode)
	}
	if resp, _ := get(t, s.http.URL+"/api", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("/api = %d", resp.StatusCode)
	}
	if resp, _ := get(t, s.http.URL+"/assets/style.css", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("the site's stylesheet = %d", resp.StatusCode)
	}
	if resp, body := get(t, s.http.URL+"/launcher/stable/launcher-manifest.json", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("the launcher manifest = %d (%s)", resp.StatusCode, body)
	}
}

// TestEveryMethodAndBodyReachTheService proves the prefix is a pass-through:
// the API's own methods, bodies and headers are what the service receives.
func TestEveryMethodAndBodyReachTheService(t *testing.T) {
	skins := newFakeSkins(t)
	s := newTestServer(t, func(c *Config) { c.SkinsURL = skins.URL })

	for _, test := range []struct{ method, path, body string }{
		{http.MethodGet, "/v1/me/skins", ""},
		{http.MethodPost, "/v1/link/start", `{"minecraftUuid":"7c9e6679-7425-40de-944b-e07fc1f90ae7"}`},
		{http.MethodDelete, "/v1/me/skin", ""},
	} {
		req, err := http.NewRequest(test.method, s.http.URL+SkinsPrefix+test.path, strings.NewReader(test.body))
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", test.method, test.path, err)
		}
		answer, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s %s = %d (%s)", test.method, test.path, resp.StatusCode, answer)
		}
		method, path, _, body := skins.last()
		if method != test.method || path != test.path {
			t.Fatalf("the service saw %s %s, want %s %s", method, path, test.method, test.path)
		}
		if string(body) != test.body {
			t.Fatalf("the service saw the body %q, want %q", body, test.body)
		}
	}
}

// TestWithoutTheServiceThePrefixIsRefusedSafely proves a deployment without
// the Skins service is a correct one: the prefix answers 503 with the
// contract's code, and its sentence tells a player nothing about this
// instance's environment. The prefix itself names its route and nothing else.
func TestWithoutTheServiceThePrefixIsRefusedSafely(t *testing.T) {
	s := newTestServer(t, nil)

	resp, body := get(t, s.http.URL+SkinsPrefix+"/v1/me", nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d (%s)", resp.StatusCode, body)
	}
	if code := errorCode(resp); code != CodeSkinsNotConfigured {
		t.Fatalf("code = %q", code)
	}
	for _, leak := range []string{"SKINS_URL", "127.0.0.1", ":3908", "loopback"} {
		if strings.Contains(string(body), leak) {
			t.Fatalf("the refusal names %q: %s", leak, body)
		}
	}

	resp, body = get(t, s.http.URL+SkinsPrefix, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the prefix = %d (%s)", resp.StatusCode, body)
	}
	var answer struct {
		Name       string `json:"name"`
		Prefix     string `json:"prefix"`
		URL        string `json:"url"`
		Configured bool   `json:"configured"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		t.Fatalf("the prefix answer: %v (%s)", err, body)
	}
	if answer.Prefix != SkinsPrefix || answer.Name != "Nebula Skins" {
		t.Fatalf("the prefix reports %+v", answer)
	}
	if answer.URL != "" || answer.Configured {
		t.Fatalf("the prefix reports the service: %+v", answer)
	}
}

// TestTheIndexNamesThePathAndNothingElse proves the diagnostics stop at the
// public surface: the route list names the prefix, the health probe says
// nothing about the service, and neither carries the service's own address or
// whether this instance is configured.
func TestTheIndexNamesThePathAndNothingElse(t *testing.T) {
	skins := newFakeSkins(t)
	s := newTestServer(t, func(c *Config) { c.SkinsURL = skins.URL })
	inside := s.server.cfg.SkinsURL

	resp, body := get(t, s.http.URL+"/api", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/api = %d", resp.StatusCode)
	}
	if !strings.Contains(string(body), `"prefix": "`+SkinsPrefix+`"`) {
		t.Fatalf("/api does not name the prefix: %s", body)
	}
	for _, leak := range []string{inside, "127.0.0.1", `"configured"`} {
		if strings.Contains(string(body), leak) {
			t.Fatalf("/api says %q: %s", leak, body)
		}
	}

	health, healthBody := get(t, s.http.URL+"/healthz", nil)
	if health.StatusCode != http.StatusOK {
		t.Fatalf("/healthz = %d", health.StatusCode)
	}
	for _, leak := range []string{"skins", inside, "127.0.0.1", `"configured"`} {
		if strings.Contains(string(healthBody), leak) {
			t.Fatalf("/healthz says %q: %s", leak, healthBody)
		}
	}
}

// TestAServiceThatDoesNotAnswerIsRefused proves a service that is gone is a
// 502 with the contract's code, not a lost request — and the sentence never
// names the service's own address.
func TestAServiceThatDoesNotAnswerIsRefused(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	address := dead.URL
	dead.Close()

	s := newTestServer(t, func(c *Config) { c.SkinsURL = address })
	resp, body := get(t, s.http.URL+SkinsPrefix+"/healthz", nil)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d (%s)", resp.StatusCode, body)
	}
	if code := errorCode(resp); code != CodeSkinsUnavailable {
		t.Fatalf("code = %q", code)
	}
	if strings.Contains(string(body), "127.0.0.1") || strings.Contains(string(body), ":39") {
		t.Fatalf("the refusal names the service's address: %s", body)
	}
}

// TestTheSkinsAddressIsAPrefixOnThePublicAddress pins the placement in the
// configuration: the public address of the API is this server's own address
// plus the prefix, and SKINS_URL is the service's own loopback address.
func TestTheSkinsAddressIsAPrefixOnThePublicAddress(t *testing.T) {
	cfg := FromEnv("test")
	if cfg.hasSkins() {
		t.Fatal("a deployment without SKINS_URL must not claim the service")
	}
	if got, want := cfg.SkinsPublicURL(), cfg.PublicBaseURL+SkinsPrefix; got != want {
		t.Fatalf("SkinsPublicURL() = %q, want %q", got, want)
	}
	if got, want := cfg.SkinsPublicURL(), DefaultPublicBaseURL+SkinsPrefix; got != want {
		t.Fatalf("SkinsPublicURL() = %q, want the existing address %q", got, want)
	}

	t.Setenv("SKINS_URL", " http://127.0.0.1:39083/ ")
	cfg = FromEnv("test")
	if cfg.SkinsURL != "http://127.0.0.1:39083" {
		t.Fatalf("SKINS_URL = %q", cfg.SkinsURL)
	}
	if err := cfg.ValidateSkins(); err != nil {
		t.Fatalf("ValidateSkins: %v", err)
	}
	for _, bad := range []string{
		"127.0.0.1:39083",
		"ftp://127.0.0.1:39083",
		"http://127.0.0.1:39083/api/skins",
		"http://127.0.0.1:39083?x=1",
		"http:///",
	} {
		cfg.SkinsURL = bad
		if err := cfg.ValidateSkins(); err == nil {
			t.Fatalf("%q must be refused at startup", bad)
		}
	}
}

// count is how many requests reached the service.
func (f *fakeSkins) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.paths)
}

// TestTheAdminPATCHReachesTheService is the method the API's catalog needs
// and the proxy used to drop: PATCH /v1/admin/capes/{id} reaches the service
// with its body and its token, like every other method the API uses.
func TestTheAdminPATCHReachesTheService(t *testing.T) {
	skins := newFakeSkins(t)
	s := newTestServer(t, func(c *Config) { c.SkinsURL = skins.URL })

	const body = `{"available":false}`
	req, err := http.NewRequest(http.MethodPatch,
		s.http.URL+SkinsPrefix+"/v1/admin/capes/3", strings.NewReader(body))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer nb_at_test")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PATCH: %v", err)
	}
	answer, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH = %d (%s)", resp.StatusCode, answer)
	}
	method, path, auth, seen := skins.last()
	if method != http.MethodPatch || path != "/v1/admin/capes/3" {
		t.Fatalf("the service saw %s %s", method, path)
	}
	if string(seen) != body {
		t.Fatalf("the service saw the body %q", seen)
	}
	if auth != "Bearer nb_at_test" {
		t.Fatalf("the service saw the header %q", auth)
	}
}

// TestTheMethodsTheAPIDoesNotUseAreRefused is the other half: a method the
// API does not use is refused by this server, and it never reaches the
// service. Which of the two refusals answers — the mux, because the path
// matches only the methods that were registered, or the handler's own guard,
// which is the second lock on the same door — is not the contract; that the
// service sees nothing is.
func TestTheMethodsTheAPIDoesNotUseAreRefused(t *testing.T) {
	skins := newFakeSkins(t)
	s := newTestServer(t, func(c *Config) { c.SkinsURL = skins.URL })
	before := skins.count()

	for _, method := range []string{http.MethodPut, "TRACE", "PROPFIND"} {
		req, err := http.NewRequest(method, s.http.URL+SkinsPrefix+"/v1/me", nil)
		if err != nil {
			t.Fatalf("%s request: %v", method, err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		answer, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("%s = %d, want 405", method, resp.StatusCode)
		}
		if allow := resp.Header.Get("Allow"); !strings.Contains(allow, http.MethodPatch) {
			t.Fatalf("%s Allow = %q", method, allow)
		}
		// A refusal this server wrote carries its own code; one the mux wrote
		// before a handler ran is plain text and carries none. Neither is a
		// proxied request.
		var body struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(answer, &body) == nil && body.Error != "" &&
			body.Error != CodeMethodNotAllowed {
			t.Fatalf("%s code = %q", method, body.Error)
		}
	}
	if after := skins.count(); after != before {
		t.Fatalf("a refused method reached the service: %d request(s)", after-before)
	}
}
