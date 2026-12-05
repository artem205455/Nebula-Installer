package manifest

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nebula-client/installer/internal/verify"
)

func launcherManifest() *Manifest {
	return &Manifest{
		Schema:     SupportedSchema,
		Component:  ComponentLauncher,
		Channel:    "stable",
		Version:    "1.0.0",
		ReleasedAt: time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC),
		Notes:      "first release",
		Entrypoint: "Nebula.exe",
		Package: Package{
			URL:    "https://example.invalid/nebula-launcher-1.0.0.zip",
			Size:   1024,
			SHA256: strings.Repeat("a", 64),
			Format: "zip",
		},
	}
}

func clientManifest() *Manifest {
	m := launcherManifest()
	m.Component = ComponentClient
	m.Entrypoint = ""
	m.Package.URL = "https://example.invalid/nebula-client-1.0.0.zip"
	return m
}

func sign(t *testing.T, m *Manifest) ed25519.PublicKey {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	payload, err := m.SigningPayload()
	if err != nil {
		t.Fatalf("SigningPayload: %v", err)
	}
	m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, payload))
	return pub
}

func TestSigningPayloadIsCanonical(t *testing.T) {
	m := launcherManifest()
	m.Signature = "ignored"
	m.KeyID = "launcher-release-1"

	payload, err := m.SigningPayload()
	if err != nil {
		t.Fatalf("SigningPayload: %v", err)
	}
	// The signature and key id must not be part of the signed bytes, and the
	// component must be, or a client package could be replayed as a launcher.
	if strings.Contains(string(payload), "signature") || strings.Contains(string(payload), "key_id") {
		t.Fatalf("signed payload carries signature fields: %s", payload)
	}
	if !strings.Contains(string(payload), `"component":"launcher"`) {
		t.Fatalf("signed payload carries no component: %s", payload)
	}
	second, err := m.SigningPayload()
	if err != nil {
		t.Fatalf("SigningPayload: %v", err)
	}
	if string(payload) != string(second) {
		t.Fatal("SigningPayload must be deterministic")
	}

	// Uppercase hex in the document must produce the same signed bytes as
	// lowercase, or the two repositories would disagree on the same release.
	upper := launcherManifest()
	upper.Package.SHA256 = strings.Repeat("A", 64)
	upperPayload, err := upper.SigningPayload()
	if err != nil {
		t.Fatalf("SigningPayload: %v", err)
	}
	lowerPayload, err := launcherManifest().SigningPayload()
	if err != nil {
		t.Fatalf("SigningPayload: %v", err)
	}
	if string(upperPayload) != string(lowerPayload) {
		t.Fatal("the package digest must be normalised before signing")
	}

	// A component change must change the signed bytes.
	otherPayload, err := clientManifest().SigningPayload()
	if err != nil {
		t.Fatalf("SigningPayload: %v", err)
	}
	if string(otherPayload) == string(lowerPayload) {
		t.Fatal("a client manifest must not sign to the same bytes as a launcher one")
	}
}

func TestSignatureRoundTrip(t *testing.T) {
	for name, m := range map[string]*Manifest{"launcher": launcherManifest(), "client": clientManifest()} {
		pub := sign(t, m)
		payload, err := m.SigningPayload()
		if err != nil {
			t.Fatalf("%s SigningPayload: %v", name, err)
		}
		if err := m.Validate(); err != nil {
			t.Fatalf("%s: a correctly signed manifest must validate: %v", name, err)
		}
		if err := verify.Ed25519(pub, payload, m.Signature); err != nil {
			t.Fatalf("%s verify: %v", name, err)
		}

		// A single changed byte must break it.
		tampered := *m
		tampered.Version = "1.0.1"
		tamperedPayload, err := tampered.SigningPayload()
		if err != nil {
			t.Fatalf("%s SigningPayload: %v", name, err)
		}
		if err := verify.Ed25519(pub, tamperedPayload, m.Signature); err == nil {
			t.Fatalf("%s: a modified manifest must not verify", name)
		}
	}
}

func TestParseRejectsBrokenDocuments(t *testing.T) {
	signed := launcherManifest()
	sign(t, signed)
	data, err := json.Marshal(signed)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if _, err := Parse(data); err != nil {
		t.Fatalf("Parse rejected a good manifest: %v", err)
	}

	unsigned := *signed
	unsigned.Signature = ""
	unsignedData, err := json.Marshal(unsigned)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if _, err := Parse(unsignedData); err == nil {
		t.Fatal("an unsigned manifest must be refused")
	}

	if _, err := Parse([]byte("{}")); err == nil {
		t.Fatal("an empty document must be refused")
	}
}

