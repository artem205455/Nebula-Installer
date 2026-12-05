package releaseserve

// The versions of a component this server publishes, and what each one actually
// contains.
//
// The installer learns about the launcher from one fixed manifest URL, which is
// all it ever needed: it installs once. The launcher installs and updates the
// client, so it needs the other direction as well — which releases exist, which
// one is current, and which files each of them is made of. Those are the facts
// this route publishes:
//
//	GET /{component}/versions.json
//
// It is metadata, never authority: what a client may install is decided by the
// signed manifest and the package's SHA-256, and this document adds the release's
// real file list on top so nothing has to be guessed from an asset's name. A
// launcher that cannot reach it still installs, because the package carries its
// own `nebula-files.json`.

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	nebulaConfig "github.com/nebula-client/installer/internal/config"
)

// versionsSchema is the document's own version, so a reader can refuse a newer
// shape instead of misreading it.
const versionsSchema = 1

// versionsDocument is the answer of GET /{component}/versions.json.
type versionsDocument struct {
	Schema      int            `json:"schema"`
	Component   string         `json:"component"`
	Channel     string         `json:"channel"`
	GeneratedAt string         `json:"generatedAt"`
	Versions    []versionEntry `json:"versions"`
}

// versionEntry is one published release of one component.
type versionEntry struct {
	Version    string         `json:"version"`
	Channel    string         `json:"channel"`
	ReleasedAt string         `json:"releasedAt,omitempty"`
	Notes      string         `json:"notes,omitempty"`
	Manifest   string         `json:"manifest,omitempty"`
	Package    versionPackage `json:"package"`
	Files      []PackageFile  `json:"files"`
	Contract   *contractState `json:"contract,omitempty"`
}

// versionPackage is the downloadable artefact the signed manifest names.
type versionPackage struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256,omitempty"`
	Format string `json:"format"`
}

// contractState reports whether the release's files describe themselves, which
// is the property the launcher's install check depends on.
type contractState struct {
	Manifest string   `json:"manifest,omitempty"`
	Complete bool     `json:"complete"`
	Warnings []string `json:"warnings,omitempty"`
}

// cachedVersions keeps one component's answer for AssetCacheTTL.
type cachedVersions struct {
	document versionsDocument
	fetched  time.Time
}

// cachedShape keeps one package's file list, keyed by the asset id it was read
// from. A package is replaced in place with --clobber, so the id changes when
// its bytes do, and a stale entry can never describe a new download.
type cachedShape struct {
	shape   PackageShape
	fetched time.Time
}

// handleVersions answers the release list of one component.
func (s *Server) handleVersions(w http.ResponseWriter, r *http.Request) {
	component, ok := s.cfg.Component(r.PathValue("component"))
	if !ok {
		s.writeError(w, r, newError(CodeNotFound,
			"unknown component "+strconv.Quote(r.PathValue("component"))+
				"; this server serves the installer, launcher and client", nil))
		return
	}
	if !s.cfg.Serves(component.Name) {
		s.writeError(w, r, newError(CodeNotServed, fmt.Sprintf(
			"this instance serves the %s only; the %s has its own port",
			s.cfg.servedLabel(), component.Name), nil))
		return
	}
	document, err := s.versionsDocument(r.Context(), component)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, document)
}

// versionsDocument builds (or reuses) one component's release list.
func (s *Server) versionsDocument(ctx context.Context, component Component) (versionsDocument, error) {
	key := component.Name + "/" + component.Tag
	now := s.now()

	s.mu.RLock()
	entry, ok := s.versionsCache[key]
	s.mu.RUnlock()
	if ok && s.cfg.AssetCacheTTL > 0 && now.Sub(entry.fetched) < s.cfg.AssetCacheTTL {
		return entry.document, nil
	}

	versions, err := s.versionEntries(ctx, component)
	if err != nil {
		return versionsDocument{}, err
	}
	document := versionsDocument{
		Schema:      versionsSchema,
		Component:   component.Name,
		Channel:     nebulaConfig.Channel,
		GeneratedAt: now.UTC().Format(time.RFC3339),
		Versions:    versions,
	}
	s.mu.Lock()
	s.versionsCache[key] = cachedVersions{document: document, fetched: now}
	s.mu.Unlock()
	return document, nil
}

