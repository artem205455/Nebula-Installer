package releaseserve

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"

	nebulaConfig "github.com/nebula-client/installer/internal/config"
)

// zipOf builds a ZIP of the given files, in the order the map yields them. The
// bytes are what the server reads: a release package is an archive, and a test
// that handed it a string would be testing a different thing.
func zipOf(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, data := range files {
		entry, err := writer.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err != nil {
			t.Fatalf("zip entry %s: %v", name, err)
		}
		if _, err := entry.Write(data); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buffer.Bytes()
}

// filesManifestOf is the `nebula-files.json` a package carries: one entry per
// file it installs, with that file's real size and SHA-256.
type manifestEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func filesManifestOf(t *testing.T, paths map[string][]byte) []byte {
	t.Helper()
	entries := make([]manifestEntry, 0, len(paths))
	for path, data := range paths {
		sum := sha256.Sum256(data)
		entries = append(entries, manifestEntry{Path: path, Size: int64(len(data)),
			SHA256: hex.EncodeToString(sum[:])})
	}
	document := map[string]any{"schema": 1, "client": "1.0.0", "files": entries}
	body, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("manifest json: %v", err)
	}
	return body
}

// releaseManifest is a manifest-shaped document that names one package: its
// real size, its real digest and the format the release has.
func releaseManifest(component, version, packageURL, format string, pkg []byte) []byte {
	sum := sha256.Sum256(pkg)
	return []byte(fmt.Sprintf(`{
  "schema": 2,
  "component": %q,
  "channel": "stable",
  "version": %q,
  "released_at": "2026-12-05T11:39:51Z",
  "notes": "Nebula %s %s",
  "package": {
    "url": %q,
    "size": %d,
    "sha256": %q,
    "format": %q,
    "compression": "deflate"
  },
  "signature": "%s",
  "key_id": %q
}
`, component, version, component, version, packageURL, len(pkg),
		hex.EncodeToString(sum[:]), format, "AAAA", keyFor(component)))
}

// clientRelease puts one client release into the fake GitHub and returns the
// setup serving it.
func clientRelease(t *testing.T, packageName string, pkg []byte, fileFormat string) (*testSetup, []byte) {
	t.Helper()
	setup := newTestServer(t, nil)
	document := releaseManifest("client", "1.0.0",
		"https://nebula.test/client/stable/"+packageName, fileFormat, pkg)
	assets := setup.fake.releases["artem205455/Nebula-Client@client-stable"].assets
	for name := range assets {
		if name != "1.8.9.jar" {
			delete(assets, name)
		}
	}
	assets[packageName] = pkg
	assets["client-manifest.json"] = document
	return setup, document
}

func versionsOf(t *testing.T, url string) (versionsDocument, []byte) {
	t.Helper()
	resp, body := get(t, url, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: status = %d (%s)", url, resp.StatusCode, body)
	}
	var document versionsDocument
	if err := json.Unmarshal(body, &document); err != nil {
		t.Fatalf("the answer is not a versions document: %v (%s)", err, body)
	}
	return document, body
}

// filesOf turns a version's file list into a map keyed by the path the package
// uses, so a test can name a real path rather than a position.
func filesOf(entry versionEntry) map[string]PackageFile {
	out := make(map[string]PackageFile, len(entry.Files))
	for _, file := range entry.Files {
		out[file.Path] = file
	}
	return out
}

