// Package installer orchestrates a complete Nebula Client installation.
//
// It is deliberately free of any UI dependency: the Wails layer in the
// repository root only translates these calls into events. Everything that
// touches the network or the disk happens here, behind a context, so the
// frontend can cancel at any point.
package installer

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nebula-client/installer/internal/archive"
	"github.com/nebula-client/installer/internal/config"
	"github.com/nebula-client/installer/internal/cryptogcm"
	"github.com/nebula-client/installer/internal/download"
	"github.com/nebula-client/installer/internal/keys"
	"github.com/nebula-client/installer/internal/manifest"
	"github.com/nebula-client/installer/internal/netroute"
	"github.com/nebula-client/installer/internal/paths"
	"github.com/nebula-client/installer/internal/pearch"
	"github.com/nebula-client/installer/internal/platform"
	"github.com/nebula-client/installer/internal/shortcut"
	"github.com/nebula-client/installer/internal/uninstall"
	"github.com/nebula-client/installer/internal/verify"
	"github.com/nebula-client/installer/internal/version"
)

// Stage identifies the phase a progress event belongs to.
type Stage string

// Installation stages, in order.
const (
	StagePrepare  Stage = "prepare"
	StageManifest Stage = "manifest"
	StageDownload Stage = "download"
	StageVerify   Stage = "verify"
	StageDecrypt  Stage = "decrypt"
	StageExtract  Stage = "extract"
	StageCommit   Stage = "commit"
	StageShortcut Stage = "shortcut"
	StageCleanup  Stage = "cleanup"
	StageDone     Stage = "done"
)

// Progress is a single progress snapshot for the UI.
type Progress struct {
	Stage      Stage   `json:"stage"`
	Percent    float64 `json:"percent"`
	Message    string  `json:"message"`
	Detail     string  `json:"detail"`
	BytesDone  int64   `json:"bytesDone"`
	BytesTotal int64   `json:"bytesTotal"`
	SpeedBps   float64 `json:"speedBps"`
	ETA        int     `json:"eta"`
}

// Options configures a run. Every field has a sane default except TargetDir.
type Options struct {
	// TargetDir is the install folder. Empty means the default location.
	TargetDir string
	// ManifestURL overrides the packaged manifest location.
	ManifestURL string
	// SkipShortcut disables desktop shortcut creation.
	SkipShortcut bool
	// ShortcutName is the .lnk name without extension.
	ShortcutName string
	// Progress receives throttled progress snapshots. It must not block.
	Progress func(Progress)
	// PublicKey overrides the embedded keyring. Tests use this; production
	// must leave it nil.
	PublicKey ed25519.PublicKey
	// SkipSignature disables signature verification. Only honoured when the
	// binary was built in DevMode or AllowInsecure is set.
	SkipSignature bool
	// AllowInsecure permits plain http downloads (tests, local mirrors).
	AllowInsecure bool
	// AllowHTTPHosts lists the "host:port" values for which plain http is
	// accepted while AllowInsecure is false. Empty means config.PlainHTTPHosts(),
	// the host of the manifest URL this build was given; anything else in a
	// manifest is refused.
	AllowHTTPHosts []string
	// HTTPClient is shared by the manifest request and the download.
	HTTPClient *http.Client
	// PackageKey resolves the AES-256-GCM key for an encrypted package.
	PackageKey func(keyID string) ([]byte, error)
	// ShortcutFn creates the desktop shortcut. Defaults to the platform
	// implementation.
	ShortcutFn func(spec shortcut.Spec) (string, error)
	// Now is the clock, injected for tests.
	Now func() time.Time
	// StartMenuFn creates the Start menu shortcut. Defaults to the platform
	// implementation.
	StartMenuFn func(spec shortcut.Spec) (string, error)
	// Repair treats the run as a repair of an existing installation: the folder
	// must already hold something that belongs to Nebula.
	Repair bool
	// KeepTemp leaves the staging directory behind for debugging.
	KeepTemp bool
}

