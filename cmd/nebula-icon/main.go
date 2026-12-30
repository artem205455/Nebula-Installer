// Command nebula-icon turns the official Nebula logo into the multi-size
// Windows icon that the Wails build embeds in NebulaInstaller.exe, and into the
// 256px PNG the framework reads as the application icon.
//
// The logo itself is never redrawn here: the SVG mark is rasterised, or a PNG
// is decoded, and the raster is scaled with an area filter that keeps its
// proportions and its transparency. Every embedded frame is a PNG, which
// Windows 10 and 11 read at any of these sizes.
//
//	go run ./cmd/nebula-icon -src frontend/dist/logo.svg -out build/windows/icon.ico
//	go run ./cmd/nebula-icon -src frontend/dist/logo.svg -out build/appicon.png
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// iconSizes are the sizes Windows asks for: the small ones for the taskbar and
// the file lists, 256 for the large icon view.
var iconSizes = []int{16, 24, 32, 48, 64, 128, 256}

const (
	icoHeaderSize   = 6
	icoDirEntrySize = 16
	icoType         = 1
	icoBitsPerPixel = 32
)

func main() {
	src := flag.String("src", filepath.Join("frontend", "dist", "logo.svg"), "the official Nebula logo (SVG or PNG)")
	out := flag.String("out", filepath.Join("build", "windows", "icon.ico"), "the ICO or PNG to write")
	flag.Parse()

	var err error
	if strings.EqualFold(filepath.Ext(*out), ".png") {
		err = buildAppIcon(*src, *out)
	} else {
		err = buildICO(*src, *out)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "nebula-icon: %v\n", err)
		os.Exit(1)
	}
	if strings.EqualFold(filepath.Ext(*out), ".png") {
		fmt.Printf("nebula-icon: wrote %s from %s (256px PNG)\n", *out, *src)
	} else {
		fmt.Printf("nebula-icon: wrote %s from %s (%v)\n", *out, *src, iconSizes)
	}
}

// loadLogo reads the source logo: an SVG is rasterised onto the 256px canvas,
// a PNG is decoded as it is.
func loadLogo(srcPath string) (image.Image, error) {
	if strings.EqualFold(filepath.Ext(srcPath), ".svg") {
		img, err := rasterizeSVG(srcPath)
		if err != nil {
			return nil, err
		}
		return img, nil
	}
	file, err := os.Open(srcPath)
	if err != nil {
		return nil, fmt.Errorf("cannot open the logo: %w", err)
	}
	defer file.Close()
	img, err := png.Decode(file)
	if err != nil {
		return nil, fmt.Errorf("%s is not a PNG: %w", srcPath, err)
	}
	return img, nil
}

// checkLogo refuses a mark that would make an icon frame be stretched or
// upscaled: the Nebula mark is square and is never redrawn.
func checkLogo(img image.Image, srcPath string) error {
	bounds := img.Bounds()
	if bounds.Dx() != bounds.Dy() {
		return fmt.Errorf("%s is %dx%d; the Nebula mark is square and must not be stretched",
			srcPath, bounds.Dx(), bounds.Dy())
	}
	if bounds.Dx() < iconSizes[len(iconSizes)-1] {
		return fmt.Errorf("%s is only %dpx; the 256px frame would be an upscale",
			srcPath, bounds.Dx())
	}
	return nil
}

