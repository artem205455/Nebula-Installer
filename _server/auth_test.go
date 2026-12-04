package main

import "testing"

func TestPasswordHashRoundTrip(t *testing.T) {
	encoded, err := passwordHash("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !passwordOK("correct horse battery staple", encoded) {
		t.Fatal("valid password rejected")
	}
	if passwordOK("wrong password", encoded) {
		t.Fatal("wrong password accepted")
	}
}

func TestSessionHashIsStableAndSecretBound(t *testing.T) {
	a := &authService{secret: []byte("first secret with enough entropy")}
	b := &authService{secret: []byte("second secret with enough entropy")}
	if a.sessionHash("token") != a.sessionHash("token") {
		t.Fatal("session hash is not stable")
	}
	if a.sessionHash("token") == b.sessionHash("token") {
		t.Fatal("session hash is not bound to AUTH_SECRET")
	}
}

func TestAccountPublicURLUsesMainDomain(t *testing.T) {
	t.Setenv("PANEL_PUBLIC_URL", "https://panel.nebula.xyz.ci")
	if got := accountPublicURL(); got != "https://nebula.xyz.ci" {
		t.Fatalf("accountPublicURL() = %q, want canonical main domain", got)
	}
	t.Setenv("PANEL_PUBLIC_URL", "https://nebula.xyz.ci/")
	if got := accountPublicURL(); got != "https://nebula.xyz.ci" {
		t.Fatalf("accountPublicURL() = %q, want trimmed main domain", got)
	}
	t.Setenv("PANEL_PUBLIC_URL", "javascript:alert(1)")
	if got := accountPublicURL(); got != "https://nebula.xyz.ci" {
		t.Fatalf("accountPublicURL() accepted invalid URL: %q", got)
	}
}