// Result describes a successful installation.
type Result struct {
	Version       string   `json:"version"`
	Channel       string   `json:"channel"`
	InstallDir    string   `json:"installDir"`
	Entrypoint    string   `json:"entrypoint"`
	SHA256        string   `json:"sha256"`
	ShortcutPath  string   `json:"shortcutPath"`
	StartMenuPath string   `json:"startMenuPath"`
	Files         int      `json:"files"`
	Bytes         int64    `json:"bytes"`
	Downloaded    int64    `json:"downloaded"`
	DurationMS    int64    `json:"durationMs"`
	Repaired      bool     `json:"repaired"`
	Warnings      []string `json:"warnings"`
}

// Run performs a full installation. It returns only when the installation has
// completed, failed or been cancelled.
func Run(ctx context.Context, opt Options) (*Result, error) {
	started := time.Now()
	opt.applyDefaults()

	// --- resolve and prepare the target -------------------------------------
	raw := strings.TrimSpace(opt.TargetDir)
	if raw == "" {
		raw = paths.DefaultInstallDir()
	}
	target, err := paths.NormalizeUserPath(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTarget, err)
	}
	if isVolumeRoot(target) {
		return nil, fmt.Errorf("%w: choose a folder inside a drive, not the drive root", ErrTarget)
	}
	opt.Progress(Progress{Stage: StagePrepare, Percent: 0, Message: stageLabel(StagePrepare)})
	if err := paths.EnsureDir(target); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrTarget, target, err)
	}
	// A staging folder left by an interrupted run must not be mistaken for user
	// data by the safety check below, and must never be reused.
	staging := filepath.Join(target, config.StagingDir)
	if err := os.RemoveAll(staging); err != nil {
		return nil, fmt.Errorf("%w: cannot reset %s: %v", ErrDisk, staging, err)
	}
	// Whatever happens from here on, never leave a half-written staging folder
	// inside the user's install directory.
	defer func() { _ = os.RemoveAll(staging) }()

	// --- signed manifest ----------------------------------------------------
	opt.Progress(Progress{Stage: StageManifest, Percent: 1, Message: stageLabel(StageManifest)})
	m, err := fetchManifest(ctx, &opt)
	if err != nil {
		return nil, err
	}
	if m.RequiredInstaller != "" && !version.AtLeast(config.InstallerVersion, m.RequiredInstaller) {
		return nil, fmt.Errorf("%w: release %s needs installer %s or newer, this is %s",
			ErrManifest, m.Version, m.RequiredInstaller, config.InstallerVersion)
	}

	entry := strings.TrimSpace(m.Entrypoint)
	if entry == "" {
		entry = config.DefaultEntrypoint
	}
	// Committing overwrites same-named files, so refuse a folder that already
	// holds somebody else's data instead of quietly merging into it.
	if err := checkTargetSafety(target, entry); err != nil {
		return nil, err
	}

	// A repair is the same run as an install with one precondition: the folder
	// must already hold something that belongs to Nebula, so "repair" can never
	// quietly become "install into somebody else's folder".
	if opt.Repair {
		health, healthErr := Inspect(target)
		if healthErr != nil {
			return nil, healthErr
		}
		if !health.Exists || (health.Installed == nil && !health.EntrypointPresent) {
			return nil, fmt.Errorf("%w: there is nothing to repair in %s", ErrTarget, target)
		}
	}

	// The package is downloaded into the temp folder and then unpacked into the
	// install folder, so both volumes need room for it. Finding out here costs
	// one call; finding out at 99 % costs the whole download.
	if err := ensureFreeSpace(target, m.Package.Size); err != nil {
		return nil, err
	}

	// --- stage weighting ----------------------------------------------------
	stages := []stageRange{
		{StageDownload, 60},
		{StageVerify, 5},
	}
	if m.Package.Encrypted {
		stages = append(stages, stageRange{StageDecrypt, 8})
	}
	stages = append(stages,
		stageRange{StageExtract, 20},
		stageRange{StageCommit, 3},
	)
	if !opt.SkipShortcut {
		stages = append(stages, stageRange{StageShortcut, 2})
	}
	stages = append(stages, stageRange{StageCleanup, 2})
	tr := newTracker(stages, 2, 98, opt.Progress)

	// --- temporary workspace ------------------------------------------------
	tmpDir, err := os.MkdirTemp("", config.TempPrefix)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot create a temporary folder: %v", ErrDisk, err)
	}
	removed := false
	defer func() {
		if !removed && !opt.KeepTemp {
			_ = os.RemoveAll(tmpDir)
		}
	}()

	var warnings []string

	// --- download -----------------------------------------------------------
	// The downloaded file is the ciphertext of an encrypted release, while the
	// decrypted archive is written as "package.zip". They must never share a
	// path: opening the output would truncate the input before it is read.
	packagePath := filepath.Join(tmpDir, "download."+m.Package.ArchiveFormat())
	dlCtx, cancelDownload := context.WithTimeout(ctx, config.DownloadTimeout)
	defer cancelDownload()

	tr.stage(StageDownload)
	var dlFraction float64
	dl, err := download.Fetch(dlCtx, m.Package.URL, packagePath, download.Options{
		Client:           opt.HTTPClient,
		AllowInsecure:    opt.AllowInsecure,
		AllowHTTPHosts:   opt.AllowHTTPHosts,
		Retries:          config.DownloadRetries,
		RetryDelay:       config.RetryBaseDelay,
		ExpectedSize:     m.Package.Size,
		UserAgent:        config.UserAgent(),
		ProgressInterval: config.ProgressInterval,
		Progress: func(p download.Progress) {
			// A retried attempt reports from zero again, so keep the fraction
			// monotonic: the bar must never jump backwards.
			fraction := p.Percent / 100
			if fraction < dlFraction {
				fraction = dlFraction
			}
			dlFraction = fraction
			tr.sub(StageDownload, fraction, "", p.BytesDone, p.BytesTotal, p.SpeedBps, p.ETASeconds)
		},
	})
	if err != nil {
		if errors.Is(err, download.ErrSizeMismatch) {
			// The host offers a different length than the signed manifest: that
			// is an integrity problem, not a network hiccup.
			return nil, fmt.Errorf("%w: %w", ErrIntegrity, err)
		}
		return nil, fmt.Errorf("%w: %w", ErrNetwork, err)
	}
	if dl.Size != m.Package.Size {
		return nil, fmt.Errorf("%w: downloaded %d bytes, manifest announced %d", ErrIntegrity, dl.Size, m.Package.Size)
	}
	tr.sub(StageDownload, 1, "", dl.Size, m.Package.Size, 0, 0)

	// --- SHA-256 over the bytes that are actually on disk -------------------
	tr.stage(StageVerify)
	sum, err := verify.SHA256File(packagePath)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot hash the package: %v", ErrDisk, err)
	}
	if !verify.EqualHex(sum, m.Package.NormalizedSHA256()) {
		return nil, fmt.Errorf("%w: expected %s, got %s", ErrIntegrity, m.Package.NormalizedSHA256(), sum)
	}
	tr.sub(StageVerify, 1, "", dl.Size, dl.Size, 0, 0)

	// --- optional AES-256-GCM decryption ------------------------------------
	if m.Package.Encrypted {
		tr.stage(StageDecrypt)
		key, keyErr := opt.PackageKey(m.Package.KeyID)
		if keyErr != nil {
			return nil, fmt.Errorf("%w: %v", ErrDecrypt, keyErr)
		}
		plain := filepath.Join(tmpDir, "package.zip")
		containerKeyID, decErr := decryptFile(key, packagePath, plain)
		if decErr != nil {
			return nil, fmt.Errorf("%w: %v", ErrDecrypt, decErr)
		}
		if want := strings.TrimSpace(m.Package.KeyID); want != "" && containerKeyID != "" && containerKeyID != want {
			return nil, fmt.Errorf("%w: the container was sealed with key %q but the manifest names %q",
				ErrDecrypt, containerKeyID, want)
		}
		packagePath = plain
		tr.sub(StageDecrypt, 1, "", 0, 0, 0, 0)
	}

	// --- extract into the staging folder on the same volume ------------------
	tr.stage(StageExtract)
	summary, err := archive.ExtractZip(ctx, packagePath, staging, archive.DefaultLimits(), func(p archive.Progress) {
		frac := 0.0
		if p.Entries > 0 {
			frac = float64(p.Done) / float64(p.Entries)
		}
		tr.sub(StageExtract, frac, p.Current, p.Bytes, m.Package.Size, 0, 0)
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrPackage, err)
	}

	if _, statErr := os.Stat(filepath.Join(staging, entry)); statErr != nil {
		return nil, fmt.Errorf("%w: the package does not contain %s", ErrPackage, entry)
	}

	// A signed package is not necessarily a runnable one. Read the launcher's
	// PE machine field before anything is copied into the install folder: a
	// 32-bit launcher cannot drive the Wails-based product, and an ARM64 one
	// cannot start on this x64 build. Refusing here leaves the machine clean.
	launcher := filepath.Join(staging, entry)
	machine, machineErr := pearch.Machine(launcher)
	if machineErr != nil {
		return nil, fmt.Errorf("%w: the launcher's PE header could not be read: %v",
			ErrArchitecture, machineErr)
	}
	if machine != pearch.MachineAMD64 {
		return nil, fmt.Errorf("%w: the package holds a %s launcher, but Nebula runs on %s",
			ErrArchitecture, pearch.Name(machine), platform.SupportedSummary())
	}

	// --- commit -------------------------------------------------------------
	tr.stage(StageCommit)
	if err := commitTree(staging, target); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDisk, err)
	}
	if err := os.RemoveAll(staging); err != nil {
		warnings = append(warnings, "leftover staging folder: "+err.Error())
	}

	marker := Marker{
		Product:          config.ProductName,
		Version:          m.Version,
		Channel:          m.Channel,
		SHA256:           m.Package.NormalizedSHA256(),
		Entrypoint:       entry,
		InstalledAt:      opt.Now().UTC(),
		InstallerVersion: config.InstallerVersion,
		ManifestURL:      opt.ManifestURL,
		Files:            summary.Files,
		Bytes:            summary.Bytes,
	}
	// The record is what marks the folder as ours. Without it the next run sees
	// a foreign folder, so writing it is part of the installation, not a nicety.
	if err := WriteMarker(target, marker); err != nil {
		return nil, fmt.Errorf("%w: files were installed but the installation record could not be written: %v", ErrDisk, err)
	}
	// Apps & features is how software is removed on Windows, so the
	// installation is recorded there. A refusal — no PowerShell, a policy —
	// is a warning, not a failed installation.
	if regErr := registerUninstallEntry(target, entry, m.Version, summary.Bytes); regErr != nil {
		if !errors.Is(regErr, uninstall.ErrUnsupported) {
			warnings = append(warnings, "the Apps & features entry was not written: "+regErr.Error())
		}
	}
	// Remembering the folder is what lets smart detection find a custom
	// location on the next run instead of installing a second copy.
	if rememberErr := paths.RememberInstallDir(target); rememberErr != nil {
		warnings = append(warnings, "the install folder was not remembered: "+rememberErr.Error())
	}
	tr.sub(StageCommit, 1, "", 0, 0, 0, 0)

	// --- shortcuts ----------------------------------------------------------
	shortcutPath := ""
	startMenuPath := ""
	if !opt.SkipShortcut {
		tr.stage(StageShortcut)
		exe := filepath.Join(target, entry)
		// The same shortcut goes in two places: the desktop, where a player
		// looks for it, and the Start menu, where Windows users look for a
		// program they installed.
		base := shortcut.Spec{
			Name:        opt.ShortcutName,
			TargetPath:  exe,
			WorkingDir:  target,
			IconPath:    exe,
			Description: config.ProductName,
		}
		desktop := base
		desktop.Kind = shortcut.Desktop
		if path, scErr := opt.ShortcutFn(desktop); scErr != nil {
			// A shortcut is convenience, not correctness: never fail an
			// installation because of it.
			warnings = append(warnings, "desktop shortcut was not created: "+scErr.Error())
		} else {
			shortcutPath = path
		}
		menu := base
		menu.Kind = shortcut.StartMenu
		if path, scErr := opt.StartMenuFn(menu); scErr != nil {
			// A platform without .lnk files is not a problem with the
			// installation, so it is not reported as one.
			if !errors.Is(scErr, shortcut.ErrUnsupported) {
				warnings = append(warnings, "Start menu shortcut was not created: "+scErr.Error())
			}
		} else {
			startMenuPath = path
		}
		tr.sub(StageShortcut, 1, "", 0, 0, 0, 0)
	}

	// --- cleanup ------------------------------------------------------------
	tr.stage(StageCleanup)
	if !opt.KeepTemp {
		if err := os.RemoveAll(tmpDir); err != nil {
			warnings = append(warnings, "temporary files were not removed: "+err.Error())
		} else {
			removed = true
		}
	}
	tr.sub(StageCleanup, 1, "", 0, 0, 0, 0)

	opt.Progress(Progress{Stage: StageDone, Percent: 100, Message: stageLabel(StageDone)})

	return &Result{
		Version:       m.Version,
		Channel:       m.Channel,
		InstallDir:    target,
		Entrypoint:    entry,
		SHA256:        m.Package.NormalizedSHA256(),
		ShortcutPath:  shortcutPath,
		StartMenuPath: startMenuPath,
		Files:         summary.Files,
		Bytes:         summary.Bytes,
		Downloaded:    dl.Size,
		DurationMS:    time.Since(started).Milliseconds(),
		Repaired:      opt.Repair,
		Warnings:      warnings,
	}, nil
}

