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

// TestWithoutTheServiceThePrefixNamesTheSetting proves a deployment without
// the Skins service is a correct one: the prefix answers 503 and names the
// variable, instead of a connection error nobody can explain.
func TestWithoutTheServiceThePrefixNamesTheSetting(t *testing.T) {
	s := newTestServer(t, nil)

	resp, body := get(t, s.http.URL+SkinsPrefix+"/v1/me", nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d (%s)", resp.StatusCode, body)
	}
	if code := errorCode(resp); code != CodeSkinsNotConfigured {
		t.Fatalf("code = %q", code)
	}
	if !strings.Contains(string(body), "SKINS_URL") {
		t.Fatalf("the answer does not name the setting: %s", body)
	}

	// The prefix itself says what this server knows, and it is not a 404.
	resp, body = get(t, s.http.URL+SkinsPrefix, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the prefix = %d (%s)", resp.StatusCode, body)
	}
	var answer struct {
		Prefix     string `json:"prefix"`
		URL        string `json:"url"`
		Configured bool   `json:"configured"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		t.Fatalf("the prefix answer: %v (%s)", err, body)
	}
	if answer.Prefix != SkinsPrefix || answer.Configured {
		t.Fatalf("the prefix reports %+v", answer)
	}
	if want := s.server.cfg.SkinsPublicURL(); answer.URL != want {
		t.Fatalf("the prefix reports %q, want %q", answer.URL, want)
	}
}

// TestAServiceThatDoesNotAnswerIsRefused proves a service that is gone is a
// 502 with the contract's code, not a lost request.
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

	t.Setenv("SKINS_URL", " http://127.0.0.1:39082/ ")
	cfg = FromEnv("test")
	if cfg.SkinsURL != "http://127.0.0.1:39082" {
		t.Fatalf("SKINS_URL = %q", cfg.SkinsURL)
	}
	if err := cfg.ValidateSkins(); err != nil {
		t.Fatalf("ValidateSkins: %v", err)
	}
	for _, bad := range []string{
		"127.0.0.1:39082",
		"ftp://127.0.0.1:39082",
		"http://127.0.0.1:39082/api/skins",
		"http://127.0.0.1:39082?x=1",
		"http:///",
	} {
		cfg.SkinsURL = bad
		if err := cfg.ValidateSkins(); err == nil {
			t.Fatalf("%q must be refused at startup", bad)
		}
	}
}

// TestTheIndexAndHealthPlaceTheServiceOnThisAddress proves the route list and
// the health probe say where the API answers and whether this instance
// publishes it.
func TestTheIndexAndHealthPlaceTheServiceOnThisAddress(t *testing.T) {
	skins := newFakeSkins(t)
	s := newTestServer(t, func(c *Config) { c.SkinsURL = skins.URL })
	want := s.server.cfg.SkinsPublicURL()

	for _, path := range []string{"/api", "/healthz"} {
		resp, body := get(t, s.http.URL+path, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s = %d", path, resp.StatusCode)
		}
		var answer struct {
			Skins struct {
				URL        string `json:"url"`
				Prefix     string `json:"prefix"`
				Configured bool   `json:"configured"`
			} `json:"skins"`
		}
		if err := json.Unmarshal(body, &answer); err != nil {
			t.Fatalf("%s: %v (%s)", path, err, body)
		}
		if answer.Skins.URL != want || answer.Skins.Prefix != SkinsPrefix || !answer.Skins.Configured {
			t.Fatalf("%s reports %+v, want %s", path, answer.Skins, want)
		}
	}
}