// buildICO reads srcPath and writes an ICO with one frame per size. It writes
// through a temporary file, so a failure never leaves a half-written icon where
// the build expects one.
func buildICO(srcPath, outPath string) error {
	img, err := loadLogo(srcPath)
	if err != nil {
		return err
	}
	if err := checkLogo(img, srcPath); err != nil {
		return err
	}

	frames := make([][]byte, 0, len(iconSizes))
	for _, size := range iconSizes {
		var buf bytes.Buffer
		if err := png.Encode(&buf, resizeSquare(img, size)); err != nil {
			return fmt.Errorf("cannot encode the %dpx frame: %w", size, err)
		}
		frames = append(frames, buf.Bytes())
	}

	dir := filepath.Dir(outPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("cannot create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, "icon-*.ico")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if err := writeICO(tmp, frames); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, outPath)
}

// buildAppIcon writes the largest icon frame as the PNG application icon that
// wails build picks up from build/appicon.png.
func buildAppIcon(srcPath, outPath string) error {
	img, err := loadLogo(srcPath)
	if err != nil {
		return err
	}
	if err := checkLogo(img, srcPath); err != nil {
		return err
	}

	size := iconSizes[len(iconSizes)-1]
	dir := filepath.Dir(outPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("cannot create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, "appicon-*.png")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if err := png.Encode(tmp, resizeSquare(img, size)); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("cannot encode the %dpx application icon: %w", size, err)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, outPath)
}

// writeICO lays out the header, one directory entry per frame and then the
// frames themselves, which is the format Windows expects.
func writeICO(w io.Writer, frames [][]byte) error {
	if len(frames) != len(iconSizes) {
		return fmt.Errorf("have %d frames for %d sizes", len(frames), len(iconSizes))
	}

	header := make([]byte, icoHeaderSize)
	binary.LittleEndian.PutUint16(header[2:], icoType)
	binary.LittleEndian.PutUint16(header[4:], uint16(len(frames)))
	if _, err := w.Write(header); err != nil {
		return err
	}

	offset := icoHeaderSize + icoDirEntrySize*len(frames)
	for i, data := range frames {
		size := iconSizes[i]
		entry := make([]byte, icoDirEntrySize)
		// A width or height of 256 is stored as 0.
		if size >= 256 {
			entry[0], entry[1] = 0, 0
		} else {
			entry[0], entry[1] = byte(size), byte(size)
		}
		binary.LittleEndian.PutUint16(entry[4:], 1)                // colour planes
		binary.LittleEndian.PutUint16(entry[6:], icoBitsPerPixel)  // bits per pixel
		binary.LittleEndian.PutUint32(entry[8:], uint32(len(data))) // bytes of this frame
		binary.LittleEndian.PutUint32(entry[12:], uint32(offset))  // where it starts
		if _, err := w.Write(entry); err != nil {
			return err
		}
		offset += len(data)
	}
	for _, data := range frames {
		if _, err := w.Write(data); err != nil {
			return err
		}
	}
	return nil
}

// resizeSquare scales src to size×size with an area average, weighted by alpha.
// Averaging in straight (non-premultiplied) colour keeps the logo's gradients
// and its transparent edge intact instead of dragging a dark fringe into them.
func resizeSquare(src image.Image, size int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	b := src.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if size <= 0 || srcW <= 0 || srcH <= 0 {
		return dst
	}

	for y := 0; y < size; y++ {
		y0 := b.Min.Y + y*srcH/size
		y1 := b.Min.Y + (y+1)*srcH/size
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := 0; x < size; x++ {
			x0 := b.Min.X + x*srcW/size
			x1 := b.Min.X + (x+1)*srcW/size
			if x1 <= x0 {
				x1 = x0 + 1
			}

			var sumA, sumR, sumG, sumB, count uint64
			for sy := y0; sy < y1 && sy < b.Max.Y; sy++ {
				for sx := x0; sx < x1 && sx < b.Max.X; sx++ {
					c := color.NRGBAModel.Convert(src.At(sx, sy)).(color.NRGBA)
					a := uint64(c.A)
					sumA += a
					sumR += uint64(c.R) * a
					sumG += uint64(c.G) * a
					sumB += uint64(c.B) * a
					count++
				}
			}
			if count == 0 || sumA == 0 {
				continue // fully transparent
			}
			dst.SetNRGBA(x, y, color.NRGBA{
				R: uint8(sumR / sumA),
				G: uint8(sumG / sumA),
				B: uint8(sumB / sumA),
				A: uint8(sumA / count),
			})
		}
	}
	return dst
}