func (o *Options) applyDefaults() {
	if o.Progress == nil {
		o.Progress = func(Progress) {}
	}
	if strings.TrimSpace(o.ManifestURL) == "" {
		o.ManifestURL = config.ManifestURL
	}
	// The URL is baked in from a repository variable, so it can carry a
	// zero-width character that is invisible everywhere and would turn every
	// request into a 404. Clean the characters that cannot be part of a URL and
	// keep the rest exactly as given.
	o.ManifestURL, _ = config.CleanURL(o.ManifestURL)
	if strings.TrimSpace(o.ShortcutName) == "" {
		o.ShortcutName = config.ShortcutName
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.ShortcutFn == nil {
		o.ShortcutFn = shortcut.Create
	}
	if o.StartMenuFn == nil {
		o.StartMenuFn = shortcut.Create
	}
	if o.PackageKey == nil {
		o.PackageKey = DefaultPackageKey
	}
	if o.AllowHTTPHosts == nil {
		o.AllowHTTPHosts = config.PlainHTTPHosts()
	}
	if o.HTTPClient == nil {
		// The proxy is the one the browser uses: the environment first, then
		// the Windows system proxy, which Go does not read by itself. A GUI
		// installer started from Explorer has no HTTPS_PROXY, so without this
		// it dialled the origin directly while the browser went through the
		// proxy — and the origin refused the direct connection.
		o.HTTPClient = &http.Client{Transport: netroute.Transport()}
	}
}

// fetchManifest downloads, parses and authenticates the release manifest.
func fetchManifest(ctx context.Context, opt *Options) (*manifest.Manifest, error) {
	reqCtx, cancel := context.WithTimeout(ctx, config.ManifestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, opt.ManifestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrManifest, err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", config.UserAgent())
	req.Header.Set("Cache-Control", "no-cache")

	resp, err := opt.HTTPClient.Do(req)
	if err != nil {
		// The bare dial error names an address and nothing else. The route
		// report says which proxy was used, which addresses the name
		// resolved to, and whether each one accepted a connection, so a proxy
		// that was not used or a stale record is visible in the log.
		return nil, fmt.Errorf("%w: cannot reach the release server: %w\n%s",
			ErrNetwork, err, netroute.Explain(context.Background(), opt.ManifestURL, err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: release server answered HTTP %d", ErrNetwork, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, config.MaxManifestBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read the manifest: %w", ErrNetwork, err)
	}

	m, err := manifest.ParseWithPolicy(body, manifest.Policy{
		AllowHTTPHosts: opt.AllowHTTPHosts,
		// AllowInsecure already permits any plain http download for tests and
		// local mirrors, so the manifest's scheme check follows it. A release
		// build never sets it.
		AllowAnyHTTP: opt.AllowInsecure,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrManifest, err)
	}
	if strings.TrimSpace(m.Channel) != config.Channel {
		return nil, fmt.Errorf("%w: manifest channel %q, this installer tracks %q",
			ErrManifest, m.Channel, config.Channel)
	}
	// This installer installs the launcher and nothing else. A manifest for
	// another component is refused here, before anything is downloaded, so a
	// client package can never be treated as an application.
	if got := m.NormalizedComponent(); got != config.Component {
		return nil, fmt.Errorf("%w: the published manifest describes a %q package; "+
			"this installer installs the %q", ErrManifest, got, config.Component)
	}
	if err := verifyManifest(m, opt); err != nil {
		return nil, err
	}
	return m, nil
}

// verifyManifest checks the Ed25519 signature over the canonical payload.
func verifyManifest(m *manifest.Manifest, opt *Options) error {
	if opt.SkipSignature {
		if !config.DevMode && !opt.AllowInsecure {
			return fmt.Errorf("%w: signature verification cannot be disabled in a release build", ErrSignature)
		}
		return nil
	}
	payload, err := m.SigningPayload()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSignature, err)
	}
	pub := opt.PublicKey
	if pub == nil {
		pub, err = keys.Resolve(m.KeyID)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrSignature, err)
		}
	}
	if err := verify.Ed25519(pub, payload, m.Signature); err != nil {
		return fmt.Errorf("%w: %v", ErrSignature, err)
	}
	return nil
}

