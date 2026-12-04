// Package manifest models the signed release manifests the installer consumes.
//
// There are two of them — one per component — and they share this document but
// never stand in for each other:
//
//	launcher-manifest.json   component "launcher"  read by the installer and by
//	                                               the launcher itself
//	client-manifest.json     component "client"    read by the launcher only
//
// The `component` field is signed like every other field, so a client package
// cannot be passed off as a launcher update. The signature covers a canonical
// re-serialisation of the document with the signature fields removed (see
// SigningPayload); the release tool uses the exact same function, which is what
// makes the canonical form well defined. docs/SIGNING.md documents the byte
// layout for third party verifiers.
package manifest

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/nebula-client/installer/internal/paths"
)

// SupportedSchema is the manifest schema this installer understands. A build
// must refuse anything newer, because it cannot know what changed.
const SupportedSchema = 2

// The components a manifest may describe.
const (
	// ComponentLauncher is the desktop application this installer installs.
	ComponentLauncher = "launcher"
	// ComponentClient is the Minecraft mod the launcher installs.
	ComponentClient = "client"
)

// ErrSignatureMissing is returned when a manifest carries no signature.
var ErrSignatureMissing = errors.New("manifest is not signed")

// Manifest describes one published release of one component.
type Manifest struct {
	Schema            int       `json:"schema"`
	Component         string    `json:"component"`
	Channel           string    `json:"channel"`
	Version           string    `json:"version"`
	ReleasedAt        time.Time `json:"released_at"`
	Notes             string    `json:"notes,omitempty"`
	Entrypoint        string    `json:"entrypoint,omitempty"`
	RequiredInstaller string    `json:"required_installer,omitempty"`
	Package           Package   `json:"package"`
	Signature         string    `json:"signature"`
	KeyID             string    `json:"key_id,omitempty"`
}

