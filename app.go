package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"time"

	"github.com/nebula-client/installer/internal/config"
	"github.com/nebula-client/installer/internal/installer"
	"github.com/nebula-client/installer/internal/logx"
	"github.com/nebula-client/installer/internal/paths"
	"github.com/nebula-client/installer/internal/selfupdate"
	"github.com/nebula-client/installer/internal/shell"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// Event names. They are shared with frontend/dist/app.js and must stay in sync
// with the constants there.
const (
	eventProgress  = "install:progress"
	eventDone      = "install:done"
	eventError     = "install:error"
	eventCancelled = "install:cancelled"
	eventState     = "install:state"
)

// State is everything the UI needs to render, in one object, so a reload can
// rebuild the whole screen from a single call.
type State struct {
	InstallerVersion string            `json:"installerVersion"`
	ProductName      string            `json:"productName"`
	Channel          string            `json:"channel"`
	ManifestURL      string            `json:"manifestUrl"`
	TargetDir        string            `json:"targetDir"`
	Installed        *installer.Marker `json:"installed"`
	Busy             bool              `json:"busy"`
	DevMode          bool              `json:"devMode"`
	Platform         string            `json:"platform"`
	LogFile          string            `json:"logFile"`
	CanLaunch        bool              `json:"canLaunch"`
}

// StartOptions is what the UI sends when Install is pressed.
type StartOptions struct {
	TargetDir    string `json:"targetDir"`
	SkipShortcut bool   `json:"skipShortcut"`
	// Repair reinstalls over the existing installation instead of replacing it
	// with a fresh one; the folder must already hold Nebula.
	Repair bool `json:"repair"`
}

// ErrorPayload is emitted when an installation fails.
type ErrorPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// App is the Wails bound object. Every exported method becomes callable from
// JavaScript as window.go.main.App.<Method>.
type App struct {
	ctx    context.Context
	logger *logx.Logger

	mu      sync.Mutex
	state   State
	cancel  context.CancelFunc
	running bool
	// closing is set by shutdown: after it, the runtime may already be gone and
	// emitting an event would be pointless at best.
	closing bool
	// update is the description found by the last update check. Apply uses it
	// instead of a download address handed in from the frontend, so the window
	// can never point the installer at an arbitrary file.
	update *selfupdate.Info
}

// NewApp constructs the application object.
func NewApp() *App {
	return &App{
		logger: logx.Discard(),
		state: State{
			InstallerVersion: config.InstallerVersion,
			ProductName:      config.ProductName,
			Channel:          config.Channel,
			ManifestURL:      config.ManifestURL,
			TargetDir:        paths.DefaultInstallDir(),
			DevMode:          config.DevMode,
			Platform:         goruntime.GOOS + "/" + goruntime.GOARCH,
		},
	}
}

// startup is called by Wails once the runtime is ready.
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx

	if logger, err := logx.New(filepath.Join(paths.LogDir(), "installer.log")); err == nil {
		a.logger = logger
	}
	a.logger.Printf("startup: installer=%s channel=%s platform=%s/%s dev=%t",
		config.InstallerVersion, config.Channel, goruntime.GOOS, goruntime.GOARCH, config.DevMode)

	a.mu.Lock()
	a.state.LogFile = a.logger.Path()
	a.state.ManifestURL = config.ManifestURL
	a.mu.Unlock()

	a.refreshInstalled()

	// A previous run that was killed by a power cut can leave a staging folder
	// behind; sweeping it is cheap and keeps the temp directory clean.
	go func() {
		if err := paths.CleanStaleTemp(config.TempMaxAge); err != nil {
			a.logger.Printf("stale temp sweep: %v", err)
		}
	}()
}

// shutdown is called by Wails before the process exits.
func (a *App) shutdown(context.Context) {
	a.mu.Lock()
	a.closing = true
	cancel := a.cancel
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.logger.Printf("shutdown")
	_ = a.logger.Close()
}

// Bootstrap returns the initial state.
func (a *App) Bootstrap() State {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state
}

