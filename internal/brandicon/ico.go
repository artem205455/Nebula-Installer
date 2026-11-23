package brandicon

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image/png"
	"os"
)

// Sizes are the frames a Windows icon carries, the sizes Explorer, the taskbar
// and the Start menu pick from.
var Sizes = []int{16, 24, 32, 48, 64, 128, 256}

// EncodeICO renders the mark at every size and writes a Windows icon whose
// frames are PNG compressed, which is what Windows 10 and 11 expect and what
// keeps a 256 px frame from bloating the executable.
func (a *Artwork) EncodeICO(sizes []int) ([]byte, error) {
	if len(sizes) == 0 {
		return nil, errors.New("icon: at least one size is needed")
	}
	frames := make([][]byte, len(sizes))
	for i, size := range sizes {
		if size <= 0 || size > 256 {
			return nil, fmt.Errorf("icon: %d is not a usable icon size", size)
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, a.Render(size)); err != nil {
			return nil, err
		}
		frames[i] = buf.Bytes()
	}

	headerSize := 6 + 16*len(sizes)
	total := headerSize
	for _, f := range frames {
		total += len(f)
	}
	out := make([]byte, 0, total)

	// ICONDIR: reserved, type 1 (icon), image count.
	out = append(out, 0, 0, 1, 0, byte(len(sizes)), 0)

	offset := headerSize
	for i, size := range sizes {
		// 256 is written as 0 in a byte-sized field; that is the format's rule,
		// not a mistake.
		dim := byte(size)
		if size >= 256 {
			dim = 0
		}
		out = append(out, dim, dim, 0, 0)
		var plane [4]byte
		binary.LittleEndian.PutUint16(plane[0:2], 1)  // colour planes
		binary.LittleEndian.PutUint16(plane[2:4], 32) // bits per pixel
		out = append(out, plane[:]...)

		var entry [8]byte
		binary.LittleEndian.PutUint32(entry[0:4], uint32(len(frames[i])))
		binary.LittleEndian.PutUint32(entry[4:8], uint32(offset))
		out = append(out, entry[:]...)
		offset += len(frames[i])
	}
	for _, f := range frames {
		out = append(out, f...)
	}
	return out, nil
}

// EncodePNG renders one square PNG, used as the Wails application icon.
func (a *Artwork) EncodePNG(size int) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, a.Render(size)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// PEIcons is what a Windows executable carries for its icon.
type PEIcons struct {
	// Groups is the number of RT_GROUP_ICON resources; one is normal.
	Groups int
	// Images is the number of RT_ICON resources, one per frame.
	Images int
}

// HasIcon reports whether the executable carries a usable icon: at least one
// group and at least one image for it to point at.
func (p PEIcons) HasIcon() bool {
	return p.Groups > 0 && p.Images > 0
}

// InspectPEIcon reads the resource directory of a Windows executable and counts
// its icon resources. It is how the build proves that the icon really is inside
// the EXE, instead of only inside a PNG the window happens to show.
func InspectPEIcon(path string) (PEIcons, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return PEIcons{}, err
	}
	const (
		rtIcon      = 3
		rtGroupIcon = 14
	)

	peOffset, err := peHeaderOffset(data)
	if err != nil {
		return PEIcons{}, err
	}
	sectionTable, optionalStart, sectionCount, err := sectionTableOffset(data, peOffset)
	if err != nil {
		return PEIcons{}, err
	}
	resourceRVA, resourceSize, err := resourceDirectoryEntry(data, optionalStart)
	if err != nil {
		return PEIcons{}, err
	}
	if resourceRVA == 0 || resourceSize == 0 {
		return PEIcons{}, errors.New("the executable has no resource directory")
	}
	resourceOffset, err := rvaToOffset(data, sectionTable, sectionCount, resourceRVA)
	if err != nil {
		return PEIcons{}, err
	}
	types, err := directoryEntryIDs(data, resourceOffset)
	if err != nil {
		return PEIcons{}, err
	}

	var icons PEIcons
	for _, entry := range types {
		switch entry.id {
		case rtGroupIcon:
			icons.Groups += entry.childCount
		case rtIcon:
			icons.Images += entry.childCount
		}
	}
	return icons, nil
}

// resourceEntry is one named-or-numbered entry of a resource directory.
type resourceEntry struct {
	id         uint32
	childCount int
}

