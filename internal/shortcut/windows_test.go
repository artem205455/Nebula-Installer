//go:build windows

package shortcut

import (
	"os"
	"testing"
)

// TestCreateAndRemoveARealShortcut writes a real .lnk and deletes it again.
//
// It goes through PowerShell and WScript.Shell exactly as the installer does, so
// it proves that the file appears on disk with the name that was asked for —
// not only that the script text looks right. The Start menu kind is used because
// it also creates and removes the group folder.
func TestCreateAndRemoveARealShortcut(t *testing.T) {
	spec := Spec{
		Name:        "Nebula Installer Self Test",
		TargetPath:  `C:\Windows\System32\notepad.exe`,
		WorkingDir:  `C:\Windows`,
		Description: "Nebula installer self-test",
		Kind:        StartMenu,
	}
	t.Cleanup(func() { _, _ = Remove(spec) })

	path, err := Create(spec)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the shortcut was not written to %s: %v", path, err)
	}

	if _, err := Remove(spec); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the shortcut survived removal: %v", err)
	}
}

// TestDesktopAndStartMenuShortcutsDoNotCollide proves the two kinds resolve to
// different folders: a launcher on the desktop must not replace its Start menu
// entry.
func TestDesktopAndStartMenuShortcutsDoNotCollide(t *testing.T) {
	desktop := Spec{Name: "Nebula", TargetPath: `C:\Windows\System32\notepad.exe`}
	menu := desktop
	menu.Kind = StartMenu

	if desktop.FolderScript() == menu.FolderScript() {
		t.Fatal("the desktop and Start menu shortcuts resolve to the same folder")
	}
}
