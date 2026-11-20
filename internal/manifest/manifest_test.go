package manifest_test

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nebula-client/installer/internal/manifest"
	"github.com/nebula-client/installer/internal/signing"
	"github.com/nebula-client/installer/internal/verify"
)

func sample() *manifest.Manifest {
	return &manifest.Manifest{
		Schema:     manifest.SupportedSchema,
		Channel:    "stable",
		Version:    "1.4.2",
		ReleasedAt: time.Date(2025, time.January, 2, 3, 4, 5, 0, time.UTC),
		Notes:      "test release",
		Entrypoint: "Nebula.exe",
		KeyID:      "nebula-release-1",
		Package: manifest.Package{
			URL:    "https://cdn.example.nebula-client.net/nebula-client-1.4.2.zip",
			Size:   4096,
			SHA256: strings.Repeat("ab", 32),
			Format: "zip",
		},
	}
}

func signDoc(t *testing.T, m *manifest.Manifest, priv ed25519.PrivateKey) []byte {
	t.Helper()
	payload, err := m.SigningPayload()
	if err != nil {
		t.Fatalf("SigningPayload: %v", err)
	}
	sig, err := signing.Sign(priv, payload)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	m.Signature = sig
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	return data
}

func TestParseAndVerify(t *testing.T) {
	seed, pub := signing.NewKeyPair()
	priv := ed25519.NewKeyFromSeed(seed)

	doc := signDoc(t, sample(), priv)
	m, err := manifest.Parse(doc)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if m.Version != "1.4.2" {
		t.Fatalf("version = %q", m.Version)
	}
	payload, err := m.SigningPayload()
	if err != nil {
		t.Fatal(err)
	}
	if err := verify.Ed25519(pub, payload, m.Signature); err != nil {
		t.Fatalf("signature rejected: %v", err)
	}

	// Canonical bytes must be stable: that is the whole basis of the scheme.
	again, err := m.SigningPayload()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(payload, again) {
		t.Fatal("SigningPayload is not deterministic")
	}
	// Normalising the digest must not change the signed bytes.
	upper := sample()
	upper.Package.SHA256 = strings.ToUpper(upper.Package.SHA256)
	p1, _ := upper.SigningPayload()
	p2, _ := sample().SigningPayload()
	if !bytes.Equal(p1, p2) {
		t.Fatal("digest case must not affect the signed payload")
	}
}

func TestTamperedManifestFails(t *testing.T) {
	seed, pub := signing.NewKeyPair()
	priv := ed25519.NewKeyFromSeed(seed)

	doc := signDoc(t, sample(), priv)
	m, err := manifest.Parse(doc)
	if err != nil {
		t.Fatal(err)
	}
	m.Version = "6.6.6"
	payload, err := m.SigningPayload()
	if err != nil {
		t.Fatal(err)
	}
	if err := verify.Ed25519(pub, payload, m.Signature); !errors.Is(err, verify.ErrMismatch) {
		t.Fatalf("modified manifest verified: %v", err)
	}
}

func TestValidateContentRejects(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*manifest.Manifest)
	}{
		{"schema", func(m *manifest.Manifest) { m.Schema = 99 }},
		{"channel", func(m *manifest.Manifest) { m.Channel = "" }},
		{"version", func(m *manifest.Manifest) { m.Version = "" }},
		{"release date", func(m *manifest.Manifest) { m.ReleasedAt = time.Time{} }},
		{"entrypoint traversal", func(m *manifest.Manifest) { m.Entrypoint = "../evil.exe" }},
		{"entrypoint absolute", func(m *manifest.Manifest) { m.Entrypoint = `C:\Windows\evil.exe` }},
		{"entrypoint not exe", func(m *manifest.Manifest) { m.Entrypoint = "Nebula.jar" }},
		{"entrypoint reserved device", func(m *manifest.Manifest) { m.Entrypoint = "CON.exe" }},
		{"entrypoint trailing dot", func(m *manifest.Manifest) { m.Entrypoint = "Nebula.exe." }},
		{"entrypoint too long", func(m *manifest.Manifest) { m.Entrypoint = strings.Repeat("a", 130) + ".exe" }},
		{"entrypoint control character", func(m *manifest.Manifest) { m.Entrypoint = "Nebula\x01.exe" }},
		{"plain http", func(m *manifest.Manifest) { m.Package.URL = "http://cdn.example/x.zip" }},
		{"credentials in url", func(m *manifest.Manifest) { m.Package.URL = "https://user:pass@cdn.example/x.zip" }},
		{"relative url", func(m *manifest.Manifest) { m.Package.URL = "x.zip" }},
		{"size", func(m *manifest.Manifest) { m.Package.Size = 0 }},
		{"short digest", func(m *manifest.Manifest) { m.Package.SHA256 = "abcd" }},
		{"non hex digest", func(m *manifest.Manifest) { m.Package.SHA256 = strings.Repeat("zz", 32) }},
		{"format", func(m *manifest.Manifest) { m.Package.Format = "tar" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := sample()
			c.mutate(m)
			if err := m.ValidateContent(); err == nil {
				t.Fatalf("%s: expected a validation error", c.name)
			}
		})
	}
}

func TestValidateRequiresSignature(t *testing.T) {
	m := sample()
	if err := m.Validate(); !errors.Is(err, manifest.ErrSignatureMissing) {
		t.Fatalf("got %v, want ErrSignatureMissing", err)
	}
	m.Signature = "AAAA"
	if err := m.Validate(); err == nil {
		t.Fatal("a short signature must be rejected")
	}
}

func TestParseRejectsGarbage(t *testing.T) {
	if _, err := manifest.Parse([]byte("   ")); err == nil {
		t.Fatal("empty document accepted")
	}
	if _, err := manifest.Parse([]byte("{not json")); err == nil {
		t.Fatal("invalid json accepted")
	}
}

func TestArchiveFormatDefaultsToZip(t *testing.T) {
	p := manifest.Package{}
	if got := p.ArchiveFormat(); got != "zip" {
		t.Fatalf("ArchiveFormat = %q", got)
	}
}