func TestComponentIsSignedAndValidated(t *testing.T) {
	if err := launcherManifest().ValidateContent(); err != nil {
		t.Fatalf("a launcher manifest must be valid: %v", err)
	}
	if err := clientManifest().ValidateContent(); err != nil {
		t.Fatalf("a client manifest must be valid: %v", err)
	}

	unknown := launcherManifest()
	unknown.Component = "installer"
	if err := unknown.ValidateContent(); err == nil {
		t.Fatal("an unknown component must be refused")
	}

	missing := launcherManifest()
	missing.Component = ""
	if err := missing.ValidateContent(); err == nil {
		t.Fatal("a manifest without a component must be refused")
	}

	// A client package is a jar; naming an executable in it must be refused.
	clientWithEntrypoint := clientManifest()
	clientWithEntrypoint.Entrypoint = "Nebula.exe"
	if err := clientWithEntrypoint.ValidateContent(); err == nil {
		t.Fatal("a client package must not name an entrypoint")
	}

	// The launcher package is an application; it must name one.
	launcherWithoutEntrypoint := launcherManifest()
	launcherWithoutEntrypoint.Entrypoint = ""
	if err := launcherWithoutEntrypoint.ValidateContent(); err == nil {
		t.Fatal("a launcher manifest must name an entrypoint")
	}
}

func TestEntrypointMustBeAPlainExe(t *testing.T) {
	for _, name := range []string{"Nebula.exe", "nebula launcher.exe"} {
		m := launcherManifest()
		m.Entrypoint = name
		if err := m.ValidateContent(); err != nil {
			t.Fatalf("entrypoint %q should be accepted: %v", name, err)
		}
	}
	for _, name := range []string{"", "mods/Nebula.exe", `C:\Nebula.exe`, "../Nebula.exe", "Nebula.jar", "CON.exe", "Nebula.exe."} {
		m := launcherManifest()
		m.Entrypoint = name
		if err := m.ValidateContent(); err == nil {
			t.Fatalf("entrypoint %q should be refused", name)
		}
	}
}

func TestPackageMustBeHTTPS(t *testing.T) {
	m := launcherManifest()
	m.Package.URL = "http://example.invalid/nebula.zip"
	if err := m.ValidateContent(); err == nil {
		t.Fatal("a plain http package URL must be refused")
	}
	m.Package.URL = "https://user:pass@example.invalid/nebula.zip"
	if err := m.ValidateContent(); err == nil {
		t.Fatal("a package URL with credentials must be refused")
	}
	m.Package.URL = "https://example.invalid/nebula.zip"
	m.Package.SHA256 = "not-hex"
	if err := m.ValidateContent(); err == nil {
		t.Fatal("a non-hex digest must be refused")
	}
	m.Package.SHA256 = strings.Repeat("A", 64)
	if err := m.ValidateContent(); err != nil {
		t.Fatalf("an uppercase digest is valid: %v", err)
	}
}

func TestSchemaMustMatch(t *testing.T) {
	for _, schema := range []int{1, 3} {
		m := launcherManifest()
		m.Schema = schema
		if err := m.ValidateContent(); err == nil {
			t.Fatalf("schema %d must be refused rather than guessed at", schema)
		}
	}
}

func TestPlainHTTPPackageURLNeedsTheConfiguredHost(t *testing.T) {
	m := launcherManifest()
	m.Package.URL = "http://151.115.98.31:39081/launcher/stable/nebula-launcher-1.0.0.zip"

	// The default stays what it always was: https only.
	if err := m.ValidateContent(); err == nil {
		t.Fatal("a plain http package URL must be refused without a policy")
	}
	if err := m.ValidateContentWithPolicy(Policy{}); err == nil {
		t.Fatal("an empty policy must refuse plain http")
	}

	// A build whose distribution host is that host accepts it.
	policy := Policy{AllowHTTPHosts: []string{"151.115.98.31:39081"}}
	if err := m.ValidateContentWithPolicy(policy); err != nil {
		t.Fatalf("the build's own distribution host must be accepted: %v", err)
	}

	// A policy for a different host, or a different port of the same host, must
	// not let this URL through: the allow list is an exact host:port match.
	for _, host := range []string{"151.115.98.31:39080", "elsewhere.test", "151.115.98.31"} {
		if err := m.ValidateContentWithPolicy(Policy{AllowHTTPHosts: []string{host}}); err == nil {
			t.Fatalf("a policy allowing %q must not accept %q", host, m.Package.URL)
		}
	}

	// https needs no policy at all.
	m.Package.URL = "https://example.invalid/nebula-launcher-1.0.0.zip"
	if err := m.ValidateContentWithPolicy(Policy{}); err != nil {
		t.Fatalf("https must always be accepted: %v", err)
	}
}

