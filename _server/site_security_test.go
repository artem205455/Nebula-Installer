package main

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSitePageFile(t *testing.T) {
	cases := map[string]string{
		"/security":        "security.html",
		"/security/":       "security.html",
		"/security-center": "security.html",
		"/version-history": "version-history.html",
		"/privacy":         "privacy.html",
		"/terms":           "terms.html",
		"/eula":            "eula.html",
		"/contact":         "contact.html",
		"/faq":             "faq.html",
	}
	for path, want := range cases {
		got, ok := sitePageFile(path)
		if !ok || got != want {
			t.Errorf("sitePageFile(%q) = %q, %t; want %q, true", path, got, ok, want)
		}
	}
	if _, ok := sitePageFile("/not-a-page"); ok {
		t.Fatal("unknown route unexpectedly matched a page")
	}
}

func TestSiteSecurityHeaders(t *testing.T) {
	handler := siteSecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "https://nebula.xyz.ci/security", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	handler.ServeHTTP(rec, req)
	for name, want := range map[string]string{
		"X-Content-Type-Options":       "nosniff",
		"X-Frame-Options":              "DENY",
		"Referrer-Policy":              "strict-origin-when-cross-origin",
		"Permissions-Policy":           "camera=(), microphone=(), geolocation=()",
		"Cross-Origin-Resource-Policy": "same-origin",
		"Strict-Transport-Security":    "max-age=31536000",
	} {
		if got := rec.Header().Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if rec.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("Content-Security-Policy was not set")
	}
}

func TestAuthRateLimit(t *testing.T) {
	a := &authService{}
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
		req.RemoteAddr = "192.0.2.10:1234"
		if !a.allowRequest(rec, req, "login", 2, time.Minute) {
			t.Fatalf("request %d was unexpectedly limited", i+1)
		}
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	req.RemoteAddr = "192.0.2.10:5678"
	if a.allowRequest(rec, req, "login", 2, time.Minute) {
		t.Fatal("third request should have been rate limited")
	}
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("unexpected rate-limit response: status=%d headers=%v", rec.Code, rec.Header())
	}
}

func TestRequireSameOriginJSON(t *testing.T) {
	a := &authService{publicURL: "https://nebula.xyz.ci"}
	makeRequest := func(origin, contentType string) (*httptest.ResponseRecorder, *http.Request) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", contentType)
		return rec, req
	}
	rec, req := makeRequest("https://nebula.xyz.ci", "application/json")
	if !a.requireSameOriginJSON(rec, req) {
		t.Fatal("same-origin JSON request was rejected")
	}
	rec, req = makeRequest("https://attacker.example", "application/json")
	if a.requireSameOriginJSON(rec, req) || rec.Code != http.StatusForbidden {
		t.Fatal("cross-origin request was not rejected")
	}
	rec, req = makeRequest("https://panel.nebula.xyz.ci", "application/json")
	if a.requireSameOriginJSON(rec, req) || rec.Code != http.StatusForbidden {
		t.Fatal("retired panel hostname must not be accepted as same-origin")
	}
	rec, req = makeRequest("https://nebula.xyz.ci", "text/plain")
	if a.requireSameOriginJSON(rec, req) || rec.Code != http.StatusUnsupportedMediaType {
		t.Fatal("non-JSON request was not rejected")
	}
}