// versionEntries reads every release the component publishes today.
//
// A component releases under one rolling stable tag, so the list holds exactly
// what that release is: its version, its metadata and its files. When a
// component starts keeping several releases, this is the one function that has
// to learn to read them.
func (s *Server) versionEntries(ctx context.Context, component Component) ([]versionEntry, error) {
	if component.Name == s.cfg.Installer.Name {
		entry, err := s.installerVersion(ctx, component)
		if err != nil {
			return nil, err
		}
		return []versionEntry{entry}, nil
	}

	asset, err := s.resolve(ctx, component, component.ManifestName)
	if err != nil {
		return nil, err
	}
	_, doc, err := s.fetchManifest(ctx, component, asset)
	if err != nil {
		return nil, err
	}

	name := packageNameFromURL(doc.Package.URL)
	if name == "" {
		return nil, newError(CodeManifestInvalid, fmt.Sprintf(
			"the %s manifest's package URL %q names no file", component.Name,
			quoteName(doc.Package.URL)), nil)
	}
	if _, allowed := allowedAsset(component, name); !allowed {
		return nil, newError(CodeManifestInvalid, fmt.Sprintf(
			"the %s manifest names %s as its package, which is not an asset of that release",
			component.Name, quoteName(name)), nil)
	}
	packageAsset, err := s.resolve(ctx, component, name)
	if err != nil {
		return nil, err
	}
	shape, err := s.packageShape(ctx, component, packageAsset, doc.Package.Format)
	if err != nil {
		return nil, err
	}

	entry := versionEntry{
		Version:    doc.Version,
		Channel:    firstNonEmpty(doc.Channel, nebulaConfig.Channel),
		ReleasedAt: doc.ReleasedAt,
		Notes:      doc.Notes,
		Manifest:   s.cfg.PublicBaseURL + "/" + component.Name + "/stable/" + component.ManifestName,
		Package: versionPackage{
			Name:   packageAsset.Name,
			URL:    doc.Package.URL,
			Size:   packageAsset.Size,
			SHA256: strings.ToLower(strings.TrimSpace(doc.Package.SHA256)),
			Format: shape.Format,
		},
		Files: shape.Files,
	}
	// The checksum manifest inside a client package is the release contract the
	// launcher checks an installation against, so it is reported for the client.
	// Another component's package is an application's tree, and its file list is
	// published without a claim about a contract it does not have.
	if shape.ContractManifest != "" || component.Name == s.cfg.Client.Name {
		entry.Contract = &contractState{
			Manifest: shape.ContractManifest,
			Complete: shape.ContractComplete,
			Warnings: shape.Warnings,
		}
	}
	// The manifest states a size and a digest; the asset is what GitHub serves.
	// A disagreement is reported rather than papered over: a package replaced
	// after it was signed is a package no client can install.
	if entry.Contract != nil && doc.Package.Size > 0 && doc.Package.Size != packageAsset.Size {
		entry.Contract.Complete = false
		entry.Contract.Warnings = append(entry.Contract.Warnings, fmt.Sprintf(
			"the manifest states %d bytes for %s, GitHub serves %d",
			doc.Package.Size, quoteName(packageAsset.Name), packageAsset.Size))
	}
	return []versionEntry{entry}, nil
}

