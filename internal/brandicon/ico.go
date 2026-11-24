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


/* ---------- the icon an executable really carries ---------- */

// icoFrame is one image of a Windows icon file.
type icoFrame struct {
	width int
	data  []byte
}

// parseICO reads the directory of an icon file and returns its frames.
func parseICO(data []byte) ([]icoFrame, error) {
	if len(data) < 6 || binary.LittleEndian.Uint16(data[2:4]) != 1 {
		return nil, errors.New("not a Windows icon")
	}
	count := int(binary.LittleEndian.Uint16(data[4:6]))
	if count <= 0 || 6+count*16 > len(data) {
		return nil, errors.New("the icon directory is truncated")
	}
	out := make([]icoFrame, 0, count)
	for i := 0; i < count; i++ {
		at := 6 + i*16
		width := int(data[at])
		if width == 0 {
			width = 256 // the format stores 256 as 0
		}
		size := int(binary.LittleEndian.Uint32(data[at+8 : at+12]))
		offset := int(binary.LittleEndian.Uint32(data[at+12 : at+16]))
		if size <= 0 || offset < 0 || offset+size > len(data) {
			return nil, errors.New("an icon frame points outside the file")
		}
		out = append(out, icoFrame{width: width, data: data[offset : offset+size]})
	}
	return out, nil
}

// CheckLogoFrames refuses an icon that cannot be the Nebula mark.
//
// The framework's default is a white square with a grey W; the mark is blue and
// cyan. A frame with almost no blue is somebody else's icon, whatever the PE
// resource directory says about it.
func CheckLogoFrames(ico []byte) (float64, error) {
	frames, err := parseICO(ico)
	if err != nil {
		return 0, err
	}
	largest := frames[0]
	for _, f := range frames {
		if f.width > largest.width {
			largest = f
		}
	}
	img, err := png.Decode(bytes.NewReader(largest.data))
	if err != nil {
		return 0, fmt.Errorf("the %d px frame is not a PNG: %w", largest.width, err)
	}
	blue, total := 0, 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r16, _, b16, _ := img.At(x, y).RGBA()
			total++
			if int(b16>>8) > int(r16>>8)+30 && b16>>8 > 60 {
				blue++
			}
		}
	}
	if total == 0 {
		return 0, errors.New("the largest frame is empty")
	}
	share := 100 * float64(blue) / float64(total)
	if blue*10 < total {
		return share, fmt.Errorf(
			"the %d px frame is only %.1f%% blue, so it is not the Nebula mark",
			largest.width, share)
	}
	return share, nil
}

// IconMatch is what an executable and a generated icon have in common.
type IconMatch struct {
	Frames  int
	Matched int
	Blue    float64
}

// VerifyIcon compares the icon images embedded in an executable with the icon
// file the build generated, and checks that the file really shows the mark.
//
// Byte equality alone would be enough if the resource compiler copied the bytes,
// but it is allowed to re-encode them, so each frame is compared by its pixels
// with a small tolerance: a re-encoded copy of our mark matches, and the
// framework's default W does not.
func VerifyIcon(exePath, icoPath string) (IconMatch, error) {
	ico, err := os.ReadFile(icoPath)
	if err != nil {
		return IconMatch{}, err
	}
	frames, err := parseICO(ico)
	if err != nil {
		return IconMatch{}, fmt.Errorf("%s: %w", icoPath, err)
	}
	blue, err := CheckLogoFrames(ico)
	if err != nil {
		return IconMatch{}, fmt.Errorf("%s: %w", icoPath, err)
	}

	exe, err := os.ReadFile(exePath)
	if err != nil {
		return IconMatch{}, err
	}
	images, err := iconImagesFromPE(exe)
	if err != nil {
		return IconMatch{}, fmt.Errorf("%s: %w", exePath, err)
	}
	if len(images) == 0 {
		return IconMatch{}, fmt.Errorf("%s carries no icon images", exePath)
	}

	used := make([]bool, len(images))
	matched := 0
	for _, frame := range frames {
		for i, image := range images {
			if used[i] || !frameMatches(frame.data, image) {
				continue
			}
			used[i] = true
			matched++
			break
		}
	}
	if matched != len(frames) {
		return IconMatch{}, fmt.Errorf(
			"%s carries %d of the %d frames from %s: its icon is a different image",
			exePath, matched, len(frames), icoPath)
	}
	return IconMatch{Frames: len(frames), Matched: matched, Blue: blue}, nil
}

