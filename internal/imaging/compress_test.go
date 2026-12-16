package imaging

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"math/rand"
	"testing"
)

func encodePNG(t *testing.T, width int, height int, noisy bool) []byte {
	t.Helper()
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	source := rand.New(rand.NewSource(int64(width*height + 7)))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			if noisy {
				canvas.Set(x, y, color.RGBA{R: uint8(source.Intn(256)), G: uint8(source.Intn(256)), B: uint8(source.Intn(256)), A: 255})
				continue
			}
			canvas.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 120, A: 255})
		}
	}
	buffer := &bytes.Buffer{}
	if err := png.Encode(buffer, canvas); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buffer.Bytes()
}

func TestCompressLimitsDimensionAndBuildsThumbnail(t *testing.T) {
	source := encodePNG(t, 3000, 1500, true)
	result, err := Compress(source, Options{MaxDimension: 2048, ThumbSize: 320, RecompressOver: 1})
	if err != nil {
		t.Fatalf("compress: %v", err)
	}
	if result.MIME != MIMEJPEG {
		t.Fatalf("mime = %s, want %s", result.MIME, MIMEJPEG)
	}
	if len(result.Image) >= len(source) {
		t.Fatalf("compressed size %d is not smaller than %d", len(result.Image), len(source))
	}
	if result.Width != 2048 || result.Height != 1024 {
		t.Fatalf("size = %dx%d, want 2048x1024", result.Width, result.Height)
	}
	if len(result.Thumb) == 0 || result.ThumbMIME != MIMEJPEG {
		t.Fatalf("thumbnail missing: %+v", result)
	}
	if result.ThumbWidth != 320 || result.ThumbHeight != 160 {
		t.Fatalf("thumbnail size = %dx%d, want 320x160", result.ThumbWidth, result.ThumbHeight)
	}
	if _, format, err := image.DecodeConfig(bytes.NewReader(result.Image)); err != nil || format != "jpeg" {
		t.Fatalf("stored image format = %s err = %v, want jpeg", format, err)
	}
}

func TestCompressKeepsSmallImageUntouched(t *testing.T) {
	source := encodePNG(t, 120, 60, false)
	result, err := Compress(source, Options{MaxDimension: 2048, ThumbSize: 320})
	if err != nil {
		t.Fatalf("compress: %v", err)
	}
	if !bytes.Equal(result.Image, source) {
		t.Fatal("small image was re-encoded")
	}
	if result.MIME != MIMEPNG {
		t.Fatalf("mime = %s, want %s", result.MIME, MIMEPNG)
	}
	if result.Width != 120 || result.Height != 60 {
		t.Fatalf("size = %dx%d, want 120x60", result.Width, result.Height)
	}
}

func TestCompressRecompressesHeavyImage(t *testing.T) {
	source := encodePNG(t, 1500, 900, true)
	result, err := Compress(source, Options{MaxDimension: 2048, ThumbSize: 320, RecompressOver: int64(len(source) / 2)})
	if err != nil {
		t.Fatalf("compress: %v", err)
	}
	if result.MIME != MIMEJPEG {
		t.Fatalf("mime = %s, want %s", result.MIME, MIMEJPEG)
	}
	if len(result.Image) >= len(source) {
		t.Fatalf("compressed size %d is not smaller than %d", len(result.Image), len(source))
	}
}

func TestCompressKeepsSmallerOriginalEncoding(t *testing.T) {
	source := encodePNG(t, 3000, 1500, false)
	result, err := Compress(source, Options{MaxDimension: 2048, ThumbSize: 320, RecompressOver: 1})
	if err != nil {
		t.Fatalf("compress: %v", err)
	}
	if len(result.Image) > len(source) {
		t.Fatalf("result %d is bigger than the source %d", len(result.Image), len(source))
	}
	if len(result.Thumb) == 0 {
		t.Fatal("thumbnail missing")
	}
}

func TestCompressKeepsAnimatedGIF(t *testing.T) {
	palette := color.Palette{color.White, color.Black}
	frame := image.NewPaletted(image.Rect(0, 0, 40, 40), palette)
	buffer := &bytes.Buffer{}
	if err := gif.Encode(buffer, frame, nil); err != nil {
		t.Fatalf("encode gif: %v", err)
	}
	source := buffer.Bytes()
	result, err := Compress(source, Options{MaxDimension: 2048, ThumbSize: 320, RecompressOver: 1})
	if err != nil {
		t.Fatalf("compress: %v", err)
	}
	if result.MIME != MIMEGIF || !bytes.Equal(result.Image, source) {
		t.Fatalf("gif was re-encoded: mime = %s, changed = %t", result.MIME, !bytes.Equal(result.Image, source))
	}
	if len(result.Thumb) == 0 {
		t.Fatal("gif thumbnail missing")
	}
}

func TestCompressRejectsBrokenAndHugeImages(t *testing.T) {
	if _, err := Compress([]byte("not an image"), Options{MaxDimension: 2048, ThumbSize: 320}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("broken image error = %v, want ErrUnsupported", err)
	}
	if _, err := Compress(encodePNG(t, MaxSourceDimension+1, 1, false), Options{MaxDimension: 2048, ThumbSize: 320}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("huge image error = %v, want ErrTooLarge", err)
	}
}
