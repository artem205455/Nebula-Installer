// Command nebula-release packs, signs and verifies Nebula releases.
//
// It signs one component at a time. The launcher's release is produced by this
// repository's release workflow; the client's release is produced by the client
// repository's workflow, which uses this same tool so both manifests are signed
// over byte-identical canonical documents.
//
// Commands:
//
//	nebula-release keygen    -out keys -key-id launcher-release-1
//	nebula-release pack      -src payload -version 1.0.0 -out dist
//	nebula-release manifest  -component launcher -package dist/x.zip -version 1.0.0 -url https://...
//	nebula-release build     -component launcher -src payload -version 1.0.0 -base-url https://...
//	nebula-release verify    -manifest dist/launcher-manifest.json -package dist/x.zip -pubkey keys/x.pub
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nebula-client/installer/internal/archive"
	"github.com/nebula-client/installer/internal/config"
	"github.com/nebula-client/installer/internal/keys"
	"github.com/nebula-client/installer/internal/manifest"
	"github.com/nebula-client/installer/internal/pack"
	"github.com/nebula-client/installer/internal/signing"
	"github.com/nebula-client/installer/internal/verify"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "keygen":
		err = cmdKeygen(os.Args[2:])
	case "pack":
		err = cmdPack(os.Args[2:])
	case "manifest":
		err = cmdManifest(os.Args[2:])
	case "build":
		err = cmdBuild(os.Args[2:])
	case "verify":
		err = cmdVerify(os.Args[2:])
	case "help", "-h", "--help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "nebula-release: unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "nebula-release: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `nebula-release — Nebula release tool

  keygen    create an Ed25519 signing key pair
  pack      build the reproducible release archive
  manifest  sign a manifest for an existing archive
  build     pack + manifest in one step
  verify    verify a manifest and its archive

Every manifest names its component (launcher or client); one component's release
can never be published or accepted as the other's.

Run "nebula-release <command> -h" for the flags of a command.
`)
}

// resolveComponent normalises -component and decides the entrypoint rule: a
// launcher package is an application and must name one, a client package is a
// mod jar and must not.
func resolveComponent(component, entrypoint string) (string, string, error) {
	name := strings.ToLower(strings.TrimSpace(component))
	entry := strings.TrimSpace(entrypoint)
	switch name {
	case manifest.ComponentLauncher:
		if entry == "" {
			entry = config.DefaultEntrypoint
		}
	case manifest.ComponentClient:
		if entry != "" {
			return "", "", fmt.Errorf("a %s release must not name an entrypoint", manifest.ComponentClient)
		}
	default:
		return "", "", fmt.Errorf("unknown component %q (expected %q or %q)",
			component, manifest.ComponentLauncher, manifest.ComponentClient)
	}
	return name, entry, nil
}


/* ---------- keygen ---------- */

func cmdKeygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	out := fs.String("out", "keys", "directory to write the key pair into")
	id := fs.String("key-id", keys.DefaultKeyID, "key id used for the file names")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := validKeyID(*id); err != nil {
		return err
	}
	if err := os.MkdirAll(*out, 0o700); err != nil {
		return err
	}
	keyPath := filepath.Join(*out, *id+".key")
	pubPath := filepath.Join(*out, *id+".pub")
	if _, err := os.Stat(keyPath); err == nil {
		return fmt.Errorf("%s already exists — refusing to overwrite a signing key", keyPath)
	}

	seed, pub := signing.NewKeyPair()
	encodedSeed := base64.StdEncoding.EncodeToString(seed)
	if err := os.WriteFile(keyPath, []byte(encodedSeed+"\n"), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(pubPath, []byte(signing.EncodePublicKey(pub)+"\n"), 0o644); err != nil {
		return err
	}

	fmt.Printf(`Wrote %s (private, keep it secret, back it up, never commit it)
Wrote %s

Next steps:
  1. Store the private key as the repository secret that signs this component:
       launcher-release-1 -> LAUNCHER_SIGNING_KEY  (Nebula-Launcher repository)
       client-release-1   -> CLIENT_SIGNING_KEY    (Nebula-Client repository)
     The file already contains the base64 seed that the secret expects.
  2. Embed this public key in the readers of that component:
       launcher-release-1 -> Nebula-Installer/internal/keys/keys.go and
                             Nebula-Launcher/internal/keys/keys.go
       client-release-1   -> Nebula-Launcher/internal/keys/keys.go

         %q: %q,

  3. Keep a backup of the private key somewhere safe. Losing it means every
     installed copy of that component can no longer verify new releases.
