package main

import (
	"path/filepath"
	"strings"

	"github.com/nebula-client/installer/internal/config"
	"github.com/nebula-client/installer/internal/installer"
	"github.com/nebula-client/installer/internal/logx"
	"github.com/nebula-client/installer/internal/paths"
	"github.com/nebula-client/installer/internal/shell"
)

// runUninstallMode removes an installation without opening the window.
//
// Windows runs it from the Apps & features entry the installer wrote, passing
// the folder as --dir=…, because a per-user installation can be anywhere. The
// exit code is the process's, so a scripted uninstall can tell whether it
// worked.
func runUninstallMode(args []string) int {
	dir := paths.DefaultInstallDir()
	for _, arg := range args {
		value := strings.TrimPrefix(arg, "--dir=")
		if value == arg {
			continue
		}
		if trimmed := strings.Trim(strings.TrimSpace(value), `"`); trimmed != "" {
			dir = trimmed
		}
	}

	logger, err := logx.New(filepath.Join(paths.LogDir(), "uninstall.log"))
	if err != nil {
		logger = logx.Discard()
	}
	defer func() { _ = logger.Close() }()
	logger.Printf("uninstall: dir=%s", dir)

	res, unErr := installer.Uninstall(installer.UninstallOptions{
		TargetDir:          dir,
		RemoveShortcuts:    true,
		RemoveEntry:        true,
		ScheduleSelfDelete: true,
	})
	if unErr != nil {
		logger.Printf("uninstall failed: %v", unErr)
		_ = shell.Notify(config.ProductName, "Nebula could not be removed.\n\n"+installer.HumanMessage(unErr))
		return 1
	}
	for _, w := range res.Warnings {
		logger.Printf("uninstall warning: %s", w)
	}
	logger.Printf("uninstall ok: dir=%s shortcuts=%d entry=%t files=%t",
		res.Dir, res.ShortcutsRemoved, res.EntryRemoved, res.FilesRemoved)

	// There is no window to show the result in, so the result is the message box.
	_ = shell.Notify(config.ProductName, uninstallSummary(res))
	return 0
}

// uninstallSummary is the text the message box shows. The log has the detail;
// this is the sentence a player needs.
func uninstallSummary(res *installer.UninstallResult) string {
	var b strings.Builder
	b.WriteString("Nebula has been removed from:\n")
	b.WriteString(res.Dir)
	b.WriteString("\n\n")
	switch {
	case res.FilesRemoved:
		b.WriteString("The installation folder and its files were deleted.")
	case res.SelfDeleteQueued:
		b.WriteString("The installation folder will be deleted as soon as this window closes.")
	default:
		b.WriteString("The files could not be deleted. The uninstall log has the details.")
	}
	if len(res.Warnings) > 0 {
		b.WriteString("\n\nWarnings:")
		for _, w := range res.Warnings {
			b.WriteString("\n- ")
			b.WriteString(w)
		}
	}
	return b.String()
}