// decryptFile opens an AES-256-GCM container onto disk and reports the key id
// recorded inside it, so the caller can cross-check it against the manifest.
func decryptFile(key []byte, src, dst string) (string, error) {
	if filepath.Clean(src) == filepath.Clean(dst) {
		return "", errors.New("decrypt: the output would overwrite the input")
	}
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	keyID, err := cryptogcm.Decrypt(key, in, out)
	if err != nil {
		_ = out.Close()
		return keyID, err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return keyID, err
	}
	return keyID, out.Close()
}

// checkTargetSafety refuses to install into a folder that already holds data we
// did not put there.
//
// The commit step overwrites same-named files, so merging a package into an
// unrelated folder — the desktop, Program Files, another game — can destroy user
// data. A Nebula installation is always recognisable: it has a record, or the
// launcher from an earlier install whose record was lost.
func checkTargetSafety(dir, entrypoint string) error {
	marker, err := ReadMarker(dir)
	if err != nil {
		// A corrupt record still proves a previous installation existed, so let
		// the repair through rather than locking the user out of their folder.
		return nil
	}
	if marker != nil {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrTarget, err)
	}
	for _, e := range entries {
		switch e.Name() {
		case config.MarkerDir, config.StagingDir:
			continue
		}
		if strings.EqualFold(e.Name(), entrypoint) {
			return nil
		}
		return fmt.Errorf("%w: %s already contains files that Nebula did not install; "+
			"choose an empty folder or the existing Nebula installation", ErrTarget, dir)
	}
	return nil
}

