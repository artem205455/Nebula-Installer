package skinfile

import (
	"bytes"
	"crypto/sha256"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

// encode builds one PNG of the given size, with a visible pixel everywhere and
// an optional painter that changes some pixels.
func encode(t *testing.T, width, height int, paint func(*image.NRGBA)) []byte {
	t.Helper()
	pixels := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			pixels.SetNRGBA(x, y, color.NRGBA{
				R: uint8(x * 3), G: uint8(y * 3), B: 0x40, A: 0xff,
			})
		}
	}
	if paint != nil {
		paint(pixels)
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, pixels); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buffer.Bytes()
}

// clearArmStrip makes a skin slim: the arm strip of the 64×64 layout is fully
// transparent.
func clearArmStrip(pixels *image.NRGBA) {
	for y := 20; y <= 31; y++ {
		for x := 54; x <= 55; x++ {
			pixels.SetNRGBA(x, y, color.NRGBA{})
		}
	}
}

func TestValidateAccepts64x64(t *testing.T) {
	skin, err := Validate(encode(t, 64, 64, nil), ModelClassic)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if skin.Width != 64 || skin.Height != 64 || skin.Model != ModelClassic {
		t.Fatalf("unexpected skin: %dx%d %q", skin.Width, skin.Height, skin.Model)
	}
	decoded, err := png.Decode(bytes.NewReader(skin.PNG))
	if err != nil {
		t.Fatalf("the canonical PNG does not decode: %v", err)
	}
	if decoded.Bounds().Dx() != 64 || decoded.Bounds().Dy() != 64 {
		t.Fatalf("the canonical PNG is %v", decoded.Bounds())
	}
	if skin.SHA256 != sha256.Sum256(skin.PNG) {
		t.Fatal("SHA256 is not the digest of the canonical PNG")
	}
}

func TestValidateAccepts64x32(t *testing.T) {
	skin, err := Validate(encode(t, 64, 32, nil), ModelClassic)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if skin.Width != 64 || skin.Height != 32 {
		t.Fatalf("unexpected skin: %dx%d", skin.Width, skin.Height)
	}
}

// TestValidateSlimNeedsATransparentStrip is rule §4 of the model: classic
// accepts the strip, slim requires it empty.
func TestValidateSlimNeedsATransparentStrip(t *testing.T) {
	opaque := encode(t, 64, 64, nil)
	if _, err := Validate(opaque, ModelSlim); err == nil {
		t.Fatal("a slim skin with an opaque arm strip must be refused")
	}
	if _, err := Validate(opaque, ModelClassic); err != nil {
		t.Fatalf("classic must accept the same skin: %v", err)
	}

	transparent := encode(t, 64, 64, clearArmStrip)
	slim, err := Validate(transparent, ModelSlim)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if slim.Model != ModelSlim {
		t.Fatalf("model = %q, want slim", slim.Model)
	}
	// The same skin is a valid classic skin too, which is what makes the
	// declared model the uploader's choice.
	if _, err := Validate(transparent, ModelClassic); err != nil {
		t.Fatalf("classic must accept a slim skin: %v", err)
	}

	// One opaque pixel in the strip is enough to refuse it.
	almost := encode(t, 64, 64, func(pixels *image.NRGBA) {
		clearArmStrip(pixels)
		pixels.SetNRGBA(55, 25, color.NRGBA{R: 0xff, A: 0xff})
	})
	if _, err := Validate(almost, ModelSlim); err == nil {
		t.Fatal("one opaque pixel in the arm strip must refuse a slim skin")
	}
}

