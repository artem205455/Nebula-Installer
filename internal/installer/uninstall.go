package installer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nebula-client/installer/internal/config"
	"github.com/nebula-client/installer/internal/paths"
	"github.com/nebula-client/installer/internal/shortcut"
	"github.com/nebula-client/installer/internal/uninstall"
)

// UninstallOptions configures the removal of an installation.
type UninstallOptions struct {
	// TargetDir is the folder to remove. Empty means the default location.
	TargetDir string
	// KeepFiles leaves the installation on disk and only removes the shortcuts
	// and the Apps & features entry.
	KeepFiles bool
	// RemoveShortcuts deletes the desktop and Start menu shortcuts.
	RemoveShortcuts bool
	// RemoveEntry deletes the Apps & features entry.
	RemoveEntry bool
	// ScheduleSelfDelete asks a helper process to remove the folder after this
	// process has exited; Windows cannot delete a running executable, and the
	// installer is sometimes copied into the install folder.
	ScheduleSelfDelete bool
	// SelfDeleteFn schedules that removal. It is nil in production (the platform
	// implementation is used) and injected by a test, so the cases in which a
	// removal must not be scheduled can be checked on any operating system.
	SelfDeleteFn func(dir string, pid int) error
	// Progress receives stage updates. It must not block.
	Progress func(Progress)
}

// UninstallResult reports what was actually removed.
type UninstallResult struct {
	Dir              string   `json:"dir"`
	ShortcutsRemoved int      `json:"shortcutsRemoved"`
	EntryRemoved     bool     `json:"entryRemoved"`
	FilesRemoved     bool     `json:"filesRemoved"`
	SelfDeleteQueued bool     `json:"selfDeleteQueued"`
	Warnings         []string `json:"warnings"`
}

// Uninstall removes an installation.
//
// It refuses a folder that holds no trace of Nebula, so a mistyped path cannot
// turn into an empty drive: the same safety rule the installer applies before
// writing, applied before deleting.
func Uninstall(opt UninstallOptions) (*UninstallResult, error) {
	raw := strings.TrimSpace(opt.TargetDir)
	if raw == "" {
		raw = paths.DefaultInstallDir()
	}
	dir, err := paths.NormalizeUserPath(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTarget, err)
	}
	if isVolumeRoot(dir) {
		return nil, fmt.Errorf("%w: refusing to remove a whole drive", ErrTarget)
	}

	marker, markerErr := ReadMarker(dir)
	_, entryErr := InstalledEntrypoint(dir)
	if marker == nil && entryErr != nil {
		detail := ""
		if markerErr != nil {
			detail = ": " + markerErr.Error()
		}
		return nil, fmt.Errorf("%w: %s does not look like a Nebula installation%s", ErrTarget, dir, detail)
	}

	progress := opt.Progress
	if progress == nil {
		progress = func(Progress) {}
	}
	res := &UninstallResult{Dir: dir}

	entry := config.DefaultEntrypoint
	if marker != nil && strings.TrimSpace(marker.Entrypoint) != "" {
		entry = marker.Entrypoint
	}
	spec := shortcut.Spec{
		Name:       config.ShortcutName,
		TargetPath: filepath.Join(dir, entry),
		WorkingDir: dir,
	}

	if opt.RemoveShortcuts {
		progress(Progress{Stage: StageShortcut, Percent: 10, Message: stageLabel(StageShortcut)})
		for _, kind := range []shortcut.Kind{shortcut.Desktop, shortcut.StartMenu} {
			s := spec
			s.Kind = kind
			if _, rmErr := shortcut.Remove(s); rmErr != nil {
				// Not having a shortcut is not a failure: the user may have
				// deleted it, or never asked for one.
				res.Warnings = append(res.Warnings, "a shortcut was not removed: "+rmErr.Error())
				continue
			}
			res.ShortcutsRemoved++
		}
	}

	if opt.RemoveEntry {
		progress(Progress{Stage: StageCommit, Percent: 30, Message: stageLabel(StageCommit)})
		if rmErr := uninstall.Remove(config.UninstallKey); rmErr != nil {
			res.Warnings = append(res.Warnings, "the Apps & features entry was not removed: "+rmErr.Error())
		} else {
			res.EntryRemoved = true
		}
	}

	if !opt.KeepFiles {
		progress(Progress{Stage: StageCleanup, Percent: 60, Message: stageLabel(StageCleanup)})
		if err := os.RemoveAll(dir); err != nil {
			res.Warnings = append(res.Warnings, "the installation folder was not removed: "+err.Error())
		} else {
			res.FilesRemoved = true
		}
	}

	// Only worth doing when the folder is still there and the caller did not ask
	// to keep it: that is the case where a file in it — usually the running
	// installer — refused to be deleted. Scheduling a removal after a
	// keep-the-files uninstall would delete exactly what the caller kept.
	if opt.ScheduleSelfDelete && !opt.KeepFiles && !res.FilesRemoved {
		schedule := opt.SelfDeleteFn
		if schedule == nil {
			schedule = uninstall.ScheduleSelfDelete
		}
		if sdErr := schedule(dir, os.Getpid()); sdErr != nil {
			res.Warnings = append(res.Warnings, "the folder removal was not scheduled: "+sdErr.Error())
		} else {
			res.SelfDeleteQueued = true
		}
	}

	// The remembered folder must not point at an installation that is gone, or
	// the next run offers a folder that no longer exists.
	if res.FilesRemoved {
		if rememberErr := paths.ForgetInstallDir(); rememberErr != nil {
			res.Warnings = append(res.Warnings, "the remembered folder was not cleared: "+rememberErr.Error())
		}
	}

	progress(Progress{Stage: StageDone, Percent: 100, Message: stageLabel(StageDone)})
	return res, nil
}