// installerVersion describes the installer's own release, so an installed copy
// can tell whether a newer one exists. Its assets are two fixed files and no
// manifest, and the checksum the release publishes beside them is read here.
func (s *Server) installerVersion(ctx context.Context, component Component) (versionEntry, error) {
	asset, err := s.resolve(ctx, component, InstallerAsset)
	if err != nil {
		return versionEntry{}, err
	}
	entry := versionEntry{
		Version: nebulaConfig.InstallerVersion,
		Channel: nebulaConfig.Channel,
		Notes:   "Nebula Installer " + nebulaConfig.InstallerVersion,
		Package: versionPackage{
			Name:   asset.Name,
			URL:    s.cfg.InstallerURL(),
			Size:   asset.Size,
			Format: "exe",
		},
		Files: []PackageFile{{Path: asset.Name, Size: asset.Size}},
	}
	checksum, err := s.resolve(ctx, component, InstallerChecksum)
	if err != nil {
		// The installer publishes it, so a release without it is incomplete —
		// but it is not a reason to answer nothing about the version.
		entry.Contract = &contractState{Complete: false, Warnings: []string{
			"the installer release has no readable " + InstallerChecksum}}
		return entry, nil
	}
	digest, err := s.readChecksum(ctx, checksum)
	if err != nil {
		entry.Contract = &contractState{Complete: false, Warnings: []string{
			"the installer's checksum cannot be read: " + err.Error()}}
		return entry, nil
	}
	entry.Package.SHA256 = digest
	entry.Contract = &contractState{Complete: true}
	return entry, nil
}

// readChecksum reads a `<file>.sha256` asset and returns the digest in it.
func (s *Server) readChecksum(ctx context.Context, asset *Asset) (string, error) {
	resp, err := s.gh.Open(ctx, asset.URL, "")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", newError(CodeUpstream, fmt.Sprintf(
			"%s answered HTTP %d", quoteName(asset.Name), resp.StatusCode), nil)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if err != nil {
		return "", newError(CodeUpstream, "the checksum file was cut short", err)
	}
	fields := strings.Fields(string(body))
	if len(fields) == 0 {
		return "", newError(CodeUpstream, "the checksum file is empty", nil)
	}
	digest := strings.ToLower(strings.TrimSpace(fields[0]))
	if len(digest) != 64 {
		return "", newError(CodeUpstream, "the checksum file holds no SHA-256", nil)
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return "", newError(CodeUpstream, "the checksum file's digest is not hex", err)
	}
	return digest, nil
}

// fetchManifest downloads a component's signed manifest and inspects it without
// re-serialising a byte of it.
func (s *Server) fetchManifest(ctx context.Context, component Component, asset *Asset) ([]byte, *manifestDoc, error) {
	resp, err := s.gh.Open(ctx, asset.URL, "")
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, upstreamError(resp, component, asset.Name)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestBytes+1))
	if err != nil {
		return nil, nil, newError(CodeUpstream, "the manifest download failed", err)
	}
	if len(body) > maxManifestBytes {
		return nil, nil, newError(CodeManifestInvalid, "the published manifest is larger than 2 MiB", nil)
	}
	doc, err := s.inspectManifest(component, body)
	if err != nil {
		return nil, nil, err
	}
	return body, doc, nil
}

// packageShape describes a package, reusing a shape read for the same asset id.
func (s *Server) packageShape(ctx context.Context, component Component, asset *Asset,
	format string) (PackageShape, error) {
	key := component.Name + "/" + strconv.FormatInt(asset.ID, 10) + "/" + asset.Name
	now := s.now()

	s.mu.RLock()
	entry, ok := s.packageCache[key]
	s.mu.RUnlock()
	if ok && s.cfg.AssetCacheTTL > 0 && now.Sub(entry.fetched) < s.cfg.AssetCacheTTL {
		return entry.shape, nil
	}

	shape, err := s.describePackage(ctx, asset, format)
	if err != nil {
		return PackageShape{}, err
	}
	s.mu.Lock()
	s.packageCache[key] = cachedShape{shape: shape, fetched: now}
	s.mu.Unlock()
	s.log.Info("described release package",
		"component", component.Name, "package", asset.Name, "format", shape.Format,
		"files", len(shape.Files), "bytes", asset.Size, "complete", shape.ContractComplete)
	return shape, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
