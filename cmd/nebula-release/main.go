// Command nebula-release packs, signs and verifies Nebula Client releases.
//
// It exists so the release pipeline never has to hand-roll packaging or
// cryptography in YAML, and so the exact bytes that are signed can be produced
// and checked locally by anyone with the repository.
//
// Commands:
//
//	nebula-release keygen        -out keys -key-id nebula-release-1
//	nebula-release filemanifest  -src payload -client 1.0.0 -require Nebula.exe
//	nebula-release pack          -src payload -version 1.0.0 -out dist
//	nebula-release manifest      -package dist/payload.zip -version 1.0.0 -url https://... -key-env NEBULA_SIGNING_KEY
//	nebula-release build         -src payload -version 1.0.0 -base-url https://... -key-env NEBULA_SIGNING_KEY
//	nebula-release verify        -manifest dist/manifest.json -package dist/payload.zip -pubkey keys/nebula-release-1.pub
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nebula-client/installer/internal/archive"
	"github.com/nebula-client/installer/internal/config"
	"github.com/nebula-client/installer/internal/filemanifest"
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
	case "filemanifest":
		err = cmdFileManifest(os.Args[2:])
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
	fmt.Fprint(os.Stderr, `nebula-release — Nebula Client release tool

  keygen        create an Ed25519 signing key pair
  filemanifest  write nebula-files.json over an assembled payload
  pack          build the reproducible release archive
  manifest      sign a manifest for an existing archive
  build         pack + manifest in one step
  verify        verify a manifest and its archive

Run "nebula-release <command> -h" for the flags of a command.
`)
}

/* ---------- filemanifest ---------- */

// cmdFileManifest writes the checksum manifest that ships inside the
// installation. It runs after the launcher's and the client's artefacts have been
// assembled into the payload and before the archive is packed, so the document
// describes the tree that is actually installed.
func cmdFileManifest(args []string) error {
	fs := flag.NewFlagSet("filemanifest", flag.ContinueOnError)
	src := fs.String("src", "payload", "payload folder whose files are described")
	out := fs.String("out", "", "output file (default <src>/nebula-files.json)")
	client := fs.String("client", "", "client version recorded in the document")
	channel := fs.String("channel", config.Channel, "release channel recorded in the document")
	excludes := fs.String("exclude", ".git/**,*.log,*.tmp,Thumbs.db,.DS_Store", "comma separated exclude patterns")
	require := fs.String("require", config.DefaultEntrypoint,
		"comma separated paths that must exist, e.g. Nebula.exe,mods/NebulaClient-1.0.0.jar")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*client) == "" {
		return errors.New("filemanifest: -client is required")
	}

	result, err := filemanifest.Write(context.Background(), filemanifest.Options{
		SourceDir: *src,
		Output:    *out,
		Client:    strings.TrimPrefix(*client, "v"),
		Channel:   *channel,
		Excludes:  splitList(*excludes),
		Require:   splitList(*require),
	})
	if err != nil {
		return err
	}
	total := int64(0)
	for _, entry := range result.Files {
		total += entry.Size
	}
	fmt.Printf("filemanifest: %d file(s), %s, client %s, channel %s\n",
		len(result.Files), bytesLabel(total), result.Client, result.Channel)
	return nil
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
  1. Store the private key as the repository secret NEBULA_SIGNING_KEY.
     The file already contains the base64 seed that the secret expects.
  2. Embed the public key in internal/keys/keys.go:

         var Keyring = map[string]string{
             %q: %q,
         }

  3. Keep a backup of the private key somewhere safe. Losing it means every
     already published installer can no longer verify new releases.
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
	channel := fs.String("channel", config.Channel, "release channel")
	entrypoint := fs.String("entrypoint", config.DefaultEntrypoint, "launcher executable inside the package")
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
	out := fs.String("out", "dist/manifest.json", "output file")
	if err := fs.Parse(args); err != nil {
		return err
	}

	info, err := statFile(*pkgPath)
	if err != nil {
		return fmt.Errorf("manifest: -package: %w", err)
	}
	sum, err := verify.SHA256File(*pkgPath)
	if err != nil {
		return err
	}
	if err := requireEntrypoint(*pkgPath, *entrypoint, *prefix); err != nil {
		return err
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
		Channel:           *channel,
		Version:           strings.TrimPrefix(*version, "v"),
		ReleasedAt:        ts,
		Notes:             *notes,
		Entrypoint:        *entrypoint,
		RequiredInstaller: *minInstaller,
		KeyID:             *keyID,
		Package: manifest.Package{
			URL:         *packageURL,
			Size:        info.Size(),
			SHA256:      sum,
			Format:      "zip",
			Compression: "deflate",
			Encrypted:   *encrypted,
			KeyID:       *packageKeyID,
		},
	}
	if err := m.ValidateContent(); err != nil {
		return fmt.Errorf("manifest: %w", err)
	}
	if err := signManifest(m, priv); err != nil {
		return err
	}
	if err := writeManifest(*out, m); err != nil {
		return err
	}
	fmt.Printf("manifest: %s (version %s, package %s, sha256 %s)\n", *out, m.Version, bytesLabel(info.Size()), sum)
	return nil
}

/* ---------- build ---------- */

func cmdBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	src := fs.String("src", "payload", "directory whose contents become the package")
	outDir := fs.String("out", "dist", "output directory")
	version := fs.String("version", "", "release version")
	channel := fs.String("channel", config.Channel, "release channel")
	entrypoint := fs.String("entrypoint", config.DefaultEntrypoint, "launcher executable inside the package")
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
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*version) == "" {
		return errors.New("build: -version is required")
	}
	if strings.TrimSpace(*baseURL) == "" {
		return errors.New("build: -base-url is required")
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

	fileName := fmt.Sprintf("nebula-client-%s.zip", strings.TrimPrefix(*version, "v"))
	output := filepath.Join(*outDir, fileName)
	if err := removeIfExists(output); err != nil {
		return err
	}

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
	if err := requireEntrypoint(zipRes.Path, *entrypoint, *prefix); err != nil {
		return err
	}

	m := &manifest.Manifest{
		Schema:            manifest.SupportedSchema,
		Channel:           *channel,
		Version:           strings.TrimPrefix(*version, "v"),
		ReleasedAt:        released,
		Notes:             *notes,
		Entrypoint:        *entrypoint,
		RequiredInstaller: *minInstaller,
		KeyID:             *keyID,
		Package: manifest.Package{
			URL:         strings.TrimRight(*baseURL, "/") + "/" + fileName,
			Size:        zipRes.Size,
			SHA256:      zipRes.SHA256,
			Format:      "zip",
			Compression: "deflate",
			Encrypted:   *encrypted,
			KeyID:       *packageKeyID,
		},
	}
	if err := m.ValidateContent(); err != nil {
		return fmt.Errorf("build: %w", err)
	}
	if err := signManifest(m, priv); err != nil {
		return err
	}
	manifestPath := filepath.Join(*outDir, "manifest.json")
	if err := writeManifest(manifestPath, m); err != nil {
		return err
	}

	return printJSON(map[string]any{
		"version":   m.Version,
		"channel":   m.Channel,
		"archive":   zipRes.Path,
		"size":      zipRes.Size,
		"sha256":    zipRes.SHA256,
		"files":     zipRes.Files,
		"manifest":  manifestPath,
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
	if err := fs.Parse(args); err != nil {
		return err
	}

	data, err := os.ReadFile(*manifestPath)
	if err != nil {
		return err
	}
	m, err := manifest.Parse(data)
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