func TestValidateRefusesTheWrongModel(t *testing.T) {
	skin := encode(t, 64, 64, nil)
	for _, model := range []string{"", "SLY", "slim2", "classic slim"} {
		if _, err := Validate(skin, model); err == nil {
			t.Fatalf("model %q must be refused", model)
		}
	}
	// The model is case-insensitive, because the query parameter is written by
	// hand.
	if _, err := Validate(skin, " Classic "); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestValidateRefusesTheWrongSize(t *testing.T) {
	for _, size := range [][2]int{{63, 64}, {65, 64}, {64, 63}, {64, 65}, {128, 128}, {32, 32}} {
		raw := encode(t, size[0], size[1], nil)
		if _, err := Validate(raw, ModelClassic); err == nil {
			t.Fatalf("%dx%d must be refused", size[0], size[1])
		}
	}
}

// TestValidateRefusesAFileThatIsNotPNG is rule §9.3 of the contract: a JPEG
// with a Content-Type of image/png never becomes a skin, because only the bytes
// are believed.
func TestValidateRefusesAFileThatIsNotPNG(t *testing.T) {
	var buffer bytes.Buffer
	pixels := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	if err := jpeg.Encode(&buffer, pixels, nil); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	if _, err := Validate(buffer.Bytes(), ModelClassic); err == nil {
		t.Fatal("a JPEG must be refused")
	}

	for _, bad := range [][]byte{
		nil,
		[]byte("not a PNG at all"),
		append([]byte{}, pngSignature...),
		append(append([]byte{}, pngSignature...), []byte("rubbish")...),
	} {
		if _, err := Validate(bad, ModelClassic); err == nil {
			t.Fatalf("%d bytes must be refused", len(bad))
		}
	}
}

func TestValidateRefusesALargeBody(t *testing.T) {
	// The size is refused before the pixels are decoded: a body of 65537 bytes
	// that starts with the signature never reaches the decoder.
	large := make([]byte, MaxBytes+1)
	copy(large, pngSignature)
	if _, err := Validate(large, ModelClassic); err == nil {
		t.Fatal("a body larger than 65536 bytes must be refused")
	}

	// A body of exactly the limit is still refused, but by its contents.
	exact := make([]byte, MaxBytes)
	copy(exact, pngSignature)
	if _, err := Validate(exact, ModelClassic); err == nil {
		t.Fatal("65536 bytes that are not a PNG must be refused")
	}
}

// TestValidateNormalisesTheContent is the rule §4 of the re-encode: metadata
// and anything after the image never reach the digest, so the same skin
// uploaded twice with different bytes is one file.
func TestValidateNormalisesTheContent(t *testing.T) {
	raw := encode(t, 64, 64, nil)
	first, err := Validate(raw, ModelClassic)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}

	// The same pixels, encoded with a trailing chunk of junk.
	padded := append(append([]byte{}, raw...), []byte("a comment after the image")...)
	second, err := Validate(padded, ModelClassic)
	if err != nil {
		t.Fatalf("Validate with trailing bytes: %v", err)
	}
	if first.SHA256 != second.SHA256 {
		t.Fatalf("the same skin has two digests: %x and %x", first.SHA256, second.SHA256)
	}
	if !bytes.Equal(first.PNG, second.PNG) {
		t.Fatal("the canonical bytes differ for the same skin")
	}

	// A different skin is a different digest.
	other, err := Validate(encode(t, 64, 64, clearArmStrip), ModelClassic)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if other.SHA256 == first.SHA256 {
		t.Fatal("two different skins have the same digest")
	}
}

// TestValidateRefusesATruncatedImage proves a header that promises pixels and
// a body that stops is refused rather than stored.
func TestValidateRefusesATruncatedImage(t *testing.T) {
	raw := encode(t, 64, 64, nil)
	truncated := raw[:len(raw)/2]
	if bytes.HasPrefix(truncated, pngSignature) {
		if _, err := Validate(truncated, ModelClassic); err == nil {
			t.Fatal("a truncated PNG must be refused")
		}
	}
	// The header alone carries the size, so the refusal is not a silent pass:
	// the header already promised 64×64 and the body stopped before its
	// pixels.
	config, format, err := image.DecodeConfig(bytes.NewReader(truncated))
	if err != nil {
		// A body cut before the header completed is refused even earlier.
		return
	}
	if config.Width != 64 || config.Height != 64 {
		t.Fatalf("the header promised %dx%d, want 64x64", config.Width, config.Height)
	}
	if strings.TrimSpace(format) != "png" {
		t.Fatalf("DecodeConfig answered %q, want png", format)
	}
}
