package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nebula-client/installer/internal/manifest"
	"github.com/nebula-client/installer/internal/signing"
	"github.com/nebula-client/installer/internal/verify"
)

func TestValidKeyID(t *testing.T) {
	for _, id := range []string{"launcher-release-1", "client-release-1", "key_2", "A1"} {
		if err := validKeyID(id); err != nil {
			t.Errorf("validKeyID(%q) = %v, want nil", id, err)
		}
	}
	// A key id ends up in a file name, so anything path-like must be refused.
	for _, id := range []string{"", "../evil", "a/b", `a\b`, "a b", "a.b", "ключ", strings.Repeat("a", 65)} {
		if err := validKeyID(id); err == nil {
			t.Errorf("validKeyID(%q) = nil, want an error", id)
		}
	}
}

func TestParseTime(t *testing.T) {
	for _, in := range []string{"2025-03-01T12:00:00Z", "2025-03-01T12:00:00+03:00", "2025-03-01"} {
		if _, err := parseTime(in); err != nil {
			t.Errorf("parseTime(%q) = %v", in, err)
		}
	}
	if _, err := parseTime("not a timestamp"); err == nil {
		t.Error("parseTime accepted nonsense")
	}
	if ts, err := parseTime(""); err != nil || ts.IsZero() {
		t.Errorf("parseTime(\"\") = %v, %v; want the current time", ts, err)
	}
}

func TestSplitList(t *testing.T) {
	got := splitList(" .git/**, *.log ,, *.tmp ")
	want := []string{".git/**", "*.log", "*.tmp"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("splitList = %v, want %v", got, want)
	}
	if len(splitList("")) != 0 {
		t.Fatal("splitList(\"\") should be empty")
	}
}

