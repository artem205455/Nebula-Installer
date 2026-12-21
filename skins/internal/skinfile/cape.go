package skinfile

// A cape is validated with the same care as a skin, and against its own size.
//
// A cape texture is 64×32, where the cape itself is the 10×16 block at the top
// left; the rest of the file is the second half of the vanilla layout. The
// canonical re-encode and the digest are the skin's own rules (§4), so one
// cape is named by one digest, a metadata chunk does not survive an upload, and
// the file the disk holds is never the file that was uploaded.

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/png"
)

// CapeMaxBytes is the largest a cape may be, before and after the re-encode:
// the same 64 KiB a skin may be.
const CapeMaxBytes = MaxBytes

// ErrCapeDimensions is a cape that is not 64×32.
var ErrCapeDimensions = errors.New("skinfile: a cape is 64x32")

// CapeImage is one validated cape: the canonical PNG, its digest and the size
// of the decoded image.
type CapeImage struct {
	// PNG is the canonical re-encode, and is what is written to disk.
	PNG []byte
	// SHA256 is the digest of PNG.
	SHA256 [32]byte
	// Width and Height are the dimensions of the decoded image.
	Width  int
	Height int
}

// ValidateCape decodes, checks and re-encodes one uploaded cape. It never
// trusts the declared Content-Type or the declared size.
func ValidateCape(raw []byte) (CapeImage, error) {
	if len(raw) > CapeMaxBytes {
		return CapeImage{}, ErrTooLarge
	}
	if len(raw) < len(pngSignature) || !bytes.Equal(raw[:len(pngSignature)], pngSignature) {
		return CapeImage{}, ErrNotPNG
	}

	// DecodeConfig reads the header only, so a huge image is refused before
	// its pixels are allocated.
	config, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return CapeImage{}, fmt.Errorf("%w: %v", ErrNotPNG, err)
	}
	if format != "png" {
		return CapeImage{}, fmt.Errorf("%w: the format is %q", ErrNotPNG, format)
	}
	if config.Width != 64 || config.Height != 32 {
		return CapeImage{}, fmt.Errorf("%w: the image is %dx%d", ErrCapeDimensions, config.Width, config.Height)
	}

	decoded, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return CapeImage{}, fmt.Errorf("%w: %v", ErrNotPNG, err)
	}
	bounds := decoded.Bounds()
	if bounds.Dx() != 64 || bounds.Dy() != 32 {
		return CapeImage{}, fmt.Errorf("%w: the image is %dx%d", ErrCapeDimensions, bounds.Dx(), bounds.Dy())
	}

	var canonical bytes.Buffer
	if err := png.Encode(&canonical, toNRGBA(decoded)); err != nil {
		return CapeImage{}, fmt.Errorf("skinfile: re-encode the cape: %w", err)
	}
	if canonical.Len() > CapeMaxBytes {
		return CapeImage{}, ErrTooLarge
	}
	out := canonical.Bytes()
	return CapeImage{
		PNG:    out,
		SHA256: sha256.Sum256(out),
		Width:  bounds.Dx(),
		Height: bounds.Dy(),
	}, nil
}
