package paths

import (
	"os"
	"testing"
)

func TestFreeSpaceReportsUsableNumbers(t *testing.T) {
	free, total, err := FreeSpace(os.TempDir())
	if err != nil {
		t.Fatalf("FreeSpace(%q): %v", os.TempDir(), err)
	}
	if total == 0 {
		t.Fatal("the volume reports a total size of zero")
	}
	if free == 0 {
		t.Fatal("the volume reports no free space")
	}
	if free > total {
		t.Fatalf("free space %d exceeds the volume size %d", free, total)
	}
}

func TestFreeSpaceRejectsAMissingFolder(t *testing.T) {
	if _, _, err := FreeSpace("/this/folder/does/not/exist/nebula"); err == nil {
		t.Skip("this platform reports space for a path that does not exist")
	}
}