`, keyPath, pubPath, *id, signing.EncodePublicKey(pub))
	return nil
}

/* ---------- pack ---------- */

func cmdPack(args []string) error {
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	src := fs.String("src", "payload", "directory whose contents are packed")
	outDir := fs.String("out", "dist", "output directory")
	version := fs.String("version", "", "release version, used for the default file name")
	name := fs.String("name", "", "archive file name")
	prefix := fs.String("prefix", "", "folder inside the archive")
	mtime := fs.String("mtime", "", "RFC3339 timestamp stamped on every entry")
	excludes := fs.String("exclude", ".git/**,*.log,*.tmp", "comma separated exclude patterns")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *version == "" && *name == "" {
		return errors.New("pack: give -version or -name")
	}
	fileName := *name
	if fileName == "" {
		fileName = fmt.Sprintf("nebula-client-%s.zip", strings.TrimPrefix(*version, "v"))
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		return err
	}
	output := filepath.Join(*outDir, fileName)
	if err := removeIfExists(output); err != nil {
		return err
	}
	mod, err := parseTime(*mtime)
	if err != nil {
		return err
	}

	res, err := pack.Zip(context.Background(), pack.Options{
		SourceDir: *src,
		Output:    output,
		Prefix:    *prefix,
		ModTime:   mod,
		Excludes:  splitList(*excludes),
	})
	if err != nil {
		return err
	}
	return printJSON(res)
}

/* ---------- manifest ---------- */

func cmdManifest(args []string) error {
	fs := flag.NewFlagSet("manifest", flag.ContinueOnError)
	version := fs.String("version", "", "release version")
	component := fs.String("component", manifest.ComponentLauncher, "component: launcher or client")
	channel := fs.String("channel", config.Channel, "release channel")
	entrypoint := fs.String("entrypoint", "", "launcher executable inside the package (launcher only)")
	packageURL := fs.String("url", "", "public https URL of the archive")
	pkgPath := fs.String("package", "", "local archive, used for its size and SHA-256")
	keyPath := fs.String("key", "", "Ed25519 private key file")
	keyEnv := fs.String("key-env", "", "environment variable holding the Ed25519 private key")
	keyID := fs.String("key-id", keys.DefaultKeyID, "key id recorded in the manifest")
	notes := fs.String("notes", "", "release notes")
	minInstaller := fs.String("min-installer", "", "minimum installer version")
	releasedAt := fs.String("released-at", "", "RFC3339 release timestamp, defaults to now")
	encrypted := fs.Bool("encrypted", false, "the archive is AES-256-GCM sealed")
	packageKeyID := fs.String("package-key-id", "", "key id of the AES key")
	prefix := fs.String("prefix", "", "folder inside the archive, if it was packed with one")
	out := fs.String("out", "", "output file (default dist/<component>-manifest.json)")
	formatFlag := fs.String("format", "zip",
		"package format: zip (a packed tree) or jar (the mod itself)")
	allowPlainHTTP := fs.Bool("allow-plain-http", false,
		"sign a plain http package URL (the host must be the one -url names)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	componentName, entryName, err := resolveComponent(*component, *entrypoint)
	if err != nil {
		return fmt.Errorf("manifest: %w", err)
	}
	// The format is part of what the signature covers, so it is decided here and
	// not inferred from a file extension by whoever reads the manifest.
	format := strings.ToLower(strings.TrimSpace(*formatFlag))
	switch format {
	case "zip", "jar":
	default:
		return fmt.Errorf("manifest: -format is zip or jar, got %q", *formatFlag)
	}
	if format == "jar" && componentName != manifest.ComponentClient {
		return fmt.Errorf("manifest: a launcher release is a packed application, not a jar")
	}
	compression := "deflate"
	if format == "jar" {
		// A jar is the file itself: there is no packed tree around it to name a
		// compression for, and the launcher installs the bytes as they are.
		compression = ""
	}
	info, err := statFile(*pkgPath)
	if err != nil {
		return fmt.Errorf("manifest: -package: %w", err)
	}
	sum, err := verify.SHA256File(*pkgPath)
	if err != nil {
		return err
	}
	if componentName == manifest.ComponentLauncher {
		if err := requireEntrypoint(*pkgPath, entryName, *prefix); err != nil {
			return err
		}
	}
	ts, err := parseTime(*releasedAt)
	if err != nil {
		return err
	}
	priv, err := loadKey(*keyPath, *keyEnv)
	if err != nil {
		return err
	}

	m := &manifest.Manifest{
		Schema:            manifest.SupportedSchema,
		Component:         componentName,
		Channel:           *channel,
		Version:           strings.TrimPrefix(*version, "v"),
		ReleasedAt:        ts,
		Notes:             *notes,
		Entrypoint:        entryName,
		RequiredInstaller: *minInstaller,
		KeyID:             *keyID,
		Package: manifest.Package{
			URL:         *packageURL,
			Size:        info.Size(),
			SHA256:      sum,
			Format:      format,
			Compression: compression,
			Encrypted:   *encrypted,
			KeyID:       *packageKeyID,
		},
	}
	if err := m.ValidateContentWithPolicy(plainHTTPPolicy(*allowPlainHTTP, *packageURL)); err != nil {
		if strings.Contains(err.Error(), "must use https") {
			return fmt.Errorf("manifest: %w\n"+
				"publishing over plain http needs -allow-plain-http, and the host in -url must be the "+
				"one that flag is used for", err)
		}
		return fmt.Errorf("manifest: %w", err)
	}
	if err := signManifest(m, priv); err != nil {
		return err
	}
	output := strings.TrimSpace(*out)
	if output == "" {
		output = filepath.Join("dist", componentName+"-manifest.json")
	}
	if err := writeManifest(output, m); err != nil {
		return err
	}
	fmt.Printf("manifest: %s (%s %s, package %s, sha256 %s)\n",
		output, m.Component, m.Version, bytesLabel(info.Size()), sum)
	return nil
}

/* ---------- build ---------- */

func cmdBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	src := fs.String("src", "payload", "directory whose contents become the package")
	outDir := fs.String("out", "dist", "output directory")
	version := fs.String("version", "", "release version")
	component := fs.String("component", manifest.ComponentLauncher, "component: launcher or client")
	channel := fs.String("channel", config.Channel, "release channel")
	entrypoint := fs.String("entrypoint", "", "launcher executable inside the package (launcher only)")
	baseURL := fs.String("base-url", "", "public base URL the archive will be served from")
	prefix := fs.String("prefix", "", "folder inside the archive")
	mtime := fs.String("mtime", "", "RFC3339 timestamp stamped on every entry")
	excludes := fs.String("exclude", ".git/**,*.log,*.tmp", "comma separated exclude patterns")
	keyPath := fs.String("key", "", "Ed25519 private key file")
	keyEnv := fs.String("key-env", "", "environment variable holding the Ed25519 private key")
	keyID := fs.String("key-id", keys.DefaultKeyID, "key id recorded in the manifest")
	notes := fs.String("notes", "", "release notes")
	minInstaller := fs.String("min-installer", "", "minimum installer version")
	releasedAt := fs.String("released-at", "", "RFC3339 release timestamp, defaults to now")
	encrypted := fs.Bool("encrypted", false, "seal the archive with AES-256-GCM")
	packageKeyID := fs.String("package-key-id", "", "key id of the AES key")
	allowPlainHTTP := fs.Bool("allow-plain-http", false,
		"publish over plain http: -base-url's host is then the only http host accepted")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*version) == "" {
		return errors.New("build: -version is required")
	}
	if strings.TrimSpace(*baseURL) == "" {
		return errors.New("build: -base-url is required")
	}
	componentName, entryName, err := resolveComponent(*component, *entrypoint)
	if err != nil {
		return fmt.Errorf("build: %w", err)
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		return err
	}
	mod, err := parseTime(*mtime)
	if err != nil {
		return err
	}
	released, err := parseTime(*releasedAt)
	if err != nil {
		return err
	}
	priv, err := loadKey(*keyPath, *keyEnv)
	if err != nil {
		return err
	}

	fileName := fmt.Sprintf("nebula-%s-%s.zip", componentName, strings.TrimPrefix(*version, "v"))
	output := filepath.Join(*outDir, fileName)
	if err := removeIfExists(output); err != nil {
		return err
	}
	packageURL := strings.TrimRight(*baseURL, "/") + "/" + fileName

	zipRes, err := pack.Zip(context.Background(), pack.Options{
		SourceDir: *src,
		Output:    output,
		Prefix:    *prefix,
		ModTime:   mod,
		Excludes:  splitList(*excludes),
	})
	if err != nil {
		return err
	}
	if componentName == manifest.ComponentLauncher {
		if err := requireEntrypoint(zipRes.Path, entryName, *prefix); err != nil {
			return err
		}
	}

	m := &manifest.Manifest{
		Schema:            manifest.SupportedSchema,
		Component:         componentName,
		Channel:           *channel,
		Version:           strings.TrimPrefix(*version, "v"),
		ReleasedAt:        released,
		Notes:             *notes,
		Entrypoint:        entryName,
		RequiredInstaller: *minInstaller,
		KeyID:             *keyID,
		Package: manifest.Package{
			URL:         packageURL,
			Size:        zipRes.Size,
			SHA256:      zipRes.SHA256,
			Format:      "zip",
			Compression: "deflate",
			Encrypted:   *encrypted,
			KeyID:       *packageKeyID,
		},
	}
	if err := m.ValidateContentWithPolicy(plainHTTPPolicy(*allowPlainHTTP, packageURL)); err != nil {
		if strings.Contains(err.Error(), "must use https") {
			return fmt.Errorf("build: %w\n"+
				"publishing over plain http needs -allow-plain-http, and the host in -base-url must be "+
				"the one that flag is used for", err)
		}
		return fmt.Errorf("build: %w", err)
	}
	if err := signManifest(m, priv); err != nil {
		return err
	}
	manifestPath := filepath.Join(*outDir, componentName+"-manifest.json")
	if err := writeManifest(manifestPath, m); err != nil {
		return err
	}

	return printJSON(map[string]any{
		"component":  m.Component,
		"version":    m.Version,
		"channel":    m.Channel,
		"archive":    zipRes.Path,
		"size":       zipRes.Size,
		"sha256":     zipRes.SHA256,
		"files":      zipRes.Files,
		"manifest":   manifestPath,
		"packageURL": m.Package.URL,
	})
}

/* ---------- verify ---------- */

func cmdVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	manifestPath := fs.String("manifest", "dist/manifest.json", "manifest to verify")
	pkgPath := fs.String("package", "", "archive to verify against the manifest")
	pubPath := fs.String("pubkey", "", "public key file")
	pubEnv := fs.String("pubkey-env", "", "environment variable holding the base64 public key")
	allowPlainHTTP := fs.Bool("allow-plain-http", false,
		"accept a plain http package URL (the host the manifest names)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	data, err := os.ReadFile(*manifestPath)
	if err != nil {
		return err
	}
	// The signature covers the URL, so verifying it says nothing about the
	// scheme: accepting plain http here is about reading back what was signed,
	// not about trusting a new host. The host is taken from the document, and
	// only when the operator asks for it.
	policy := manifest.Policy{}
	if *allowPlainHTTP {
		var probe struct {
			Package struct {
				URL string `json:"url"`
			} `json:"package"`
		}
		if err := json.Unmarshal(data, &probe); err != nil {
			return fmt.Errorf("verify: %w", err)
		}
		policy = plainHTTPPolicy(true, probe.Package.URL)
	}
	m, err := manifest.ParseWithPolicy(data, policy)
	if err != nil {
		return err
	}

	encoded := strings.TrimSpace(*pubEnv)
	if encoded != "" {
		encoded = strings.TrimSpace(os.Getenv(encoded))
		if encoded == "" {
			return fmt.Errorf("verify: environment variable %s is empty", *pubEnv)
		}
	} else if strings.TrimSpace(*pubPath) == "" {
		return errors.New("verify: pass -pubkey <file> or -pubkey-env <VARIABLE>")
	} else {
		raw, readErr := os.ReadFile(*pubPath)
		if readErr != nil {
			return fmt.Errorf("verify: cannot read the public key: %w", readErr)
		}
		encoded = string(raw)
	}
	pub, err := signing.ParsePublicKey(encoded)
	if err != nil {
		return err
	}

	payload, err := m.SigningPayload()
	if err != nil {
		return err
	}
	if err := verify.Ed25519(pub, payload, m.Signature); err != nil {
		return fmt.Errorf("verify: signature: %w", err)
	}

	if strings.TrimSpace(*pkgPath) != "" {
		sum, hashErr := verify.SHA256File(*pkgPath)
		if hashErr != nil {
			return hashErr
		}
		if !verify.EqualHex(sum, m.Package.NormalizedSHA256()) {
			return fmt.Errorf("verify: sha256 mismatch: manifest %s, archive %s", m.Package.NormalizedSHA256(), sum)
		}
	}

	fmt.Printf("verified: version %s, channel %s, payload sha256 %s\n", m.Version, m.Channel, verify.SHA256Bytes(payload))
	return nil
}

/* ---------- helpers ---------- */

// plainHTTPPolicy builds the transport policy a manifest is signed or verified
// against.
//
// Signing an http package URL is a deliberate act: it needs -allow-plain-http,
// and even then the only host accepted is the one the URL being signed names.
// Everything else stays https-only, which is what the installer and the launcher
// enforce when they read the result.
func plainHTTPPolicy(allow bool, rawURL string) manifest.Policy {
	if !allow {
		return manifest.Policy{}
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(u.Scheme, "http") || strings.TrimSpace(u.Host) == "" {
		return manifest.Policy{}
	}
	return manifest.Policy{AllowHTTPHosts: []string{u.Host}}
}

// signManifest signs the canonical payload and stores the signature.
func signManifest(m *manifest.Manifest, priv ed25519.PrivateKey) error {
	payload, err := m.SigningPayload()
	if err != nil {
		return fmt.Errorf("manifest: %w", err)
	}
	sig, err := signing.Sign(priv, payload)
	if err != nil {
		return err
	}
	m.Signature = sig
	fmt.Printf("signed payload sha256: %s\n", verify.SHA256Bytes(payload))
	return nil
}

// loadKey resolves the signing key from a file or an environment variable, so
// CI can keep it in a secret and no key ever lives in the repository.
func loadKey(keyPath, keyEnv string) (ed25519.PrivateKey, error) {
	switch {
	case strings.TrimSpace(keyPath) != "":
		return signing.LoadPrivateKeyFile(keyPath)
	case strings.TrimSpace(keyEnv) != "":
		value := os.Getenv(keyEnv)
		if strings.TrimSpace(value) == "" {
			return nil, fmt.Errorf("environment variable %s is empty", keyEnv)
		}
		return signing.ParsePrivateKey(value)
	default:
		return nil, errors.New("no signing key: pass -key <file> or -key-env <VARIABLE>")
	}
}

func writeManifest(path string, m *manifest.Manifest) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func printJSON(v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(data))
	return nil
}

func parseTime(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Now().UTC().Truncate(time.Second), nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02"} {
		if ts, err := time.Parse(layout, value); err == nil {
			return ts.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("cannot parse %q as a timestamp (want RFC3339)", value)
}

func splitList(value string) []string {
	var out []string
	for _, part := range strings.Split(value, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func removeIfExists(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func statFile(path string) (os.FileInfo, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("no file given")
	}
	return os.Stat(path)
}

func bytesLabel(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB"}
	value := float64(n) / unit
	i := 0
	for value >= unit && i < len(units)-1 {
		value /= unit
		i++
	}
	return fmt.Sprintf("%.1f %s", value, units[i])
}


// validKeyID keeps a key id to characters that are safe in a file name and in a
// manifest, so "-key-id ../../x" can never write outside the output directory.
func validKeyID(id string) error {
	if id == "" {
		return errors.New("keygen: -key-id must not be empty")
	}
	if len(id) > 64 {
		return fmt.Errorf("keygen: -key-id is %d characters long, the limit is 64", len(id))
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-', r == '_':
		default:
			return fmt.Errorf("keygen: -key-id may only contain letters, digits, '-' and '_', got %q", id)
		}
	}
	return nil
}

// requireEntrypoint refuses to publish an archive that does not contain the
// launcher the manifest names. That mismatch would otherwise surface only on a
// user's machine, after the whole download.
func requireEntrypoint(archivePath, entrypoint, prefix string) error {
	name := strings.Trim(strings.TrimSpace(prefix), "/")
	if name != "" {
		name += "/"
	}
	name += entrypoint

	ok, err := archive.Contains(archivePath, name)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("the archive does not contain %q, which the manifest names as the entrypoint", name)
	}
	return nil
}