func peHeaderOffset(data []byte) (int, error) {
	if len(data) < 0x40 || data[0] != 'M' || data[1] != 'Z' {
		return 0, errors.New("not a Windows executable")
	}
	offset := int(binary.LittleEndian.Uint32(data[0x3C:0x40]))
	if offset <= 0 || offset+24 > len(data) {
		return 0, errors.New("the executable's header offset is invalid")
	}
	if string(data[offset:offset+4]) != "PE\x00\x00" {
		return 0, errors.New("not a PE executable")
	}
	return offset, nil
}

// sectionTableOffset returns the file offset of the section table, the offset
// of the optional header — which is where the data directories live — and how
// many sections there are.
func sectionTableOffset(data []byte, peOffset int) (int, int, int, error) {
	coff := peOffset + 4
	if coff+20 > len(data) {
		return 0, 0, 0, errors.New("the COFF header is truncated")
	}
	sectionCount := int(binary.LittleEndian.Uint16(data[coff+2 : coff+4]))
	optionalSize := int(binary.LittleEndian.Uint16(data[coff+16 : coff+18]))
	optionalStart := coff + 20
	sectionTable := optionalStart + optionalSize
	if sectionCount <= 0 || sectionTable > len(data) {
		return 0, 0, 0, errors.New("the section table is invalid")
	}
	return sectionTable, optionalStart, sectionCount, nil
}

// resourceDirectoryEntry returns the RVA and size of the resource directory,
// which is data directory index 2 in both PE32 and PE32+.
func resourceDirectoryEntry(data []byte, optionalStart int) (uint32, uint32, error) {
	if optionalStart+2 > len(data) {
		return 0, 0, errors.New("the optional header is truncated")
	}
	magic := binary.LittleEndian.Uint16(data[optionalStart : optionalStart+2])
	directoryStart := optionalStart + 96 // PE32
	if magic == 0x20b {
		directoryStart = optionalStart + 112 // PE32+
	}
	const resourceIndex = 2
	at := directoryStart + resourceIndex*8
	if at+8 > len(data) {
		return 0, 0, errors.New("the data directories are truncated")
	}
	return binary.LittleEndian.Uint32(data[at : at+4]), binary.LittleEndian.Uint32(data[at+4 : at+8]), nil
}

// rvaToOffset translates an address inside the image to a file offset.
func rvaToOffset(data []byte, sectionTable, sectionCount int, rva uint32) (int, error) {
	if sectionCount <= 0 {
		return 0, errors.New("the executable has no sections")
	}
	for i := 0; i < sectionCount; i++ {
		at := sectionTable + i*40
		if at+40 > len(data) {
			return 0, errors.New("a section header is truncated")
		}
		virtualSize := binary.LittleEndian.Uint32(data[at+8 : at+12])
		virtualAddress := binary.LittleEndian.Uint32(data[at+12 : at+16])
		rawSize := binary.LittleEndian.Uint32(data[at+16 : at+20])
		rawPointer := binary.LittleEndian.Uint32(data[at+20 : at+24])
		size := virtualSize
		if rawSize > size {
			size = rawSize
		}
		if rva >= virtualAddress && rva < virtualAddress+size {
			offset := int(rawPointer + (rva - virtualAddress))
			if offset < 0 || offset > len(data) {
				return 0, errors.New("a section points outside the file")
			}
			return offset, nil
		}
	}
	return 0, fmt.Errorf("no section holds the address 0x%x", rva)
}

// directoryEntryIDs lists the top-level entries of a resource directory with the
// number of children each one has.
func directoryEntryIDs(data []byte, offset int) ([]resourceEntry, error) {
	if offset < 0 || offset+16 > len(data) {
		return nil, errors.New("the resource directory is truncated")
	}
	named := int(binary.LittleEndian.Uint16(data[offset+12 : offset+14]))
	ids := int(binary.LittleEndian.Uint16(data[offset+14 : offset+16]))
	total := named + ids
	if total <= 0 || total > 512 {
		return nil, errors.New("the resource directory has an implausible entry count")
	}
	out := make([]resourceEntry, 0, total)
	for i := 0; i < total; i++ {
		at := offset + 16 + i*8
		if at+8 > len(data) {
			return nil, errors.New("a resource entry is truncated")
		}
		name := binary.LittleEndian.Uint32(data[at : at+4])
		child := binary.LittleEndian.Uint32(data[at+4 : at+8])

		entry := resourceEntry{id: name}
		if child&0x80000000 != 0 {
			childOffset := offset + int(child&0x7fffffff)
			if childOffset+16 <= len(data) {
				entry.childCount = int(binary.LittleEndian.Uint16(data[childOffset+12 : childOffset+14])) +
					int(binary.LittleEndian.Uint16(data[childOffset+14 : childOffset+16]))
			}
		}
		out = append(out, entry)
	}
	return out, nil
}
