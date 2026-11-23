package brandicon

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// markPath points at the artwork the installer and the website share.
const markPath = "../../frontend/dist/logo.svg"

func loadMark(t *testing.T) *Artwork {
	t.Helper()
	art, err := LoadSVG(markPath)
	if err != nil {
		t.Fatalf("load %s: %v", markPath, err)
	}
	return art
}

func TestParseReadsTheMarksGeometry(t *testing.T) {
	art := loadMark(t)
	if art.width != 256 || art.height != 256 {
		t.Fatalf("viewBox = %gx%g, want 256x256", art.width, art.height)
	}
	// The mark is a rounded square, two gradient circles, two strokes and two
	// dots: seven shapes in document order.
	if len(art.shapes) != 7 {
		t.Fatalf("shapes = %d, want 7", len(art.shapes))
	}
	gradients := 0
	for _, s := range art.shapes {
		if s.fillGrad != nil {
			gradients++
		}
	}
	if gradients < 2 {
		t.Fatalf("resolved gradients = %d, want at least 2", gradients)
	}
}

func TestRenderKeepsProportionsAndTransparency(t *testing.T) {
	art := loadMark(t)
	for _, size := range []int{16, 32, 256} {
		img := art.Render(size)
		if img.Bounds().Dx() != size || img.Bounds().Dy() != size {
			t.Fatalf("%d px render is %v", size, img.Bounds())
		}
		// The square has rounded corners, so the corner stays transparent: the
		// icon must have transparency, not a filled box.
		if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
			t.Errorf("%d px: the corner is not transparent (alpha %d)", size, a)
		}
		// The middle is the mark itself.
		_, _, _, a := img.At(size/2, size/2).RGBA()
		if a == 0 {
			t.Errorf("%d px: the centre is transparent", size)
		}
	}
}

func TestRenderKeepsTheOriginalColours(t *testing.T) {
	art := loadMark(t)
	img := art.Render(256)
	// The gradient runs from violet to near-black, so the upper-left part of the
	// circle is brighter than the lower-right one. Checking the relation, not an
	// exact value, keeps this honest about colour interpolation.
	_, _, brightBlue, _ := img.At(96, 96).RGBA()
	_, _, darkBlue, _ := img.At(200, 200).RGBA()
	if brightBlue == 0 {
		t.Fatal("the upper-left of the mark is black")
	}
	if darkBlue >= brightBlue {
		t.Fatalf("the gradient is flat or inverted: %d vs %d", darkBlue, brightBlue)
	}
}

func TestRenderIsDeterministic(t *testing.T) {
	art := loadMark(t)
	if !bytes.Equal(art.Render(48).Pix, art.Render(48).Pix) {
		t.Fatal("two renders of the same mark differ")
	}
}

func TestEncodeICOContainsEveryFrame(t *testing.T) {
	art := loadMark(t)
	data, err := art.EncodeICO(Sizes)
	if err != nil {
		t.Fatalf("EncodeICO: %v", err)
	}
	if binary.LittleEndian.Uint16(data[0:2]) != 0 {
		t.Error("the reserved field is not zero")
	}
	if binary.LittleEndian.Uint16(data[2:4]) != 1 {
		t.Fatalf("image type = %d, want 1 (icon)", binary.LittleEndian.Uint16(data[2:4]))
	}
	count := int(binary.LittleEndian.Uint16(data[4:6]))
	if count != len(Sizes) {
		t.Fatalf("frames = %d, want %d", count, len(Sizes))
	}

	for i := 0; i < count; i++ {
		entry := data[6+i*16 : 6+(i+1)*16]
		want := byte(Sizes[i])
		if Sizes[i] >= 256 {
			want = 0 // 256 is stored as 0 in a byte field
		}
		if entry[0] != want || entry[1] != want {
			t.Errorf("frame %d is %dx%d, want %d", i, entry[0], entry[1], want)
		}
		if binary.LittleEndian.Uint16(entry[4:6]) != 1 {
			t.Errorf("frame %d has no colour plane", i)
		}
		if binary.LittleEndian.Uint16(entry[6:8]) != 32 {
			t.Errorf("frame %d is not 32-bit", i)
		}
		length := binary.LittleEndian.Uint32(entry[8:12])
		offset := binary.LittleEndian.Uint32(entry[12:16])
		if int(offset+length) > len(data) {
			t.Fatalf("frame %d points outside the file", i)
		}
		frame := data[offset : offset+length]
		if !bytes.HasPrefix(frame, []byte{0x89, 'P', 'N', 'G'}) {
			t.Errorf("frame %d is not a PNG", i)
		}
		if _, err := png.Decode(bytes.NewReader(frame)); err != nil {
			t.Errorf("frame %d does not decode: %v", i, err)
		}
	}
}

func TestEncodePNGIsASquareImage(t *testing.T) {
	data, err := loadMark(t).EncodePNG(64)
	if err != nil {
		t.Fatalf("EncodePNG: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if img.Bounds().Dx() != 64 || img.Bounds().Dy() != 64 {
		t.Fatalf("image is %v, want 64x64", img.Bounds())
	}
}

func TestInspectPEIconRejectsAFileThatIsNotAnExecutable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not-an-exe")
	if err := os.WriteFile(path, []byte("plain text"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectPEIcon(path); err == nil {
		t.Fatal("a text file was accepted as a Windows executable")
	}
}

func TestParsePathFlattensRelativeCubics(t *testing.T) {
	pts, closed, err := parsePath("M10 10c10 0 20 10 20 20")
	if err != nil {
		t.Fatalf("parsePath: %v", err)
	}
	if closed {
		t.Error("an open path was reported as closed")
	}
	if len(pts) != 13 {
		t.Fatalf("points = %d, want 13", len(pts))
	}
	first, last := pts[0], pts[len(pts)-1]
	if first.x != 10 || first.y != 10 {
		t.Errorf("the path starts at %+v, want (10,10)", first)
	}
	if last.x != 30 || last.y != 30 {
		t.Errorf("the path ends at %+v, want (30,30)", last)
	}
}

func TestParseRejectsAnUnsupportedCommand(t *testing.T) {
	if _, _, err := parsePath("M0 0 A 5 5 0 0 1 10 10"); err == nil {
		t.Fatal("an unsupported path command was accepted silently")
	}
}
