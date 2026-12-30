package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// writeLogo draws a mark shaped like the real one: transparent outside, an
// opaque blue disc inside with a vertical gradient. That exercises both the
// scaling and the transparency of every frame.
func writeLogo(t *testing.T, path string, width, height int) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	cx, cy := float64(width)/2, float64(height)/2
	radius := float64(min(width, height)) * 0.42
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy
			if dx*dx+dy*dy > radius*radius {
				continue // transparent
			}
			shade := float64(y) / float64(height)
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8(0x16 + 0x20*shade),
				G: uint8(0x8c + 0x30*shade),
				B: 0xff,
				A: 255,
			})
		}
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	defer file.Close()
	if err := png.Encode(file, img); err != nil {
		t.Fatalf("encode %s: %v", path, err)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// TestBuildICOWritesEverySize is the contract of the icon: one frame per size,
// each a valid PNG of exactly that size, with the logo's transparency intact.
func TestBuildICOWritesEverySize(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "logo.png")
	writeLogo(t, src, 256, 256)

	out := filepath.Join(dir, "build", "windows", "icon.ico")
	if err := buildICO(src, out); err != nil {
		t.Fatalf("buildICO: %v", err)
	}

	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read the icon: %v", err)
	}
	if len(data) < icoHeaderSize {
		t.Fatalf("the icon is %d bytes", len(data))
	}
	if reserved := binary.LittleEndian.Uint16(data[0:]); reserved != 0 {
		t.Fatalf("reserved field = %d", reserved)
	}
	if kind := binary.LittleEndian.Uint16(data[2:]); kind != icoType {
		t.Fatalf("type = %d, want %d", kind, icoType)
	}
	count := int(binary.LittleEndian.Uint16(data[4:]))
	if count != len(iconSizes) {
		t.Fatalf("the icon holds %d frames, want %d", count, len(iconSizes))
	}

	for i, want := range iconSizes {
		offset := icoHeaderSize + i*icoDirEntrySize
		width, height := int(data[offset]), int(data[offset+1])
		if width == 0 {
			width = 256
		}
		if height == 0 {
			height = 256
		}
		if width != want || height != want {
			t.Fatalf("frame %d is %dx%d, want %dx%d", i, width, height, want, want)
		}
		if planes := binary.LittleEndian.Uint16(data[offset+4:]); planes != 1 {
			t.Fatalf("frame %d: planes = %d", i, planes)
		}
		if bpp := binary.LittleEndian.Uint16(data[offset+6:]); bpp != icoBitsPerPixel {
			t.Fatalf("frame %d: bits per pixel = %d", i, bpp)
		}
		size := int(binary.LittleEndian.Uint32(data[offset+8:]))
		start := int(binary.LittleEndian.Uint32(data[offset+12:]))
		if size <= 0 || start < 0 || start+size > len(data) {
			t.Fatalf("frame %d: %d bytes at %d runs past the %d byte file", i, size, start, len(data))
		}

		frame, err := png.Decode(bytes.NewReader(data[start : start+size]))
		if err != nil {
			t.Fatalf("frame %d is not a PNG: %v", i, err)
		}
		bounds := frame.Bounds()
		if bounds.Dx() != want || bounds.Dy() != want {
			t.Fatalf("frame %d decodes to %dx%d", i, bounds.Dx(), bounds.Dy())
		}
		if _, _, _, alpha := frame.At(0, 0).RGBA(); alpha != 0 {
			t.Fatalf("frame %d lost its transparency in the corner (alpha %d)", i, alpha)
		}
		if _, _, _, alpha := frame.At(want/2, want/2).RGBA(); alpha == 0 {
			t.Fatalf("frame %d lost the logo itself in the centre", i)
		}
	}
}