// Package describes the downloadable artefact.
type Package struct {
	URL         string `json:"url"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	Format      string `json:"format"`
	Compression string `json:"compression,omitempty"`
	Encrypted   bool   `json:"encrypted,omitempty"`
	KeyID       string `json:"key_id,omitempty"`
}

// signedPayload is the manifest without signature and key_id. Field order is
// fixed and there are no maps, so encoding/json always produces the same bytes.
type signedPayload struct {
	Schema            int       `json:"schema"`
	Component         string    `json:"component"`
	Channel           string    `json:"channel"`
	Version           string    `json:"version"`
	ReleasedAt        time.Time `json:"released_at"`
	Notes             string    `json:"notes,omitempty"`
	Entrypoint        string    `json:"entrypoint,omitempty"`
	RequiredInstaller string    `json:"required_installer,omitempty"`
	Package           Package   `json:"package"`
}

// SigningPayload returns the canonical bytes that are signed and verified.
func (m *Manifest) SigningPayload() ([]byte, error) {
	if m == nil {
		return nil, errors.New("manifest is nil")
	}
	// Normalise the digest so a manifest written with uppercase hex still
	// produces the same signed bytes.
	pkg := m.Package
	pkg.SHA256 = pkg.NormalizedSHA256()
	p := signedPayload{
		Schema:            m.Schema,
		Component:         m.NormalizedComponent(),
		Channel:           m.Channel,
		Version:           m.Version,
		ReleasedAt:        m.ReleasedAt.UTC(),
		Notes:             m.Notes,
		Entrypoint:        m.Entrypoint,
		RequiredInstaller: m.RequiredInstaller,
		Package:           pkg,
	}
	// Marshalling a struct without maps is deterministic, so both sides agree
	// byte for byte.
	return json.Marshal(p)
}

// NormalizedComponent is the component name in the form both ends compare.
func (m *Manifest) NormalizedComponent() string {
	if m == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(m.Component))
}

// Parse decodes and validates a manifest document. Plain http package URLs are
// refused; see ParseWithPolicy for the one exception.
func Parse(data []byte) (*Manifest, error) {
	return ParseWithPolicy(data, Policy{})
}

// ParseWithPolicy decodes and validates a manifest document against a transport
// policy.
func ParseWithPolicy(data []byte, policy Policy) (*Manifest, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("manifest is empty")
	}
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("manifest is not valid JSON: %w", err)
	}
	if err := m.ValidateWithPolicy(policy); err != nil {
		return nil, err
	}
	return &m, nil
}

// Policy is the transport rule a manifest is checked against. The zero value —
// https only — is what every caller gets unless it says otherwise.
//
// AllowHTTPHosts exists for one case: a distribution server that is published
// without TLS, whose address the build already carries. The hosts come from the
// build's configuration, never from the document being checked, so a manifest
// cannot widen its own permissions even when its signature is genuine.
type Policy struct {
	// AllowHTTPHosts lists "host" or "host:port" values for which a plain http
	// package URL is accepted.
	AllowHTTPHosts []string
	// AllowAnyHTTP disables the scheme check altogether. Only a dev build or a
	// test sets it, through the same flag that already lets those download over
	// plain http; a release build never does.
	AllowAnyHTTP bool
}

// AllowsHTTP reports whether plain http to host is accepted.
func (p Policy) AllowsHTTP(host string) bool {
	host = strings.TrimSpace(host)
	if host == "" {
		return false
	}
	for _, allowed := range p.AllowHTTPHosts {
		if strings.EqualFold(strings.TrimSpace(allowed), host) {
			return true
		}
	}
	return false
}

// Validate enforces every invariant, including a well formed signature.
func (m *Manifest) Validate() error {
	return m.ValidateWithPolicy(Policy{})
}

// ValidateWithPolicy enforces every invariant, including a well formed
// signature, against a transport policy.
func (m *Manifest) ValidateWithPolicy(policy Policy) error {
	if err := m.ValidateContentWithPolicy(policy); err != nil {
		return err
	}
	return m.validateSignature()
}

// ValidateContent checks everything except the signature. The release tool uses
// it before signing, when the signature field is still empty.
func (m *Manifest) ValidateContent() error {
	return m.ValidateContentWithPolicy(Policy{})
}

// ValidateContentWithPolicy checks everything except the signature, against a
// transport policy.
func (m *Manifest) ValidateContentWithPolicy(policy Policy) error {
	if m == nil {
		return errors.New("manifest is nil")
	}
	if m.Schema != SupportedSchema {
		return fmt.Errorf("unsupported manifest schema %d (this build understands %d)", m.Schema, SupportedSchema)
	}
	switch m.NormalizedComponent() {
	case ComponentLauncher:
		if err := validateEntrypoint(m.Entrypoint); err != nil {
			return err
		}
	case ComponentClient:
		// A mod jar has no entrypoint, and accepting one would suggest the
		// launcher could execute it.
		if strings.TrimSpace(m.Entrypoint) != "" {
			return fmt.Errorf("a %s package must not name an entrypoint", ComponentClient)
		}
	case "":
		return errors.New("manifest has no component")
	default:
		return fmt.Errorf("unknown component %q (expected %q or %q)",
			m.Component, ComponentLauncher, ComponentClient)
	}
	if strings.TrimSpace(m.Channel) == "" {
		return errors.New("manifest has no channel")
	}
	if strings.TrimSpace(m.Version) == "" {
		return errors.New("manifest has no version")
	}
	if m.ReleasedAt.IsZero() {
		return errors.New("manifest has no release date")
	}
	return m.Package.ValidateWithPolicy(policy)
}

func (m *Manifest) validateSignature() error {
	sig := strings.TrimSpace(m.Signature)
	if sig == "" {
		return ErrSignatureMissing
	}
	raw, err := base64.StdEncoding.DecodeString(sig)
	if err != nil {
		return fmt.Errorf("manifest signature is not valid base64: %w", err)
	}
	if len(raw) != 64 {
		return fmt.Errorf("manifest signature must be 64 bytes, got %d", len(raw))
	}
	return nil
}

// Validate enforces the invariants of a package description, https only.
func (p Package) Validate() error {
	return p.ValidateWithPolicy(Policy{})
}

// ValidateWithPolicy enforces the invariants of a package description against a
// transport policy.
func (p Package) ValidateWithPolicy(policy Policy) error {
	u, err := url.Parse(strings.TrimSpace(p.URL))
	if err != nil {
		return fmt.Errorf("package url is invalid: %w", err)
	}
	switch {
	case policy.AllowAnyHTTP:
	case strings.EqualFold(u.Scheme, "https"):
	case strings.EqualFold(u.Scheme, "http"):
		if !policy.AllowsHTTP(u.Host) {
			return fmt.Errorf("package url must use https, got %q on %q, "+
				"which is not this build's distribution host", u.Scheme, u.Host)
		}
	default:
		return fmt.Errorf("package url must use https, got %q", u.Scheme)
	}
	if u.Host == "" {
		return errors.New("package url has no host")
	}
	if u.User != nil {
		return errors.New("package url must not embed credentials")
	}
	if p.Size <= 0 {
		return errors.New("package size must be positive")
	}
	sum := strings.ToLower(strings.TrimSpace(p.SHA256))
	if len(sum) != 64 {
		return fmt.Errorf("package sha256 must be 64 hex characters, got %d", len(sum))
	}
	if _, err := hex.DecodeString(sum); err != nil {
		return fmt.Errorf("package sha256 is not hex: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(p.Format)) {
	case "", "zip", "jar":
	default:
		return fmt.Errorf("unsupported package format %q (expected zip or jar)", p.Format)
	}
	return nil
}

// ArchiveFormat returns the normalised package format, defaulting to zip for a
// manifest written before the field existed.
//
//	zip  a packed tree — the launcher, or the client package of an older release
//	jar  the mod jar itself, published as it is
func (p Package) ArchiveFormat() string {
	f := strings.ToLower(strings.TrimSpace(p.Format))
	if f == "" {
		return "zip"
	}
	return f
}

// NormalizedSHA256 is the lowercase hex digest to compare against.
func (p Package) NormalizedSHA256() string {
	return strings.ToLower(strings.TrimSpace(p.SHA256))
}

// validateEntrypoint keeps the launcher path a plain file name inside the
// install folder. Anything with a separator would let a manifest write outside
// the install directory even before the archive is opened, and a device name
// would make the shortcut point at the console instead of a file.
func validateEntrypoint(name string) error {
	n := strings.TrimSpace(name)
	if n == "" {
		return errors.New("the launcher manifest has no entrypoint")
	}
	if n != path.Base(n) || strings.ContainsAny(n, `/\:`) {
		return fmt.Errorf("entrypoint %q must be a plain file name", name)
	}
	if n == "." || n == ".." {
		return fmt.Errorf("entrypoint %q is not a file name", name)
	}
	if len(n) > 128 {
		return fmt.Errorf("entrypoint is %d characters long, the limit is 128", len(n))
	}
	if strings.HasSuffix(n, ".") || strings.HasSuffix(n, " ") {
		return fmt.Errorf("entrypoint %q ends with a dot or a space", name)
	}
	if strings.ContainsFunc(n, func(r rune) bool { return r < 0x20 }) {
		return fmt.Errorf("entrypoint %q contains a control character", name)
	}
	if paths.IsReservedName(n) {
		return fmt.Errorf("entrypoint %q is a reserved device name", name)
	}
	if !strings.HasSuffix(strings.ToLower(n), ".exe") {
		return fmt.Errorf("entrypoint %q must be an .exe", name)
	}
	return nil
}