// SetTargetDir validates and remembers a folder typed by the user, and reports
// whether something is already installed there.
func (a *App) SetTargetDir(dir string) (State, error) {
	resolved, err := paths.NormalizeUserPath(dir)
	if err != nil {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.state, fmt.Errorf("%w: %v", installer.ErrTarget, err)
	}
	a.mu.Lock()
	a.state.TargetDir = resolved
	a.mu.Unlock()
	a.refreshInstalled()

	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state, nil
}

// CheckTarget validates an install folder before anything is downloaded: the
// path is resolved, the folder is created when missing, write access is proven
// with a probe file, and an existing installation is reported so the UI can say
// "updating" rather than "installing".
func (a *App) CheckTarget(dir string) (*installer.TargetReport, error) {
	report, err := installer.CheckTarget(dir)
	if err != nil {
		a.logger.Printf("target check failed: %v", err)
		return nil, err
	}

	a.mu.Lock()
	a.state.TargetDir = report.Path
	a.mu.Unlock()
	a.refreshInstalled()

	a.logger.Printf("target ok: %s existed=%t writable=%t installed=%t",
		report.Path, report.Existed, report.Writable, report.Installed != nil)
	return report, nil
}

// PickDirectory opens the native folder picker.
func (a *App) PickDirectory() (string, error) {
	a.mu.Lock()
	current := a.state.TargetDir
	a.mu.Unlock()

	dir, err := wruntime.OpenDirectoryDialog(a.ctx, wruntime.OpenDialogOptions{
		Title:                "Select the Nebula Client install folder",
		DefaultDirectory:     current,
		CanCreateDirectories: true,
	})
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(dir) == "" {
		return "", nil
	}
	resolved, err := paths.NormalizeUserPath(dir)
	if err != nil {
		return "", fmt.Errorf("%w: %v", installer.ErrTarget, err)
	}

	a.mu.Lock()
	a.state.TargetDir = resolved
	a.mu.Unlock()
	a.refreshInstalled()
	return resolved, nil
}

// Start begins an installation in the background and returns immediately. All
// further news arrives as events.
func (a *App) Start(opts StartOptions) (State, error) {
	a.mu.Lock()
	if a.running {
		state := a.state
		a.mu.Unlock()
		return state, errors.New("an installation is already running")
	}
	// Claim the slot while the lock is still held: two calls arriving at the
	// same time must not both pass the check above.
	a.running = true
	state := a.state
	a.mu.Unlock()

	raw := strings.TrimSpace(opts.TargetDir)
	if raw == "" {
		raw = paths.DefaultInstallDir()
	}
	target, err := paths.NormalizeUserPath(raw)
	if err != nil {
		a.release()
		return state, fmt.Errorf("%w: %v", installer.ErrTarget, err)
	}

	ctx, cancel := context.WithCancel(a.ctx)

	a.mu.Lock()
	a.cancel = cancel
	a.state.Busy = true
	a.state.TargetDir = target
	state = a.state
	a.mu.Unlock()
	a.emitState(state)

	go a.run(ctx, cancel, installer.Options{
		TargetDir:    target,
		ManifestURL:  config.ManifestURL,
		SkipShortcut: opts.SkipShortcut,
		Repair:       opts.Repair,
		Progress: func(p installer.Progress) {
			a.emit(eventProgress, p)
		},
	})
	return state, nil
}

// release clears the single-flight flag when Start fails before the goroutine
// takes ownership of it.
func (a *App) release() {
	a.mu.Lock()
	a.running = false
	a.cancel = nil
	a.mu.Unlock()
}

// run is the goroutine behind Start.
func (a *App) run(ctx context.Context, cancel context.CancelFunc, opts installer.Options) {
	defer cancel()

	a.logger.Printf("install start: dir=%s manifest=%s skipShortcut=%t",
		opts.TargetDir, opts.ManifestURL, opts.SkipShortcut)
	res, err := installer.Run(ctx, opts)

	a.mu.Lock()
	a.running = false
	a.cancel = nil
	a.state.Busy = false
	a.mu.Unlock()

	if err != nil {
		code := installer.Classify(err)
		if code == installer.CodeCancelled {
			a.logger.Printf("install cancelled by user")
			a.emit(eventCancelled, nil)
		} else {
			a.logger.Printf("install failed: code=%s err=%v", code, err)
			a.emit(eventError, ErrorPayload{
				Code:    code,
				Message: installer.HumanMessage(err),
			})
		}
		a.refreshInstalled()
		return
	}

	a.logger.Printf("install ok: version=%s files=%d bytes=%d download=%d duration=%dms",
		res.Version, res.Files, res.Bytes, res.Downloaded, res.DurationMS)
	for _, w := range res.Warnings {
		a.logger.Printf("install warning: %s", w)
	}
	a.refreshInstalled()
	a.emit(eventDone, res)
}