// The package the client builds today: the jar at the launcher's own path, and
// the checksum manifest that describes it. The route has to report exactly the
// names the archive holds, with the digest the manifest carries.
func TestVersionsReportsThePackageAtItsOwnPaths(t *testing.T) {
	jar := []byte("nebula-client-jar-bytes")
	files := map[string][]byte{".nebula/client/1.8.9.jar": jar}
	files[filesManifestName] = filesManifestOf(t, files)
	packageBytes := zipOf(t, files)

	setup, _ := clientRelease(t, "nebula-client-1.0.0.zip", packageBytes, "zip")
	document, body := versionsOf(t, setup.http.URL+"/client/versions.json")

	if document.Schema != versionsSchema {
		t.Fatalf("schema = %d, want %d", document.Schema, versionsSchema)
	}
	if document.Component != "client" || document.Channel != "stable" {
		t.Fatalf("component/channel = %q/%q (%s)", document.Component, document.Channel, body)
	}
	if len(document.Versions) != 1 {
		t.Fatalf("versions = %d, want 1 (%s)", len(document.Versions), body)
	}
	entry := document.Versions[0]
	if entry.Version != "1.0.0" {
		t.Fatalf("version = %q", entry.Version)
	}
	if entry.Package.Name != "nebula-client-1.0.0.zip" || entry.Package.Format != "zip" {
		t.Fatalf("package = %+v", entry.Package)
	}
	if entry.Package.Size != int64(len(packageBytes)) {
		t.Fatalf("package size = %d, want %d", entry.Package.Size, len(packageBytes))
	}
	sum := sha256.Sum256(packageBytes)
	if entry.Package.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("package sha256 = %q", entry.Package.SHA256)
	}
	if entry.Manifest != "https://nebula.test/client/stable/client-manifest.json" {
		t.Fatalf("manifest url = %q", entry.Manifest)
	}
	filesByPath := filesOf(entry)
	jarFile, ok := filesByPath[".nebula/client/1.8.9.jar"]
	if !ok {
		t.Fatalf("the jar is missing from the file list: %s", body)
	}
	jarSum := sha256.Sum256(jar)
	if jarFile.SHA256 != hex.EncodeToString(jarSum[:]) || jarFile.Size != int64(len(jar)) {
		t.Fatalf("jar entry = %+v", jarFile)
	}
	if _, ok := filesByPath[filesManifestName]; !ok {
		t.Fatalf("the checksum manifest is missing from the file list: %s", body)
	}
	if entry.Contract == nil || !entry.Contract.Complete {
		t.Fatalf("contract = %+v, want a complete one", entry.Contract)
	}
	if entry.Contract.Manifest != filesManifestName {
		t.Fatalf("contract manifest = %q", entry.Contract.Manifest)
	}
}

// The package that is actually published under client-stable 1.0.0 puts the mod
// at `mods/NebulaClient-1.0.0.jar`. The route reports that path, unchanged and
// unrenamed, because a launcher has to install what the release holds and the
// contract is derived from the release, not from the server's idea of a layout.
func TestVersionsReportsTheLegacyModsLayoutAsItIs(t *testing.T) {
	jar := []byte("nebula-client-1.0.0-jar")
	files := map[string][]byte{"mods/NebulaClient-1.0.0.jar": jar}
	files[filesManifestName] = filesManifestOf(t, files)
	packageBytes := zipOf(t, files)

	setup, _ := clientRelease(t, "nebula-client-1.0.0.zip", packageBytes, "zip")
	document, body := versionsOf(t, setup.http.URL+"/client/versions.json")
	if len(document.Versions) != 1 {
		t.Fatalf("versions = %d (%s)", len(document.Versions), body)
	}
	filesByPath := filesOf(document.Versions[0])
	if _, ok := filesByPath["mods/NebulaClient-1.0.0.jar"]; !ok {
		t.Fatalf("the legacy path is not reported as it is: %s", body)
	}
	if _, ok := filesByPath[".nebula/client/1.8.9.jar"]; ok {
		t.Fatalf("the server renamed an entry it does not own: %s", body)
	}
	if !document.Versions[0].Contract.Complete {
		t.Fatalf("contract = %+v", document.Versions[0].Contract)
	}
}

