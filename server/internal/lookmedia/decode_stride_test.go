package lookmedia

import (
	"image"
	"image/color"
	"testing"
)

func TestToRGBAPreservesSubImageRowsAtOrigin(t *testing.T) {
	atlas := image.NewRGBA(image.Rect(0, 0, 128, 128))
	want := color.RGBA{40, 140, 220, 255}
	poison := color.RGBA{250, 10, 10, 255}
	for y := range 128 {
		for x := range 128 {
			if x < 64 && y < 64 {
				atlas.SetRGBA(x, y, want)
			} else {
				atlas.SetRGBA(x, y, poison)
			}
		}
	}

	sub := atlas.SubImage(image.Rect(0, 0, 64, 64)).(*image.RGBA)
	got := toRGBA(sub)
	for y := range 64 {
		for x := range 64 {
			if c := got.RGBAAt(x, y); c != want {
				t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, c, want)
			}
		}
	}
}
