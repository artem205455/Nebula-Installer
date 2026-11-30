package installer_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/nebula-client/installer/internal/config"
	"github.com/nebula-client/installer/internal/cryptogcm"
	"github.com/nebula-client/installer/internal/installer"
	"github.com/nebula-client/installer/internal/manifest"
	"github.com/nebula-client/installer/internal/pack"
	"github.com/nebula-client/installer/internal/pearch"
	"github.com/nebula-client/installer/internal/signing"
	"github.com/nebula-client/installer/internal/verify"
)

// release is a complete, self contained fake release: a signed manifest served
// over TLS plus the archive it describes.
type release struct {
	server *httptest.Server
	man    *manifest.Manifest
	priv   ed25519.PrivateKey
	pub    ed25519.PublicKey
	doc    []byte
	body   []byte
	url    string
}

// peLauncher writes the smallest PE image the installer's architecture guard
// accepts: a DOS header pointing at a COFF header whose machine is the one the
// caller names. A text fixture cannot exercise that path honestly.
func peLauncher(t *testing.T, machine uint16) []byte {
	t.Helper()
	data := make([]byte, 0x200)
	copy(data, "MZ")
	binary.LittleEndian.PutUint32(data[0x3c:0x40], 0x80)
	copy(data[0x80:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(data[0x84:0x86], machine)
	return data
}

func newRelease(t *testing.T) *release {
	t.Helper()

	payloadDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(payloadDir, config.DefaultEntrypoint),
		peLauncher(t, pearch.MachineAMD64), 0o644); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(payloadDir, "mods", "nebula-hud.jar"), "jar-bytes")
	mustWrite(t, filepath.Join(payloadDir, "config", "nebula.toml"), "enabled = true\n")

	zipPath := filepath.Join(t.TempDir(), "nebula-client-1.4.2.zip")
	res, err := pack.Zip(context.Background(), pack.Options{SourceDir: payloadDir, Output: zipPath})
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	zipBytes, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatalf("read archive: %v", err)
	}

	seed, pub := signing.NewKeyPair()
	priv := ed25519.NewKeyFromSeed(seed)

	rel := &release{priv: priv, pub: pub, body: zipBytes}

	mux := http.NewServeMux()
	rel.server = httptest.NewTLSServer(mux)
	mux.HandleFunc("/manifest.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(rel.doc)
	})
	mux.HandleFunc("/pkg.zip", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		// Announce the real length so a test that shortens the body is caught by
		// the installer's size check rather than by the HTTP layer.
		w.Header().Set("Content-Length", strconv.Itoa(len(rel.body)))
		_, _ = w.Write(rel.body)
	})

	rel.man = &manifest.Manifest{
		Schema:     manifest.SupportedSchema,
		Component:  manifest.ComponentLauncher,
		Channel:    config.Channel,
		Version:    "1.4.2",
		ReleasedAt: time.Date(2025, time.March, 1, 12, 0, 0, 0, time.UTC),
		Notes:      "unit test release",
		Entrypoint: "Nebula.exe",
		KeyID:      "launcher-release-1",
		Package: manifest.Package{
			URL:    rel.server.URL + "/pkg.zip",
			Size:   res.Size,
			SHA256: res.SHA256,
			Format: "zip",
		},
	}
	rel.sign(t)
	rel.url = rel.server.URL + "/manifest.json"
	t.Cleanup(rel.server.Close)
	return rel
}

// sign recomputes the canonical payload and re-signs the manifest, so a test can
// change a field the same way a maintainer would.
func (r *release) sign(t *testing.T) {
	t.Helper()
	r.man.Signature = ""
	if err := r.man.ValidateContent(); err != nil {
		t.Fatalf("test manifest is invalid: %v", err)
	}
	payload, err := r.man.SigningPayload()
	if err != nil {
		t.Fatalf("SigningPayload: %v", err)
	}
	sig, err := signing.Sign(r.priv, payload)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	r.man.Signature = sig
	doc, err := json.MarshalIndent(r.man, "", "  ")
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	r.doc = doc
}

func (r *release) options(target string) installer.Options {
	return installer.Options{
		TargetDir:    target,
		ManifestURL:  r.url,
		HTTPClient:   r.server.Client(),
		PublicKey:    r.pub,
		SkipShortcut: true,
	}
}