// frameMatches compares two icon frames by their pixels. A frame that is not a
// PNG falls back to byte equality.
func frameMatches(ours, theirs []byte) bool {
	if bytes.Equal(ours, theirs) {
		return true
	}
	ourImg, err := png.Decode(bytes.NewReader(ours))
	if err != nil {
		return false
	}
	theirImg, err := png.Decode(bytes.NewReader(theirs))
	if err != nil {
		return false
	}
	if ourImg.Bounds() != theirImg.Bounds() {
		return false
	}
	var sum, count int64
	b := ourImg.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			or, og, ob, oa := ourImg.At(x, y).RGBA()
			tr, tg, tb, ta := theirImg.At(x, y).RGBA()
			sum += absDiff(or, tr) + absDiff(og, tg) + absDiff(ob, tb) + absDiff(oa, ta)
			count += 4
		}
	}
	if count == 0 {
		return false
	}
	// An average difference of 8 out of 65535 is less than a rounding step per
	// channel; anything larger is a different picture.
	return sum/count <= 8<<8
}

func absDiff(a, b uint32) int64 {
	if a > b {
		return int64(a - b)
	}
	return int64(b - a)
}

// resourceDirEntry is one entry of a resource directory: its id, and the file
// offset of the subdirectory below it, or zero when the entry is data.
type resourceDirEntry struct {
	id uint32
	// child is the absolute file offset of this entry's subdirectory, or zero
	// when the entry is a leaf.
	child int
	// data is the absolute file offset of a leaf's data entry — an RVA and a
	// size — and zero for a subdirectory.
	data int
}

// readResourceDir lists one resource directory. Subdirectory offsets in a PE
// resource tree are relative to the start of the resource directory, not to the
// directory that holds the entry, so the root offset is carried along.
func readResourceDir(data []byte, offset, root int) ([]resourceDirEntry, error) {
	if offset < 0 || offset+16 > len(data) {
		return nil, errors.New("a resource directory is truncated")
	}
	named := int(binary.LittleEndian.Uint16(data[offset+12 : offset+14]))
	ids := int(binary.LittleEndian.Uint16(data[offset+14 : offset+16]))
	total := named + ids
	if total <= 0 || total > 4096 {
		return nil, errors.New("a resource directory has an implausible entry count")
	}
	out := make([]resourceDirEntry, 0, total)
	for i := 0; i < total; i++ {
		at := offset + 16 + i*8
		if at+8 > len(data) {
			return nil, errors.New("a resource entry is truncated")
		}
		entry := resourceDirEntry{id: binary.LittleEndian.Uint32(data[at : at+4])}
		child := binary.LittleEndian.Uint32(data[at+4 : at+8])
		if child&0x80000000 != 0 {
			entry.child = root + int(child&0x7fffffff)
		} else {
			entry.data = root + int(child)
		}
		out = append(out, entry)
	}
	return out, nil
}

// iconImagesFromPE returns the bytes of every RT_ICON image in an executable,
// which is what the resource compiler embedded for the icon.
func iconImagesFromPE(data []byte) ([][]byte, error) {
	peOffset, err := peHeaderOffset(data)
	if err != nil {
		return nil, err
	}
	sectionTable, optionalStart, sectionCount, err := sectionTableOffset(data, peOffset)
	if err != nil {
		return nil, err
	}
	resourceRVA, _, err := resourceDirectoryEntry(data, optionalStart)
	if err != nil {
		return nil, err
	}
	if resourceRVA == 0 {
		return nil, errors.New("the executable has no resource directory")
	}
	root, err := rvaToOffset(data, sectionTable, sectionCount, resourceRVA)
	if err != nil {
		return nil, err
	}
	types, err := readResourceDir(data, root, root)
	if err != nil {
		return nil, err
	}

	const rtIcon = 3
	var images [][]byte
	for _, kind := range types {
		if kind.id != rtIcon || kind.child == 0 {
			continue
		}
		names, err := readResourceDir(data, kind.child, root)
		if err != nil {
			continue
		}
		for _, name := range names {
			if name.child == 0 {
				continue
			}
			langs, err := readResourceDir(data, name.child, root)
			if err != nil {
				continue
			}
			for _, lang := range langs {
				// The leaf is a data entry: RVA, size, code page, reserved.
				if lang.data == 0 || lang.data+16 > len(data) {
					continue
				}
				rva := binary.LittleEndian.Uint32(data[lang.data : lang.data+4])
				size := int(binary.LittleEndian.Uint32(data[lang.data+4 : lang.data+8]))
				at, err := rvaToOffset(data, sectionTable, sectionCount, rva)
				if err != nil || size <= 0 || at+size > len(data) {
					continue
				}
				images = append(images, data[at:at+size])
			}
		}
	}
	return images, nil
}