func TestBytesLabel(t *testing.T) {
	cases := map[int64]string{
		512:     "512 B",
		2048:    "2.0 KB",
		5 << 20: "5.0 MB",
		3 << 30: "3.0 GB",
	}
	for in, want := range cases {
		if got := bytesLabel(in); got != want {
			t.Errorf("bytesLabel(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestResolveComponent(t *testing.T) {
	name, entry, err := resolveComponent("LAUNCHER", "")
	if err != nil || name != manifest.ComponentLauncher || entry != "Nebula.exe" {
		t.Fatalf("launcher default: %q %q %v", name, entry, err)
	}
	if _, _, err := resolveComponent("launcher", "Other.exe"); err != nil {
		t.Fatalf("an explicit launcher entrypoint must be kept: %v", err)
	}
	name, entry, err = resolveComponent("client", "")
	if err != nil || name != manifest.ComponentClient || entry != "" {
		t.Fatalf("client: %q %q %v", name, entry, err)
	}
	// A client release is a mod jar and must not claim to be executable.
	if _, _, err := resolveComponent("client", "Nebula.exe"); err == nil {
		t.Fatal("a client release with an entrypoint must be refused")
	}
	if _, _, err := resolveComponent("installer", ""); err == nil {
		t.Fatal("an unknown component must be refused")
	}
}

func TestBuildProducesVerifiableLauncherRelease(t *testing.T) {
	dir := t.TempDir()
	payload := filepath.Join(dir, "payload")
	if err := os.MkdirAll(payload, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(payload, "Nebula.exe"), []byte("launcher"), 0o644); err != nil {
		t.Fatal(err)
	}

	seed, pub := signing.NewKeyPair()
	keyPath := filepath.Join(dir, "test.key")
	if err := os.WriteFile(keyPath, []byte(base64.StdEncoding.EncodeToString(seed)), 0o600); err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(dir, "dist")
	if err := cmdBuild([]string{
		"-src", payload,
		"-out", out,
		"-version", "1.2.3",
		"-component", "launcher",
		"-base-url", "https://example.invalid/releases/download/launcher-stable",
		"-key", keyPath,
		"-key-id", "launcher-release-1",
		"-released-at", "2025-03-01T12:00:00Z",
	}); err != nil {
		t.Fatalf("cmdBuild: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(out, "launcher-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := manifest.Parse(data)
	if err != nil {
		t.Fatalf("the produced manifest does not validate: %v", err)
	}
	if m.Version != "1.2.3" || m.NormalizedComponent() != manifest.ComponentLauncher {
		t.Fatalf("version/component = %q/%q", m.Version, m.Component)
	}
	if m.Entrypoint != "Nebula.exe" {
		t.Fatalf("entrypoint = %q", m.Entrypoint)
	}
	if want := "https://example.invalid/releases/download/launcher-stable/nebula-launcher-1.2.3.zip"; m.Package.URL != want {
		t.Fatalf("package url = %q, want %q", m.Package.URL, want)
	}
	if !m.ReleasedAt.Equal(m.ReleasedAt.UTC()) || m.ReleasedAt.Year() != 2025 {
		t.Fatalf("release date = %s", m.ReleasedAt)
	}

	payloadBytes, err := m.SigningPayload()
	if err != nil {
		t.Fatal(err)
	}
	if err := verify.Ed25519(pub, payloadBytes, m.Signature); err != nil {
		t.Fatalf("the produced signature does not verify: %v", err)
	}

	zipPath := filepath.Join(out, "nebula-launcher-1.2.3.zip")
	sum, err := verify.SHA256File(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	if !verify.EqualHex(sum, m.Package.NormalizedSHA256()) {
		t.Fatalf("sha256 = %s, manifest says %s", sum, m.Package.NormalizedSHA256())
	}
	info, err := os.Stat(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != m.Package.Size {
		t.Fatalf("size = %d, manifest says %d", info.Size(), m.Package.Size)
	}
}

func TestBuildProducesAClientReleaseWithoutAnEntrypoint(t *testing.T) {
	dir := t.TempDir()
	pkg := filepath.Join(dir, "pkg")
	if err := os.MkdirAll(filepath.Join(pkg, "mods"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "mods", "NebulaClient-1.0.0.jar"), []byte("jar"), 0o644); err != nil {
		t.Fatal(err)
	}

	seed, _ := signing.NewKeyPair()
	keyPath := filepath.Join(dir, "client.key")
	if err := os.WriteFile(keyPath, []byte(base64.StdEncoding.EncodeToString(seed)), 0o600); err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(dir, "dist")
	if err := cmdBuild([]string{
		"-src", pkg,
		"-out", out,
		"-version", "1.0.0",
		"-component", "client",
		"-base-url", "https://example.invalid/releases/download/client-stable",
		"-key", keyPath,
		"-key-id", "client-release-1",
	}); err != nil {
		t.Fatalf("cmdBuild: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(out, "client-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := manifest.Parse(data)
	if err != nil {
		t.Fatalf("the produced client manifest does not validate: %v", err)
	}
	if m.NormalizedComponent() != manifest.ComponentClient {
		t.Fatalf("component = %q", m.Component)
	}
	if m.Entrypoint != "" {
		t.Fatalf("a client manifest must not carry an entrypoint, got %q", m.Entrypoint)
	}
	if _, err := os.Stat(filepath.Join(out, "nebula-client-1.0.0.zip")); err != nil {
		t.Fatalf("the client archive was not produced: %v", err)
	}
}

func TestBuildRefusesArchiveWithoutEntrypoint(t *testing.T) {
	dir := t.TempDir()
	payload := filepath.Join(dir, "payload")
	if err := os.MkdirAll(payload, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(payload, "Other.exe"), []byte("not the launcher"), 0o644); err != nil {
		t.Fatal(err)
	}

	seed, _ := signing.NewKeyPair()
	keyPath := filepath.Join(dir, "test.key")
	if err := os.WriteFile(keyPath, []byte(base64.StdEncoding.EncodeToString(seed)), 0o600); err != nil {
		t.Fatal(err)
	}

	err := cmdBuild([]string{
		"-src", payload,
		"-out", filepath.Join(dir, "dist"),
		"-version", "1.2.3",
		"-component", "launcher",
		"-base-url", "https://example.invalid/releases/download/launcher-stable",
		"-key", keyPath,
	})
	if err == nil {
		t.Fatal("a launcher package without the entrypoint must not be published")
	}
	if !strings.Contains(err.Error(), "entrypoint") {
		t.Fatalf("error = %v, want it to mention the entrypoint", err)
	}
}

// TestBuildRefusesPlainHTTPWithoutTheFlag pins the one gate between an https
// release and a plain http one: publishing over http is explicit, and the flag
// only ever covers the host of -base-url.
func TestBuildRefusesPlainHTTPWithoutTheFlag(t *testing.T) {
	dir := t.TempDir()
	payload := filepath.Join(dir, "payload")
	if err := os.MkdirAll(payload, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(payload, "Nebula.exe"), []byte("launcher"), 0o644); err != nil {
		t.Fatal(err)
	}

	seed, _ := signing.NewKeyPair()
	keyPath := filepath.Join(dir, "test.key")
	if err := os.WriteFile(keyPath, []byte(base64.StdEncoding.EncodeToString(seed)), 0o600); err != nil {
		t.Fatal(err)
	}

	args := []string{
		"-src", payload,
		"-out", filepath.Join(dir, "dist"),
		"-version", "1.2.3",
		"-component", "launcher",
		"-base-url", "http://151.115.98.31:39081/launcher/stable",
		"-key", keyPath,
		"-key-id", "launcher-release-1",
		"-released-at", "2025-03-01T12:00:00Z",
	}
	if err := cmdBuild(args); err == nil {
		t.Fatal("a plain http package URL must not be signed without -allow-plain-http")
	}

	if err := cmdBuild(append(args, "-allow-plain-http")); err != nil {
		t.Fatalf("with -allow-plain-http the release must be signed: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "dist", "launcher-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"url": "http://151.115.98.31:39081/launcher/stable/nebula-launcher-1.2.3.zip"`) {
		t.Fatalf("unexpected manifest:\n%s", data)
	}
	// The signed bytes must still be a valid manifest under the policy that
	// allows exactly that host, and not one that allows anything.
	if _, err := manifest.ParseWithPolicy(data, manifest.Policy{
		AllowHTTPHosts: []string{"151.115.98.31:39081"},
	}); err != nil {
		t.Fatalf("the signed manifest does not validate: %v", err)
	}
	if _, err := manifest.ParseWithPolicy(data, manifest.Policy{
		AllowHTTPHosts: []string{"151.115.98.31:39080"},
	}); err == nil {
		t.Fatal("the plain http URL must be refused for any other host")
	}
}