func TestInstallThenReinstall(t *testing.T) {
	rel := newRelease(t)
	target := filepath.Join(t.TempDir(), "Nebula Client")

	var percent []float64
	opt := rel.options(target)
	opt.Progress = func(p installer.Progress) { percent = append(percent, p.Percent) }

	res, err := installer.Run(context.Background(), opt)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Version != "1.4.2" {
		t.Fatalf("version = %q", res.Version)
	}
	if res.Files != 3 {
		t.Fatalf("files = %d, want 3", res.Files)
	}
	if res.Downloaded != int64(len(rel.body)) {
		t.Fatalf("downloaded = %d, want %d", res.Downloaded, len(rel.body))
	}
	if len(percent) > 0 && percent[len(percent)-1] != 100 {
		t.Fatalf("last progress report = %v, want 100", percent[len(percent)-1])
	}

	// The launcher is a PE image, not text: the installer reads its machine
	// type before it commits the tree, so the fixture is the smallest PE a
	// launcher can be.
	launcher, readErr := os.ReadFile(filepath.Join(target, config.DefaultEntrypoint))
	if readErr != nil {
		t.Fatalf("%s: %v", config.DefaultEntrypoint, readErr)
	}
	if !bytes.Equal(launcher, peLauncher(t, pearch.MachineAMD64)) {
		t.Fatalf("the installed launcher is not the package's launcher")
	}
	for name, want := range map[string]string{
		"mods/nebula-hud.jar": "jar-bytes",
		"config/nebula.toml":  "enabled = true\n",
	} {
		got, readErr := os.ReadFile(filepath.Join(target, filepath.FromSlash(name)))
		if readErr != nil {
			t.Fatalf("%s: %v", name, readErr)
		}
		if string(got) != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}

	marker, err := installer.ReadMarker(target)
	if err != nil {
		t.Fatalf("ReadMarker: %v", err)
	}
	if marker == nil || marker.Version != "1.4.2" {
		t.Fatalf("marker = %+v", marker)
	}
	if marker.SHA256 != rel.man.Package.NormalizedSHA256() {
		t.Fatalf("marker digest = %s", marker.SHA256)
	}
	if _, err := os.Stat(filepath.Join(target, config.StagingDir)); !os.IsNotExist(err) {
		t.Fatal("the staging folder was left behind")
	}
	if exe, err := installer.InstalledEntrypoint(target); err != nil || filepath.Base(exe) != "Nebula.exe" {
		t.Fatalf("InstalledEntrypoint = %q, %v", exe, err)
	}

	// A reinstall must overwrite damaged files rather than add a second copy.
	if err := os.WriteFile(filepath.Join(target, "Nebula.exe"), []byte("corrupted"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := installer.Run(context.Background(), opt); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	restored, err := os.ReadFile(filepath.Join(target, "Nebula.exe"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(restored, peLauncher(t, pearch.MachineAMD64)) {
		t.Fatalf("reinstall did not restore the file: %d bytes", len(restored))
	}
}

func TestUntrustedSignatureIsRejected(t *testing.T) {
	rel := newRelease(t)
	target := filepath.Join(t.TempDir(), "client")
	opt := rel.options(target)

	// Same manifest, a key the installer does not trust.
	_, otherPub := signing.NewKeyPair()
	opt.PublicKey = otherPub

	_, err := installer.Run(context.Background(), opt)
	if !errors.Is(err, installer.ErrSignature) {
		t.Fatalf("got %v, want ErrSignature", err)
	}
	if installer.Classify(err) != installer.CodeSignature {
		t.Fatalf("Classify = %q", installer.Classify(err))
	}
	if _, statErr := os.Stat(filepath.Join(target, "Nebula.exe")); !os.IsNotExist(statErr) {
		t.Fatal("files were written despite a bad signature")
	}
}

func TestCorruptedPackageIsRejected(t *testing.T) {
	rel := newRelease(t)
	rel.body = append([]byte(nil), rel.body...)
	rel.body[len(rel.body)/2] ^= 0xff

	target := filepath.Join(t.TempDir(), "client")
	_, err := installer.Run(context.Background(), rel.options(target))
	if !errors.Is(err, installer.ErrIntegrity) {
		t.Fatalf("got %v, want ErrIntegrity", err)
	}
	if installer.Classify(err) != installer.CodeIntegrity {
		t.Fatalf("Classify = %q", installer.Classify(err))
	}
}

func TestTruncatedPackageIsRejected(t *testing.T) {
	rel := newRelease(t)
	rel.body = rel.body[:len(rel.body)-64]

	_, err := installer.Run(context.Background(), rel.options(filepath.Join(t.TempDir(), "client")))
	if !errors.Is(err, installer.ErrIntegrity) {
		t.Fatalf("got %v, want ErrIntegrity", err)
	}
}

func TestManifestForAnotherChannelIsRejected(t *testing.T) {
	rel := newRelease(t)
	rel.man.Channel = "beta"
	rel.sign(t)

	_, err := installer.Run(context.Background(), rel.options(filepath.Join(t.TempDir(), "client")))
	if !errors.Is(err, installer.ErrManifest) {
		t.Fatalf("got %v, want ErrManifest", err)
	}
}

func TestPackageWithoutEntrypointIsRejected(t *testing.T) {
	rel := newRelease(t)
	rel.man.Entrypoint = "Missing.exe"
	rel.sign(t)

	_, err := installer.Run(context.Background(), rel.options(filepath.Join(t.TempDir(), "client")))
	if !errors.Is(err, installer.ErrPackage) {
		t.Fatalf("got %v, want ErrPackage", err)
	}
}

// TestA32BitLauncherIsRefusedBeforeInstall proves that a correctly signed
// package cannot put a 32-bit launcher on disk: Wails v2 has no windows/386
// target, so such a package could never start.
func TestA32BitLauncherIsRefusedBeforeInstall(t *testing.T) {
	rel := newRelease(t)
	zipPath := filepath.Join(t.TempDir(), "i386.zip")

	payloadDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(payloadDir, config.DefaultEntrypoint),
		peLauncher(t, pearch.MachineI386), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := pack.Zip(context.Background(), pack.Options{
		SourceDir: payloadDir, Output: zipPath,
	})
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	rel.body, err = os.ReadFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	rel.man.Package.Size = res.Size
	rel.man.Package.SHA256 = res.SHA256
	rel.sign(t)

	target := filepath.Join(t.TempDir(), "client")
	_, err = installer.Run(context.Background(), rel.options(target))
	if !errors.Is(err, installer.ErrArchitecture) {
		t.Fatalf("got %v, want ErrArchitecture", err)
	}
	if installer.Classify(err) != installer.CodeArchitecture {
		t.Fatalf("Classify = %q", installer.Classify(err))
	}
	if _, statErr := os.Stat(filepath.Join(target, config.DefaultEntrypoint)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("the refused launcher was still installed: %v", statErr)
	}
}

func TestCancellationStopsTheInstall(t *testing.T) {
	rel := newRelease(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := installer.Run(ctx, rel.options(filepath.Join(t.TempDir(), "client")))
	if err == nil {
		t.Fatal("a cancelled context must abort the install")
	}
	if !installer.IsCancelled(err) {
		t.Fatalf("got %v, want a cancellation", err)
	}
	if installer.Classify(err) != installer.CodeCancelled {
		t.Fatalf("Classify = %q", installer.Classify(err))
	}
}

func TestCheckReadsThePublishedVersion(t *testing.T) {
	rel := newRelease(t)
	got, err := installer.Check(context.Background(), installer.Options{
		ManifestURL: rel.url,
		HTTPClient:  rel.server.Client(),
		PublicKey:   rel.pub,
	})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if got.Version != "1.4.2" {
		t.Fatalf("version = %q", got.Version)
	}
	if got.Size != int64(len(rel.body)) {
		t.Fatalf("size = %d", got.Size)
	}
}

func TestMarkerRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if marker, err := installer.ReadMarker(dir); err != nil || marker != nil {
		t.Fatalf("a folder without a record must read as (nil, nil): %+v, %v", marker, err)
	}
	want := installer.Marker{
		Product:     config.ProductName,
		Version:     "9.9.9",
		Channel:     config.Channel,
		SHA256:      "abc",
		Entrypoint:  "Nebula.exe",
		InstalledAt: time.Now().UTC().Truncate(time.Second),
	}
	if err := installer.WriteMarker(dir, want); err != nil {
		t.Fatalf("WriteMarker: %v", err)
	}
	got, err := installer.ReadMarker(dir)
	if err != nil {
		t.Fatalf("ReadMarker: %v", err)
	}
	if got == nil || got.Version != want.Version {
		t.Fatalf("got %+v", got)
	}
}

func TestClassify(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{nil, ""},
		{context.Canceled, installer.CodeCancelled},
		{installer.ErrNetwork, installer.CodeNetwork},
		{installer.ErrSignature, installer.CodeSignature},
		{installer.ErrIntegrity, installer.CodeIntegrity},
		{installer.ErrManifest, installer.CodeManifest},
		{installer.ErrArchitecture, installer.CodeArchitecture},
		{installer.ErrTarget, installer.CodeTarget},
		{os.ErrPermission, installer.CodePermission},
		{installer.ErrDisk, installer.CodeDisk},
		{errors.New("boom"), installer.CodeUnknown},
	}
	for _, c := range cases {
		if got := installer.Classify(c.err); got != c.want {
			t.Errorf("Classify(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestForeignFolderIsRefused(t *testing.T) {
	rel := newRelease(t)
	target := filepath.Join(t.TempDir(), "Documents")
	mustWrite(t, filepath.Join(target, "coursework.txt"), "important")

	_, err := installer.Run(context.Background(), rel.options(target))
	if !errors.Is(err, installer.ErrTarget) {
		t.Fatalf("got %v, want ErrTarget", err)
	}
	if code := installer.Classify(err); code != installer.CodeTarget {
		t.Fatalf("Classify = %q", code)
	}

	// The user's own data must be untouched and nothing installed beside it.
	got, readErr := os.ReadFile(filepath.Join(target, "coursework.txt"))
	if readErr != nil || string(got) != "important" {
		t.Fatalf("user data was modified: %q, %v", got, readErr)
	}
	if _, statErr := os.Stat(filepath.Join(target, "Nebula.exe")); !os.IsNotExist(statErr) {
		t.Fatal("files were installed into a foreign folder")
	}
}

func TestFolderWithLostRecordIsRepairable(t *testing.T) {
	rel := newRelease(t)
	target := filepath.Join(t.TempDir(), "Client")
	// A previous installation whose record was lost still holds the launcher.
	mustWrite(t, filepath.Join(target, "Nebula.exe"), "old-launcher")

	if _, err := installer.Run(context.Background(), rel.options(target)); err != nil {
		t.Fatalf("repair was refused: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(target, "Nebula.exe"))
	if err != nil || !bytes.Equal(got, peLauncher(t, pearch.MachineAMD64)) {
		t.Fatalf("launcher was not repaired: %d bytes, %v", len(got), err)
	}
}

func TestEncryptedPackageInstalls(t *testing.T) {
	rel := newRelease(t)
	key := bytes.Repeat([]byte{0x11}, cryptogcm.KeySize)

	var sealed bytes.Buffer
	if err := cryptogcm.Encrypt(key, "pkg-1", bytes.NewReader(rel.body), &sealed); err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	rel.body = sealed.Bytes()
	rel.man.Package.Size = int64(len(rel.body))
	rel.man.Package.SHA256 = verify.SHA256Bytes(rel.body)
	rel.man.Package.Encrypted = true
	rel.man.Package.KeyID = "pkg-1"
	rel.sign(t)

	target := filepath.Join(t.TempDir(), "Client")
	opt := rel.options(target)
	opt.PackageKey = func(string) ([]byte, error) { return key, nil }

	res, err := installer.Run(context.Background(), opt)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Files != 3 {
		t.Fatalf("files = %d, want 3", res.Files)
	}
	if _, err := os.Stat(filepath.Join(target, "Nebula.exe")); err != nil {
		t.Fatalf("entrypoint missing after an encrypted install: %v", err)
	}
}

func TestEncryptedPackageKeyIDMismatchIsRefused(t *testing.T) {
	rel := newRelease(t)
	key := bytes.Repeat([]byte{0x22}, cryptogcm.KeySize)

	var sealed bytes.Buffer
	if err := cryptogcm.Encrypt(key, "pkg-1", bytes.NewReader(rel.body), &sealed); err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	rel.body = sealed.Bytes()
	rel.man.Package.Size = int64(len(rel.body))
	rel.man.Package.SHA256 = verify.SHA256Bytes(rel.body)
	rel.man.Package.Encrypted = true
	rel.man.Package.KeyID = "pkg-2" // the container says pkg-1
	rel.sign(t)

	opt := rel.options(filepath.Join(t.TempDir(), "Client"))
	opt.PackageKey = func(string) ([]byte, error) { return key, nil }

	_, err := installer.Run(context.Background(), opt)
	if !errors.Is(err, installer.ErrDecrypt) {
		t.Fatalf("got %v, want ErrDecrypt", err)
	}
}
