package brandicon

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestInspectPEIconRejectsAFileThatIsNotAnExecutable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not-an-exe")
	if err := os.WriteFile(path, []byte("plain text"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectPEIcon(path); err == nil {
		t.Fatal("a text file was accepted as a Windows executable")
	}
}

func TestInspectPEIconCountsIconResources(t *testing.T) {
	icons, err := InspectPEIcon(buildTestPE(t, 1, 7))
	if err != nil {
		t.Fatalf("InspectPEIcon: %v", err)
	}
	if icons.Groups != 1 {
		t.Errorf("icon groups = %d, want 1", icons.Groups)
	}
	if icons.Images != 7 {
		t.Errorf("icon images = %d, want 7", icons.Images)
	}
	if !icons.HasIcon() {
		t.Error("HasIcon() = false for an executable with an icon")
	}
}

// TestInspectPEIconWithoutIcons is the build this check exists to catch: a real
// executable with a resource directory, but no icon in it. That is what a Wails
// build without build/windows/icon.ico produces.
func TestInspectPEIconWithoutIcons(t *testing.T) {
	icons, err := InspectPEIcon(buildTestPE(t, 0, 0))
	if err != nil {
		t.Fatalf("InspectPEIcon: %v", err)
	}
	if icons.Groups != 0 || icons.Images != 0 {
		t.Fatalf("counts = %d groups, %d images, want none", icons.Groups, icons.Images)
	}
	if icons.HasIcon() {
		t.Fatal("HasIcon() = true for an executable without an icon")
	}
}

// buildTestPE writes the smallest executable the inspector has to understand: a
// PE32 header, one .rsrc section and a resource directory holding a version
// resource — never an icon — plus the icon types the caller asks for. Building
// it here means the resource walk is covered without a Windows build.
func buildTestPE(t *testing.T, groups, images int) string {
	t.Helper()

	const (
		peOffset    = 0x40
		optionalSz  = 224
		sectionAt   = peOffset + 4 + 20 + optionalSz
		rawAt       = 0x200
		resourceRVA = 0x1000
		sectionSize = 0x400
	)

	data := make([]byte, rawAt+sectionSize)

	// DOS header.
	copy(data, "MZ")
	binary.LittleEndian.PutUint32(data[0x3C:], peOffset)

	// PE signature and COFF header.
	copy(data[peOffset:], "PE\x00\x00")
	coff := peOffset + 4
	binary.LittleEndian.PutUint16(data[coff:], 0x014c) // i386
	binary.LittleEndian.PutUint16(data[coff+2:], 1)    // one section
	binary.LittleEndian.PutUint16(data[coff+16:], optionalSz)
	binary.LittleEndian.PutUint16(data[coff+18:], 0x2102) // executable image

	// Optional header with the resource data directory (index 2).
	opt := coff + 20
	binary.LittleEndian.PutUint16(data[opt:], 0x10b) // PE32
	resourceDir := opt + 96 + 2*8
	binary.LittleEndian.PutUint32(data[resourceDir:], resourceRVA)
	binary.LittleEndian.PutUint32(data[resourceDir+4:], sectionSize)

	// One section mapping the resource RVA onto the raw data.
	copy(data[sectionAt:], ".rsrc")
	binary.LittleEndian.PutUint32(data[sectionAt+8:], sectionSize)  // VirtualSize
	binary.LittleEndian.PutUint32(data[sectionAt+12:], resourceRVA) // VirtualAddress
	binary.LittleEndian.PutUint32(data[sectionAt+16:], sectionSize) // SizeOfRawData
	binary.LittleEndian.PutUint32(data[sectionAt+20:], rawAt)       // PointerToRawData

	// Resource directory. A version resource is always present, so the
	// directory stays valid even when there is no icon at all.
	type entry struct {
		id       uint32
		children int
	}
	entries := []entry{{16, 1}} // RT_VERSION
	if images > 0 {
		entries = append(entries, entry{3, images}) // RT_ICON
	}
	if groups > 0 {
		entries = append(entries, entry{14, groups}) // RT_GROUP_ICON
	}

	res := data[rawAt:]
	binary.LittleEndian.PutUint16(res[14:], uint16(len(entries)))

	childAt := 0x100
	for i, e := range entries {
		at := 16 + i*8
		binary.LittleEndian.PutUint32(res[at:], e.id)
		binary.LittleEndian.PutUint32(res[at+4:], uint32(0x80000000|childAt))
		// A subdirectory whose only field of interest here is its entry count.
		binary.LittleEndian.PutUint16(res[childAt+14:], uint16(e.children))
		childAt += 0x40
	}

	path := filepath.Join(t.TempDir(), "NebulaInstaller.exe")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}
