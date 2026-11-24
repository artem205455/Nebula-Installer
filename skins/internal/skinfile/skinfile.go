// Package skinfile validates one skin exactly as docs/CONTRACT-SKINS.md §4
// requires, and returns the canonical bytes that are stored.
//
// The file that reaches the disk is never the file that was uploaded: the image
// is decoded and encoded again, so a metadata chunk, a comment or a byte after
// the end of the image does not survive an upload. The digest is the digest of
// those canonical bytes, and that is the name the row and the file share.
package skinfile

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"strings"
)

// What §4 allows.
const (
	// MaxBytes is the largest a skin may be, before and after the re-encode.
	MaxBytes = 65536
	// ModelClassic and ModelSlim are the two models the API accepts.
	ModelClassic = "classic"
	ModelSlim    = "slim"
)

// The PNG signature, which is the first eight bytes of every PNG file.
var pngSignature = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

// Refusals of §4 and §6.5. The handler maps them to the contract's codes:
// ErrSlim to slim_not_transparent, ErrTooLarge to too_large, and the rest to
// invalid_skin.
var (
	// ErrNotPNG is a file that is not a PNG, whatever its Content-Type says.
	ErrNotPNG = errors.New("skinfile: the file is not a PNG")
	// ErrTooLarge is a skin larger than 65536 bytes.
	ErrTooLarge = errors.New("skinfile: the PNG is larger than 65536 bytes")
	// ErrDimensions is a PNG that is not 64×64 and not 64×32.
	ErrDimensions = errors.New("skinfile: the PNG is not 64×64 or 64×32")
	// ErrModel is a model that is neither classic nor slim.
	ErrModel = errors.New("skinfile: the model is not classic or slim")
	// ErrSlim is a slim skin whose arm strip is not transparent.
	ErrSlim = errors.New("skinfile: a slim skin needs a transparent arm strip")
)

// Image is one validated skin: the canonical PNG, its digest, its size and the
// model the uploader declared.
type Image struct {
	// PNG is the canonical re-encode, and is what is written to disk.
	PNG []byte
	// SHA256 is the digest of PNG.
	SHA256 [32]byte
	// Width and Height are the dimensions of the decoded image.
	Width  int
	Height int
	// Model is classic or slim.
	Model string
}

// Validate decodes, checks and re-encodes one uploaded file. It never trusts
// the declared Content-Type, the declared size or the model alone.
func Validate(raw []byte, model string) (Image, error) {
	model = strings.ToLower(strings.TrimSpace(model))
	if model != ModelClassic && model != ModelSlim {
		return Image{}, ErrModel
	}
	if len(raw) > MaxBytes {
		return Image{}, ErrTooLarge
	}
	if len(raw) < len(pngSignature) || !bytes.Equal(raw[:len(pngSignature)], pngSignature) {
		return Image{}, ErrNotPNG
	}

	// DecodeConfig reads the header only, so a huge image is refused before
	// its pixels are allocated.
	config, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return Image{}, fmt.Errorf("%w: %v", ErrNotPNG, err)
	}
	if config.Format != "png" {
		return Image{}, fmt.Errorf("%w: the format is %q", ErrNotPNG, config.Format)
	}
	if !validSize(config.Width, config.Height) {
		return Image{}, fmt.Errorf("%w: the image is %dx%d", ErrDimensions, config.Width, config.Height)
	}

	decoded, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return Image{}, fmt.Errorf("%w: %v", ErrNotPNG, err)
	}
	bounds := decoded.Bounds()
	if !validSize(bounds.Dx(), bounds.Dy()) {
		return Image{}, fmt.Errorf("%w: the image is %dx%d", ErrDimensions, bounds.Dx(), bounds.Dy())
	}

	pixels := toNRGBA(decoded)
	if model == ModelSlim && !slimArmStrip(pixels) {
		return Image{}, ErrSlim
	}

	var canonical bytes.Buffer
	if err := png.Encode(&canonical, pixels); err != nil {
		return Image{}, fmt.Errorf("skinfile: re-encode the PNG: %w", err)
	}
	if canonical.Len() > MaxBytes {
		return Image{}, ErrTooLarge
	}
	out := canonical.Bytes()
	return Image{
		PNG:    out,
		SHA256: sha256.Sum256(out),
		Width:  bounds.Dx(),
		Height: bounds.Dy(),
		Model:  model,
	}, nil
}

// validSize reports whether the dimensions are the ones §4 allows.
func validSize(width, height int) bool {
	return (width == 64 && height == 64) || (width == 64 && height == 32)
}

// toNRGBA is the decoded image as non-premultiplied pixels, so the re-encode
// writes one canonical form whatever the uploader's encoder produced.
func toNRGBA(decoded image.Image) *image.NRGBA {
	if pixels, ok := decoded.(*image.NRGBA); ok {
		return pixels
	}
	bounds := decoded.Bounds()
	pixels := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(pixels, pixels.Bounds(), decoded, bounds.Min, draw.Src)
	return pixels
}

// slimArmStrip reports whether the arm strip of the 64×64 layout is fully
// transparent, which is what makes a skin slim (§4).
func slimArmStrip(pixels *image.NRGBA) bool {
	for y := 20; y <= 31; y++ {
		for x := 54; x <= 55; x++ {
			if pixels.NRGBAAt(x, y).A != 0 {
				return false
			}
		}
	}
	return true
}