// Cancel asks the running installation to stop.
func (a *App) Cancel() {
	a.mu.Lock()
	cancel := a.cancel
	running := a.running
	a.mu.Unlock()
	if running && cancel != nil {
		a.logger.Printf("cancel requested")
		cancel()
	}
}

// CheckLatest returns the version that is currently published, after verifying
// the manifest signature.
func (a *App) CheckLatest() (*installer.Release, error) {
	ctx, cancel := context.WithTimeout(a.ctx, config.ManifestTimeout)
	defer cancel()
	rel, err := installer.Check(ctx, installer.Options{ManifestURL: config.ManifestURL})
	if err != nil {
		a.logger.Printf("release check failed: %v", err)
		return nil, err
	}
	a.logger.Printf("release check: latest=%s size=%d", rel.Version, rel.Size)
	return rel, nil
}

// OpenInstallDir reveals the install folder in Explorer.
func (a *App) OpenInstallDir() error {
	a.mu.Lock()
	dir := a.state.TargetDir
	a.mu.Unlock()
	if err := paths.EnsureDir(dir); err != nil {
		return err
	}
	return shell.OpenPath(dir)
}

// OpenLogFolder reveals the folder that holds installer.log.
func (a *App) OpenLogFolder() error {
	dir := paths.LogDir()
	if err := paths.EnsureDir(dir); err != nil {
		return err
	}
	return shell.OpenPath(dir)
}

// LaunchClient starts the installed launcher.
func (a *App) LaunchClient() error {
	a.mu.Lock()
	dir := a.state.TargetDir
	a.mu.Unlock()
	exe, err := installer.InstalledEntrypoint(dir)
	if err != nil {
		return err
	}
	a.logger.Printf("launch: %s", exe)
	return shell.StartDetached(exe, nil, dir)
}

// Minimise hides the window to the taskbar.
func (a *App) Minimise() {
	wruntime.WindowMinimise(a.ctx)
}

// QuitApp closes the installer.
func (a *App) QuitApp() {
	wruntime.Quit(a.ctx)
}

// Version returns the installer version, for the UI footer.
func (a *App) Version() string {
	return config.InstallerVersion
}

// Health inspects the installation in the current target folder without
// changing anything, so the UI can offer a repair instead of a reinstall.
func (a *App) Health() (*installer.Health, error) {
	a.mu.Lock()
	dir := a.state.TargetDir
	a.mu.Unlock()
	return installer.Inspect(dir)
}

// DetectExisting lists the folders Nebula may already be installed in, most
// useful first, so the welcome screen can offer an update instead of a second
// installation somewhere else.
func (a *App) DetectExisting() []installer.Candidate {
	return installer.DetectExisting()
}

// Uninstall removes the installation in the current target folder: shortcuts,
// the Apps & features entry and the files. keepFiles leaves the folder on disk,
// which keeps anything the user put inside it.
func (a *App) Uninstall(keepFiles bool) (*installer.UninstallResult, error) {
	a.mu.Lock()
	dir := a.state.TargetDir
	busy := a.running
	a.mu.Unlock()
	if busy {
		return nil, errors.New("an installation is already running")
	}

	a.logger.Printf("uninstall: %s keepFiles=%t", dir, keepFiles)
	res, err := installer.Uninstall(installer.UninstallOptions{
		TargetDir:          dir,
		KeepFiles:          keepFiles,
		RemoveShortcuts:    true,
		RemoveEntry:        true,
		ScheduleSelfDelete: true,
	})
	if err != nil {
		a.logger.Printf("uninstall failed: %v", err)
		return nil, err
	}
	for _, w := range res.Warnings {
		a.logger.Printf("uninstall warning: %s", w)
	}
	a.logger.Printf("uninstall ok: dir=%s shortcuts=%d entry=%t files=%t",
		res.Dir, res.ShortcutsRemoved, res.EntryRemoved, res.FilesRemoved)
	a.refreshInstalled()
	return res, nil
}