// A jar release is one file: the mod itself, published under its own name. The
// file list says so instead of inventing a tree inside it.
func TestVersionsDescribesAJarRelease(t *testing.T) {
	jar := []byte("the-mod-jar")
	setup := newTestServer(t, nil)
	document := releaseManifest("client", "1.0.0",
		"https://nebula.test/client/stable/1.8.9.jar", "jar", jar)
	assets := setup.fake.releases["artem205455/Nebula-Client@client-stable"].assets
	for name := range assets {
		delete(assets, name)
	}
	assets["1.8.9.jar"] = jar
	assets["client-manifest.json"] = document

	versions, body := versionsOf(t, setup.http.URL+"/client/versions.json")
	if len(versions.Versions) != 1 {
		t.Fatalf("versions = %d (%s)", len(versions.Versions), body)
	}
	entry := versions.Versions[0]
	if entry.Package.Format != "jar" || entry.Package.Name != "1.8.9.jar" {
		t.Fatalf("package = %+v", entry.Package)
	}
	if len(entry.Files) != 1 || entry.Files[0].Path != "1.8.9.jar" ||
		entry.Files[0].Size != int64(len(jar)) {
		t.Fatalf("files = %+v", entry.Files)
	}
	if entry.Contract == nil || !entry.Contract.Complete {
		t.Fatalf("contract = %+v", entry.Contract)
	}
}

// A package carrying a file its own checksum manifest does not describe is
// reported as incomplete, with the name, before a player meets the refusal.
func TestVersionsReportsAnUndescribedFile(t *testing.T) {
	jar := []byte("nebula-client-jar")
	described := map[string][]byte{".nebula/client/1.8.9.jar": jar}
	files := map[string][]byte{
		".nebula/client/1.8.9.jar": jar,
		"saves/world/level.dat":    []byte("a player's world"),
	}
	files[filesManifestName] = filesManifestOf(t, described)
	packageBytes := zipOf(t, files)

	setup, _ := clientRelease(t, "nebula-client-1.0.0.zip", packageBytes, "zip")
	document, body := versionsOf(t, setup.http.URL+"/client/versions.json")
	entry := document.Versions[0]
	if entry.Contract == nil || entry.Contract.Complete {
		t.Fatalf("contract = %+v, want an incomplete one (%s)", entry.Contract, body)
	}
	joined := fmt.Sprint(entry.Contract.Warnings)
	if !bytes.Contains([]byte(joined), []byte("saves/world/level.dat")) {
		t.Fatalf("the warnings do not name the file: %s", joined)
	}
}

// A digest in the package's own manifest that is missing or malformed is a
// package the launcher refuses, and the route says which entry it was.
func TestVersionsReportsABrokenChecksumManifest(t *testing.T) {
	files := map[string][]byte{
		".nebula/client/1.8.9.jar": []byte("jar"),
		filesManifestName:          []byte(`{"schema":1,"files":[{"path":".nebula/client/1.8.9.jar","size":3}]}`),
	}
	setup, _ := clientRelease(t, "nebula-client-1.0.0.zip", zipOf(t, files), "zip")
	document, body := versionsOf(t, setup.http.URL+"/client/versions.json")
	entry := document.Versions[0]
	if entry.Contract == nil || entry.Contract.Complete {
		t.Fatalf("contract = %+v, want an incomplete one (%s)", entry.Contract, body)
	}
	if len(entry.Files) != 2 {
		t.Fatalf("files = %+v", entry.Files)
	}
	for _, file := range entry.Files {
		if file.SHA256 != "" {
			t.Fatalf("%s carries a digest the package does not state", file.Path)
		}
	}
}