// commitTree moves the staged package into the install folder, overwriting the
// previous installation. Renames keep it cheap; a copy is only used when a
// rename is refused, which on Windows usually means a file is still open.
func commitTree(staging, target string) error {
	entries, err := os.ReadDir(staging)
	if err != nil {
		return err
	}
	for _, e := range entries {
		switch e.Name() {
		case config.MarkerDir, config.StagingDir:
			continue
		}
		src := filepath.Join(staging, e.Name())
		dst := filepath.Join(target, e.Name())
		if e.IsDir() {
			if err := moveDir(src, dst); err != nil {
				return err
			}
			continue
		}
		if err := moveFile(src, dst); err != nil {
			return err
		}
	}
	return nil
}

func moveDir(src, dst string) error {
	// Staging shares the target volume. Move new subtrees in one operation;
	// existing folders still need the merge below to retain user files.
	if _, err := os.Lstat(dst); errors.Is(err, os.ErrNotExist) {
		if err := os.Rename(src, dst); err == nil {
			return nil
		}
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		s := filepath.Join(src, e.Name())
		d := filepath.Join(dst, e.Name())
		if e.IsDir() {
			if err := moveDir(s, d); err != nil {
				return err
			}
			continue
		}
		if err := moveFile(s, d); err != nil {
			return err
		}
	}
	return os.Remove(src)
}

func moveFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := os.Remove(dst); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(src, dst); err != nil {
		if copyErr := copyFile(src, dst); copyErr != nil {
			return fmt.Errorf("install %s: %v (copy fallback: %v)", dst, err, copyErr)
		}
		return os.Remove(src)
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, st.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// isVolumeRoot rejects "C:\" and friends.
func isVolumeRoot(p string) bool {
	vol := filepath.VolumeName(p)
	if vol == "" {
		return false
	}
	return filepath.Clean(p) == filepath.Clean(vol+string(os.PathSeparator))
}

// ensureFreeSpace refuses a download that cannot fit, before the user waits for
// it. A volume that cannot be measured — a network share, a virtual drive — is
// skipped rather than blocking an installation that would work.
func ensureFreeSpace(target string, packageSize int64) error {
	if packageSize <= 0 {
		return nil
	}
	need := uint64(packageSize) + uint64(config.FreeSpaceMargin)
	for _, dir := range []string{target, paths.TempDir()} {
		free, _, err := paths.FreeSpace(dir)
		if err != nil {
			continue
		}
		if free < need {
			return fmt.Errorf("%w: %s has %s free, the installation needs about %s",
				ErrDisk, dir, humanBytes(free), humanBytes(need))
		}
	}
	return nil
}

// humanBytes renders a byte count the way the sentence around it reads.
func humanBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for n/div >= unit && exp < 3 {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGT"[exp])
}

// registerUninstallEntry writes the record Windows shows in Apps & features.
// The command points back at this executable, which handles the uninstall flag
// itself, so no second binary has to ship.
func registerUninstallEntry(target, entry, version string, size int64) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return uninstall.Register(uninstall.Info{
		Key:             config.UninstallKey,
		DisplayName:     config.ProductName + " Client",
		DisplayVersion:  version,
		Publisher:       config.Publisher,
		InstallLocation: target,
		DisplayIcon:     filepath.Join(target, entry),
		UninstallString: `"` + exe + `" ` + config.UninstallFlag + ` --dir="` + target + `"`,
		EstimatedKB:     size / 1024,
		NoModify:        true,
		NoRepair:        true,
	})
}

// Release is the public description of the published build, returned by Check.
type Release struct {
	Version           string    `json:"version"`
	Channel           string    `json:"channel"`
	Notes             string    `json:"notes"`
	ReleasedAt        time.Time `json:"releasedAt"`
	Size              int64     `json:"size"`
	Encrypted         bool      `json:"encrypted"`
	RequiredInstaller string    `json:"requiredInstaller"`
}

// Check fetches and authenticates the manifest without installing anything, so
// the UI can show which version is currently published. It performs exactly the
// same signature check an installation would, which makes it a cheap way to
// detect a broken release before the user presses Install.
func Check(ctx context.Context, opt Options) (*Release, error) {
	opt.applyDefaults()
	m, err := fetchManifest(ctx, &opt)
	if err != nil {
		return nil, err
	}
	return &Release{
		Version:           m.Version,
		Channel:           m.Channel,
		Notes:             m.Notes,
		ReleasedAt:        m.ReleasedAt,
		Size:              m.Package.Size,
		Encrypted:         m.Package.Encrypted,
		RequiredInstaller: m.RequiredInstaller,
	}, nil
}