// UpdateCheck is what the maintenance screen shows about the installer itself.
type UpdateCheck struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Available bool   `json:"available"`
	Notes     string `json:"notes"`
}

// CheckInstallerUpdate asks the distribution server which installer it
// publishes and whether it is newer than this one.
func (a *App) CheckInstallerUpdate() (*UpdateCheck, error) {
	ctx, cancel := context.WithTimeout(a.ctx, config.ManifestTimeout)
	defer cancel()

	info, err := selfupdate.Check(ctx, a.updateClient(), config.InstallerInfoURL())
	if err != nil {
		a.logger.Printf("update check failed: %v", err)
		return nil, err
	}

	a.mu.Lock()
	a.update = info
	a.mu.Unlock()

	available := selfupdate.Newer(config.InstallerVersion, info)
	a.logger.Printf("update check: published=%s current=%s available=%t",
		info.Version, config.InstallerVersion, available)
	return &UpdateCheck{
		Current:   config.InstallerVersion,
		Latest:    info.Version,
		Available: available,
		Notes:     info.Notes,
	}, nil
}

// ApplyInstallerUpdate downloads the installer found by the last check, checks
// its SHA-256 and starts it.
//
// The running executable is never replaced on disk: Windows refuses that, and a
// half-written installer would be worse than an old one. The verified file is
// started as a new process instead, so a failed download or a failed start
// leaves this installation exactly as it was.
func (a *App) ApplyInstallerUpdate() (string, error) {
	a.mu.Lock()
	info := a.update
	a.mu.Unlock()
	if info == nil {
		return "", errors.New("no installer update has been checked yet")
	}

	ctx, cancel := context.WithTimeout(a.ctx, config.DownloadTimeout)
	defer cancel()

	dst := filepath.Join(paths.TempDir(), "NebulaInstaller-"+info.Version+".exe")
	path, err := selfupdate.Fetch(ctx, a.updateClient(), info, dst)
	if err != nil {
		a.logger.Printf("update download failed: %v", err)
		return "", err
	}
	a.logger.Printf("update downloaded and verified: %s", path)

	if err := shell.StartDetached(path, nil, filepath.Dir(path)); err != nil {
		a.logger.Printf("update could not be started: %v", err)
		return "", err
	}
	return path, nil
}

// updateClient is used for the update check and its download: short timeouts,
// because a check that hangs must not leave the maintenance screen waiting.
func (a *App) updateClient() *http.Client {
	return &http.Client{Timeout: 60 * time.Second}
}

func (a *App) refreshInstalled() {
	a.mu.Lock()
	dir := a.state.TargetDir
	a.mu.Unlock()

	marker, err := installer.ReadMarker(dir)
	if err != nil {
		a.logger.Printf("install record: %v", err)
		marker = nil
	}
	canLaunch := false
	if marker != nil {
		if _, statErr := installer.InstalledEntrypoint(dir); statErr == nil {
			canLaunch = true
		} else {
			a.logger.Printf("install record names a missing entrypoint: %v", statErr)
		}
	}

	a.mu.Lock()
	a.state.Installed = marker
	a.state.CanLaunch = canLaunch
	state := a.state
	a.mu.Unlock()
	a.emitState(state)
}

func (a *App) emitState(state State) {
	a.emit(eventState, state)
}

// emit sends an event unless the application is shutting down, in which case the
// Wails runtime may already be gone.
func (a *App) emit(name string, payload any) {
	if a.ctx == nil {
		return
	}
	a.mu.Lock()
	closing := a.closing
	a.mu.Unlock()
	if closing {
		return
	}
	wruntime.EventsEmit(a.ctx, name, payload)
}
