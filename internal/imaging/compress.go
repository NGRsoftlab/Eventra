package imaging

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"math"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	MIMEPNG  = "image/png"
	MIMEGIF  = "image/gif"
	MIMEWEBP = "image/webp"

	DefaultImageQuality = jpegQuality
	MaxSourceDimension  = 12000
)

var (
	ErrUnsupported = errors.New("imaging: unsupported image format")
	ErrTooLarge    = errors.New("imaging: source image is too large")
)

type Options struct {
	MaxDimension   int
	ThumbSize      int
	Quality        int
	RecompressOver int64
}

type Result struct {
	Image       []byte
	MIME        string
	Width       int
	Height      int
	Thumb       []byte
	ThumbMIME   string
	ThumbWidth  int
	ThumbHeight int
}

func Compress(data []byte, options Options) (Result, error) {
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Result{}, ErrUnsupported
	}
	if config.Width <= 0 || config.Height <= 0 {
		return Result{}, ErrEmpty
	}
	if config.Width > MaxSourceDimension || config.Height > MaxSourceDimension {
		return Result{}, ErrTooLarge
	}
	if options.Quality <= 0 {
		options.Quality = DefaultImageQuality
	}

	source, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Result{}, ErrUnsupported
	}
	bounds := source.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 {
		return Result{}, ErrEmpty
	}

	result := Result{
		Image:  data,
		MIME:   mimeOf(format),
		Width:  width,
		Height: height,
	}
	if options.ThumbSize > 0 {
		thumb, thumbWidth, thumbHeight, err := thumbnail(source, options.ThumbSize, options.Quality)
		if err != nil {
			return Result{}, err
		}
		result.Thumb = thumb
		result.ThumbMIME = MIMEJPEG
		result.ThumbWidth = thumbWidth
		result.ThumbHeight = thumbHeight
	}

	if format == "gif" {
		return result, nil
	}
	target := fitSize(width, height, options.MaxDimension)
	resized := target.X != width || target.Y != height
	heavy := options.RecompressOver > 0 && int64(len(data)) > options.RecompressOver
	if !resized && !heavy {
		return result, nil
	}
	encoded, err := encodeJPEG(source, target, options.Quality)
	if err != nil {
		return Result{}, err
	}
	if len(encoded) >= len(data) {
		return result, nil
	}
	result.Image = encoded
	result.MIME = MIMEJPEG
	result.Width = target.X
	result.Height = target.Y
	return result, nil
}

func thumbnail(source image.Image, maxSide int, quality int) ([]byte, int, int, error) {
	bounds := source.Bounds()
	target := fitSize(bounds.Dx(), bounds.Dy(), maxSide)
	encoded, err := encodeJPEG(source, target, quality)
	if err != nil {
		return nil, 0, 0, err
	}
	return encoded, target.X, target.Y, nil
}

func encodeJPEG(source image.Image, size image.Point, quality int) ([]byte, error) {
	target := image.NewRGBA(image.Rect(0, 0, size.X, size.Y))
	draw.Draw(target, target.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	if size == source.Bounds().Size() {
		draw.Draw(target, target.Bounds(), source, source.Bounds().Min, draw.Over)
	} else {
		xdraw.CatmullRom.Scale(target, target.Bounds(), source, source.Bounds(), xdraw.Over, nil)
	}
	buffer := &bytes.Buffer{}
	if err := jpeg.Encode(buffer, target, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func fitSize(width int, height int, maxSide int) image.Point {
	if maxSide <= 0 || (width <= maxSide && height <= maxSide) {
		return image.Point{X: width, Y: height}
	}
	scale := math.Min(float64(maxSide)/float64(width), float64(maxSide)/float64(height))
	targetWidth := int(math.Round(float64(width) * scale))
	targetHeight := int(math.Round(float64(height) * scale))
	if targetWidth < 1 {
		targetWidth = 1
	}
	if targetHeight < 1 {
		targetHeight = 1
	}
	return image.Point{X: targetWidth, Y: targetHeight}
}

func mimeOf(format string) string {
	switch format {
	case "jpeg":
		return MIMEJPEG
	case "png":
		return MIMEPNG
	case "gif":
		return MIMEGIF
	case "webp":
		return MIMEWEBP
	default:
		return MIMEJPEG
	}
}