func TestTrustedProxyHeaders(t *testing.T) {
	t.Setenv("TRUSTED_PROXY_CIDRS", "")
	trusted := httptest.NewRequest("GET", "https://nebula.xyz.ci/", nil)
	trusted.RemoteAddr = "10.0.0.4:443"
	trusted.Header.Set("X-Forwarded-Host", "nebula.xyz.ci")
	trusted.Header.Set("X-Forwarded-Proto", "https")
	if !trustedProxy(trusted) {
		t.Fatal("private proxy address should be trusted")
	}
	if got := clientAddressFromRequest(trusted); got != "10.0.0.4" {
		t.Fatalf("without a client chain, address = %q", got)
	}
	trusted.Header.Set("X-Forwarded-For", "198.51.100.27, 10.0.0.3")
	if got := clientAddressFromRequest(trusted); got != "198.51.100.27" {
		t.Fatalf("forwarded client address = %q", got)
	}

	untrusted := httptest.NewRequest("GET", "https://nebula.xyz.ci/", nil)
	untrusted.RemoteAddr = "203.0.113.9:443"
	untrusted.Header.Set("X-Forwarded-Host", "nebula.xyz.ci")
	if trustedProxy(untrusted) {
		t.Fatal("public peer should not be trusted by default")
	}
	if got := clientAddressFromRequest(untrusted); got != "203.0.113.9" {
		t.Fatalf("untrusted forwarded address was used: %q", got)
	}
}

func TestTrustedProxyCIDROverride(t *testing.T) {
	t.Setenv("TRUSTED_PROXY_CIDRS", "198.51.100.0/24")
	req := httptest.NewRequest("GET", "https://nebula.xyz.ci/", nil)
	req.RemoteAddr = "198.51.100.22:443"
	if !trustedProxy(req) {
		t.Fatal("configured trusted proxy CIDR was not honored")
	}
}

func TestVerifyPageRequiresExplicitConfirmation(t *testing.T) {
	a := &authService{}
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	req := httptest.NewRequest("GET", "/verify?token="+token, nil)
	rec := httptest.NewRecorder()
	a.verifyPage(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `method="post" action="/verify"`) || !strings.Contains(body, `name="token"`) {
		t.Fatal("verification page does not require a POST confirmation")
	}
	if strings.Contains(body, "window.location") || strings.Contains(body, "fetch(") {
		t.Fatal("verification page must not auto-submit the token")
	}
}

func TestRequestProtocolTrustsOnlyTLSOrTrustedProxy(t *testing.T) {
	t.Setenv("TRUSTED_PROXY_CIDRS", "")
	untrusted := httptest.NewRequest("GET", "http://nebula.xyz.ci/", nil)
	untrusted.RemoteAddr = "203.0.113.8:8080"
	untrusted.Header.Set("X-Forwarded-Proto", "https")
	if got := requestProtocol(untrusted); got != "http" {
		t.Fatalf("untrusted forwarded proto = %q, want http", got)
	}
	trusted := httptest.NewRequest("GET", "http://nebula.xyz.ci/", nil)
	trusted.RemoteAddr = "10.0.0.2:8080"
	trusted.Header.Set("X-Forwarded-Proto", "https, http")
	if got := requestProtocol(trusted); got != "https" {
		t.Fatalf("trusted forwarded proto = %q, want https", got)
	}
	directTLS := httptest.NewRequest("GET", "https://nebula.xyz.ci/", nil)
	if got := requestProtocol(directTLS); got != "https" {
		t.Fatalf("direct TLS proto = %q, want https", got)
	}
}

func TestSameOriginFormWithoutOriginHeader(t *testing.T) {
	a := &authService{publicURL: "https://nebula.xyz.ci"}
	cases := []struct {
		name, referer, fetchSite string
		want                     bool
	}{
		{"same-origin referer", "https://nebula.xyz.ci/verify?token=x", "", true},
		{"foreign referer", "https://evil.example/verify", "same-origin", false},
		{"fetch metadata", "", "same-origin", true},
		{"no origin signals", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "https://nebula.xyz.ci/verify", nil)
			if tc.referer != "" {
				req.Header.Set("Referer", tc.referer)
			}
			if tc.fetchSite != "" {
				req.Header.Set("Sec-Fetch-Site", tc.fetchSite)
			}
			if got := a.sameOrigin(req); got != tc.want {
				t.Fatalf("sameOrigin()=%v, want %v", got, tc.want)
			}
		})
	}
}