func TestBuildICOIsDeterministic(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "logo.png")
	writeLogo(t, src, 256, 256)

	first := filepath.Join(dir, "one.ico")
	second := filepath.Join(dir, "two.ico")
	if err := buildICO(src, first); err != nil {
		t.Fatalf("buildICO: %v", err)
	}
	if err := buildICO(src, second); err != nil {
		t.Fatalf("buildICO: %v", err)
	}
	a, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(second)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("two runs produced different icons")
	}
}

func TestBuildICORejectsAStretchedLogo(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "logo.png")
	writeLogo(t, src, 256, 128)

	if err := buildICO(src, filepath.Join(dir, "icon.ico")); err == nil {
		t.Fatal("a non-square logo must be refused instead of stretched")
	}
}

func TestBuildICORejectsAnUpscaledLogo(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "logo.png")
	writeLogo(t, src, 128, 128)

	if err := buildICO(src, filepath.Join(dir, "icon.ico")); err == nil {
		t.Fatal("a logo smaller than the largest frame must be refused")
	}
}


// svgLogo is the repository's own mark: the icon is built from it, not from a
// raster copy kept beside it.
func svgLogo() string {
	return filepath.Join("..", "..", "frontend", "dist", "logo.svg")
}

// The mark's own pixels: violet in the middle of the sparkle, nothing in the
// corner the sparkle does not reach.
func checkSvgMark(t *testing.T, frame image.Image, size int) {
	t.Helper()
	if _, _, _, alpha := frame.At(0, 0).RGBA(); alpha != 0 {
		t.Fatalf("the corner is not transparent (alpha %d)", alpha)
	}
	r, g, b, alpha := frame.At(size/2, size/2).RGBA()
	if alpha == 0 {
		t.Fatal("the centre of the mark is transparent")
	}
	if !(b > r && r > g) {
		t.Fatalf("the centre of the mark is not the violet gradient: r=%d g=%d b=%d", r>>8, g>>8, b>>8)
	}
}

func TestBuildICOFromTheSvgLogo(t *testing.T) {
	out := filepath.Join(t.TempDir(), "icon.ico")
	if err := buildICO(svgLogo(), out); err != nil {
		t.Fatalf("buildICO from logo.svg: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read the icon: %v", err)
	}
	count := int(binary.LittleEndian.Uint16(data[4:]))
	if count != len(iconSizes) {
		t.Fatalf("the icon holds %d frames, want %d", count, len(iconSizes))
	}
	for i, want := range iconSizes {
		offset := icoHeaderSize + i*icoDirEntrySize
		size := int(binary.LittleEndian.Uint32(data[offset+8:]))
		start := int(binary.LittleEndian.Uint32(data[offset+12:]))
		if start+size > len(data) {
			t.Fatalf("frame %d runs past the file", i)
		}
		frame, err := png.Decode(bytes.NewReader(data[start : start+size]))
		if err != nil {
			t.Fatalf("frame %d is not a PNG: %v", i, err)
		}
		if frame.Bounds().Dx() != want || frame.Bounds().Dy() != want {
			t.Fatalf("frame %d decodes to %dx%d, want %dx%d", i, frame.Bounds().Dx(), frame.Bounds().Dy(), want, want)
		}
		checkSvgMark(t, frame, want)
	}
}

func TestBuildAppIconFromTheSvgLogo(t *testing.T) {
	out := filepath.Join(t.TempDir(), "build", "appicon.png")
	if err := buildAppIcon(svgLogo(), out); err != nil {
		t.Fatalf("buildAppIcon from logo.svg: %v", err)
	}
	file, err := os.Open(out)
	if err != nil {
		t.Fatalf("open the application icon: %v", err)
	}
	defer file.Close()
	frame, err := png.Decode(file)
	if err != nil {
		t.Fatalf("the application icon is not a PNG: %v", err)
	}
	if frame.Bounds().Dx() != 256 || frame.Bounds().Dy() != 256 {
		t.Fatalf("the application icon is %dx%d, want 256x256", frame.Bounds().Dx(), frame.Bounds().Dy())
	}
	checkSvgMark(t, frame, 256)
}
