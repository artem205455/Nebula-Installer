package installer_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nebula-client/installer/internal/config"
	"github.com/nebula-client/installer/internal/installer"
	"github.com/nebula-client/installer/internal/pack"
	"github.com/nebula-client/installer/internal/pearch"
)

// release is a complete, self contained fake release database: the file list
// the Nebula Web server answers with, and the launcher package it describes.
type release struct {
	server *httptest.Server
	body   []byte
	size   int64
	digest string
	url    string
	// published is false when the database lists the launcher package at all.
	published bool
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

	zipPath := filepath.Join(t.TempDir(), "NebulaLauncher.zip")
	res, err := pack.Zip(context.Background(), pack.Options{SourceDir: payloadDir, Output: zipPath})
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	zipBytes, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatalf("read archive: %v", err)
	}

	rel := &release{
		body:      zipBytes,
		size:      res.Size,
		digest:    strings.ToLower(res.SHA256),
		published: true,
	}

	mux := http.NewServeMux()
	rel.server = httptest.NewTLSServer(mux)
	mux.HandleFunc("/releases", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(rel.list())
	})
	mux.HandleFunc("/releases/"+config.LauncherFileName, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		// Announce the real length so a test that shortens the body is caught by
		// the installer's size check rather than by the HTTP layer.
		w.Header().Set("Content-Length", strconv.Itoa(len(rel.body)))
		_, _ = w.Write(rel.body)
	})
	rel.url = rel.server.URL + "/releases"
	t.Cleanup(rel.server.Close)
	return rel
}

// list is the release database's answer: every published file with the size and
// the SHA-256 the database holds for it.
func (r *release) list() []byte {
	type entry struct {
		Name      string `json:"name"`
		Size      int64  `json:"size"`
		SHA256    string `json:"sha256"`
		UpdatedAt string `json:"updatedAt"`
		URL       string `json:"url"`
	}
	files := []entry{}
	if r.published {
		files = append(files, entry{
			Name:      config.LauncherFileName,
			Size:      r.size,
			SHA256:    r.digest,
			UpdatedAt: "2025-03-01 12:00:00",
			URL:       r.server.URL + "/releases/" + config.LauncherFileName,
		})
	}
	document, err := json.Marshal(map[string]any{
		"name":  "Nebula Web",
		"count": len(files),
		"files": files,
	})
	if err != nil {
		panic(err)
	}
	return document
}

// version is the label the installer records for the published bytes: the first
// twelve hex digits of the package's SHA-256.
func (r *release) version() string {
	return r.digest[:12]
}

// publish replaces the package the database lists: a test builds another
// archive and hands its bytes, size and digest over.
func (r *release) publish(t *testing.T, body []byte, size int64, digest string) {
	t.Helper()
	r.body = body
	r.size = size
	r.digest = strings.ToLower(digest)
}

func (r *release) options(target string) installer.Options {
	return installer.Options{
		TargetDir:       target,
		ReleaseIndexURL: r.url,
		HTTPClient:      r.server.Client(),
		SkipShortcut:    true,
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
	if res.Version != rel.version() {
		t.Fatalf("version = %q, want %q", res.Version, rel.version())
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
	if marker == nil || marker.Version != rel.version() {
		t.Fatalf("marker = %+v", marker)
	}
	if marker.SHA256 != rel.digest {
		t.Fatalf("marker digest = %s, want %s", marker.SHA256, rel.digest)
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

func TestReleaseDatabaseWithoutTheLauncherPackageIsRejected(t *testing.T) {
	rel := newRelease(t)
	rel.published = false
	target := filepath.Join(t.TempDir(), "client")

	_, err := installer.Run(context.Background(), rel.options(target))
	if !errors.Is(err, installer.ErrManifest) {
		t.Fatalf("got %v, want ErrManifest", err)
	}
	if installer.Classify(err) != installer.CodeManifest {
		t.Fatalf("Classify = %q", installer.Classify(err))
	}
	if _, statErr := os.Stat(filepath.Join(target, "Nebula.exe")); !os.IsNotExist(statErr) {
		t.Fatal("files were written although the database lists no package")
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

// The digest the database states is what the download is checked against: a
// package that does not hash to it is refused before anything is unpacked.
func TestAnotherDigestFromTheDatabaseIsRejected(t *testing.T) {
	rel := newRelease(t)
	rel.digest = strings.Repeat("ab", 32)

	_, err := installer.Run(context.Background(), rel.options(filepath.Join(t.TempDir(), "client")))
	if !errors.Is(err, installer.ErrIntegrity) {
		t.Fatalf("got %v, want ErrIntegrity", err)
	}
}

func TestPackageWithoutEntrypointIsRejected(t *testing.T) {
	rel := newRelease(t)
	payloadDir := t.TempDir()
	mustWrite(t, filepath.Join(payloadDir, "readme.txt"), "no launcher here")
	zipPath := filepath.Join(t.TempDir(), "payload.zip")
	res, err := pack.Zip(context.Background(), pack.Options{SourceDir: payloadDir, Output: zipPath})
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	body, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	rel.publish(t, body, res.Size, res.SHA256)

	_, err = installer.Run(context.Background(), rel.options(filepath.Join(t.TempDir(), "client")))
	if !errors.Is(err, installer.ErrPackage) {
		t.Fatalf("got %v, want ErrPackage", err)
	}
}

// TestA32BitLauncherIsRefusedBeforeInstall proves that a package matching the
// database cannot put a 32-bit launcher on disk: Wails v2 has no windows/386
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
	body, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	rel.publish(t, body, res.Size, res.SHA256)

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
		ReleaseIndexURL: rel.url,
		HTTPClient:      rel.server.Client(),
	})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if got.Version != rel.version() {
		t.Fatalf("version = %q, want %q", got.Version, rel.version())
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