// The installer's own release, so an installed copy can tell whether it is out
// of date: one binary, and the checksum the release publishes beside it.
func TestVersionsDescribesTheInstallerRelease(t *testing.T) {
	// The shared fixture serves the launcher and the client; the installer's own
	// release is what an installed copy asks about, so it is named here.
	const key = "artem205455/Nebula-Installer@installer-stable"
	setup := newTestServer(t, func(c *Config) {
		c.Installer = Component{Name: "installer", Repo: "artem205455/Nebula-Installer",
			Tag: "installer-stable"}
	})
	if setup.fake.releases[key] == nil {
		setup.fake.releases[key] = &fakeRelease{tag: "installer-stable", assets: map[string][]byte{}}
	}
	assets := setup.fake.releases[key].assets
	binary := []byte("installer-binary")
	sum := sha256.Sum256(binary)
	assets[InstallerAsset] = binary
	assets[InstallerChecksum] = []byte(hex.EncodeToString(sum[:]) + "  " + InstallerAsset + "\n")

	document, body := versionsOf(t, setup.http.URL+"/installer/versions.json")
	if len(document.Versions) != 1 {
		t.Fatalf("versions = %d (%s)", len(document.Versions), body)
	}
	entry := document.Versions[0]
	if entry.Version != nebulaConfig.InstallerVersion {
		t.Fatalf("version = %q", entry.Version)
	}
	if entry.Package.Name != InstallerAsset || entry.Package.Size != int64(len(binary)) {
		t.Fatalf("package = %+v", entry.Package)
	}
	if entry.Package.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("sha256 = %q", entry.Package.SHA256)
	}
	if entry.Contract == nil || !entry.Contract.Complete {
		t.Fatalf("contract = %+v", entry.Contract)
	}
}

func TestVersionsRefusesAnUnknownOrUnservedComponent(t *testing.T) {
	setup := newTestServer(t, nil)
	resp, body := get(t, setup.http.URL+"/gateway/versions.json", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d (%s)", resp.StatusCode, body)
	}
	if code := errorCode(resp); code != CodeNotFound {
		t.Fatalf("error code = %q", code)
	}

	launcherOnly := newTestServer(t, func(c *Config) { c.ServeComponent = "launcher" })
	resp, body = get(t, launcherOnly.http.URL+"/client/versions.json", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d (%s)", resp.StatusCode, body)
	}
	if code := errorCode(resp); code != CodeNotServed {
		t.Fatalf("error code = %q", code)
	}
}

// The route is metadata, so it is read on every update check: one GitHub round
// trip per AssetCacheTTL, not one per request.
func TestVersionsIsCachedForTheAssetTTL(t *testing.T) {
	jar := []byte("cache-jar")
	files := map[string][]byte{".nebula/client/1.8.9.jar": jar}
	files[filesManifestName] = filesManifestOf(t, files)
	setup, _ := clientRelease(t, "nebula-client-1.0.0.zip", zipOf(t, files), "zip")

	if _, body := versionsOf(t, setup.http.URL+"/client/versions.json"); len(body) == 0 {
		t.Fatal("no answer")
	}
	after := atomic.LoadInt32(&setup.fake.releaseHit)
	if _, body := versionsOf(t, setup.http.URL+"/client/versions.json"); len(body) == 0 {
		t.Fatal("no answer")
	}
	if got := atomic.LoadInt32(&setup.fake.releaseHit); got != after {
		t.Fatalf("the second request asked GitHub again: %d → %d", after, got)
	}
}

// A name that cannot be a path inside a game folder is refused while it is being
// reported, so the route never advertises an entry the launcher must reject.
func TestArchivePathRules(t *testing.T) {
	refused := []string{"", "../escape", "/absolute", `mods\client.jar`, "C:/client.jar",
		"mods/../client.jar", "mods//client.jar", "./client.jar"}
	for _, name := range refused {
		if archivePathProblem(name) == "" {
			t.Fatalf("%q was accepted", name)
		}
	}
	allowed := []string{".nebula/client/1.8.9.jar", "nebula-files.json", "mods/NebulaClient-1.0.0.jar"}
	for _, name := range allowed {
		if problem := archivePathProblem(name); problem != "" {
			t.Fatalf("%q was refused: %s", name, problem)
		}
	}
	if got := packageNameFromURL("https://host/client/stable/nebula-client-1.0.0.zip?x=1"); got != "nebula-client-1.0.0.zip" {
		t.Fatalf("package name = %q", got)
	}
	if got := packageNameFromURL("https://host"); got != "" {
		t.Fatalf("package name = %q", got)
	}
}