func TestPlainHTTPPolicyIsCaseInsensitiveAndIgnoresBlank(t *testing.T) {
	policy := Policy{AllowHTTPHosts: []string{" 151.115.98.31:39081 ", ""}}
	if !policy.AllowsHTTP("151.115.98.31:39081") {
		t.Fatal("a host in the list must be allowed")
	}
	if policy.AllowsHTTP("") {
		t.Fatal("an empty host must never be allowed")
	}
	if policy.AllowsHTTP("151.115.98.31") {
		t.Fatal("the port is part of the identity")
	}
}


// Every way a signature can be wrong is refused, and the digest's case is not one
// of them: the release tool writes uppercase hex and signs the normalised bytes,
// so the same document in another case verifies and an invalid digest does not.
func TestSignatureRejectsEveryWrongPart(t *testing.T) {
	signed := launcherManifest()
	pub := sign(t, signed)
	payload, err := signed.SigningPayload()
	if err != nil {
		t.Fatalf("SigningPayload: %v", err)
	}
	if err := verify.Ed25519(pub, payload, signed.Signature); err != nil {
		t.Fatalf("a correctly signed manifest must verify: %v", err)
	}

	// The right payload signed by another key is not this key's signature.
	other := launcherManifest()
	otherPub := sign(t, other)
	if err := verify.Ed25519(otherPub, payload, signed.Signature); err == nil {
		t.Fatal("another public key must not accept this signature")
	}

	// A signature that is not base64 at all is refused when the manifest is
	// validated, and 64 bytes of something else is refused against the payload:
	// Validate checks the shape, verify checks the bytes.
	malformed := *signed
	malformed.Signature = "not base64!"
	if err := malformed.Validate(); err == nil {
		t.Fatal("a signature that is not base64 must be refused")
	}
	otherBytes := base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))
	if err := verify.Ed25519(pub, payload, otherBytes); err == nil {
		t.Fatal("a signature of other bytes must be refused")
	}

	// The digest's case is part of neither the signed bytes nor the manifest: the
	// canonical form is lower case, so an upper-case document signs the same and
	// still describes the same file.
	upper := *signed
	upper.Package.SHA256 = strings.ToUpper(upper.Package.SHA256)
	upperPayload, err := upper.SigningPayload()
	if err != nil {
		t.Fatalf("SigningPayload: %v", err)
	}
	if string(upperPayload) != string(payload) {
		t.Fatal("the digest's case must not change the signed bytes")
	}
	upper.Signature = signed.Signature
	if err := upper.Validate(); err != nil {
		t.Fatalf("an upper-case digest must validate: %v", err)
	}

	// A digest that is not a SHA-256 is refused before anything is signed.
	invalid := *signed
	invalid.Package.SHA256 = "zz"
	if err := invalid.ValidateContent(); err == nil {
		t.Fatal("an invalid SHA-256 must be refused")
	}
}


// TestPackageAcceptsAJarFormat is the client release as it is published now: the
// mod jar itself, named by the signed format rather than by a file extension a
// reader would have to guess at.
func TestPackageAcceptsAJarFormat(t *testing.T) {
	const digest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	jar := Package{
		URL:    "https://example.test/client/stable/nebula-client-1.0.0.jar",
		Size:   4096,
		SHA256: digest,
		Format: "jar",
	}
	if err := jar.Validate(); err != nil {
		t.Fatalf("a jar package must validate: %v", err)
	}
	if got := jar.ArchiveFormat(); got != "jar" {
		t.Fatalf("ArchiveFormat = %q, want jar", got)
	}
	unknown := jar
	unknown.Format = "rar"
	if err := unknown.Validate(); err == nil {
		t.Fatal("an unknown format must be refused")
	}
	// A manifest written before the field existed is still a zip package.
	unset := jar
	unset.Format = ""
	if err := unset.Validate(); err != nil {
		t.Fatalf("a package with no format must validate as the older zip: %v", err)
	}
	if got := unset.ArchiveFormat(); got != "zip" {
		t.Fatalf("ArchiveFormat = %q, want zip", got)
	}
}
