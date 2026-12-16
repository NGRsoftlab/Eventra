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

	xdraw "golang.org/x/image/draw"
)

const MIMEJPEG = "image/jpeg"

const jpegQuality = 85

var ErrEmpty = errors.New("imaging: image has no pixels")

func Square(data []byte, size int) ([]byte, string, error) {
	source, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", err
	}
	crop := squareCrop(source.Bounds())
	if crop.Dx() == 0 {
		return nil, "", ErrEmpty
	}
	side := size
	if crop.Dx() < side {
		side = crop.Dx()
	}

	target := image.NewRGBA(image.Rect(0, 0, side, side))
	draw.Draw(target, target.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	xdraw.CatmullRom.Scale(target, target.Bounds(), source, crop, xdraw.Over, nil)

	buffer := &bytes.Buffer{}
	if err := jpeg.Encode(buffer, target, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil, "", err
	}
	return buffer.Bytes(), MIMEJPEG, nil
}

func squareCrop(bounds image.Rectangle) image.Rectangle {
	side := bounds.Dx()
	if bounds.Dy() < side {
		side = bounds.Dy()
	}
	if side <= 0 {
		return image.Rectangle{}
	}
	offsetX := bounds.Min.X + (bounds.Dx()-side)/2
	offsetY := bounds.Min.Y + (bounds.Dy()-side)/2
	return image.Rect(offsetX, offsetY, offsetX+side, offsetY+side)
}
