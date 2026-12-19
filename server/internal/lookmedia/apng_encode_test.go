package lookmedia_test

import (
	"image/color"
	"testing"

	"github.com/nwverse/persona/server/internal/lookmedia"
)

func TestEncodeAPNGMixedOpacityFramesRoundTrip(t *testing.T) {
	cases := []struct {
		name      string
		opaque0   bool
		opaque1   bool
		checkPix0 color.RGBA
		checkPix1 color.RGBA
	}{
		{
			name:      "opaque_then_transparent",
			opaque0:   true,
			opaque1:   false,
			checkPix0: color.RGBA{220, 40, 40, 255},
			checkPix1: color.RGBA{0, 0, 0, 0},
		},
		{
			name:      "transparent_then_opaque",
			opaque0:   false,
			opaque1:   true,
			checkPix0: color.RGBA{0, 0, 0, 0},
			checkPix1: color.RGBA{40, 200, 60, 255},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f0 := solidRGBA(72, 72, color.RGBA{220, 40, 40, 255})
			f1 := solidRGBA(72, 72, color.RGBA{40, 200, 60, 255})
			if !tc.opaque0 {
				f0.SetRGBA(0, 0, color.RGBA{0, 0, 0, 0})
				f0.SetRGBA(1, 0, color.RGBA{100, 20, 20, 128})
			}
			if !tc.opaque1 {
				f1.SetRGBA(0, 0, color.RGBA{0, 0, 0, 0})
				f1.SetRGBA(1, 0, color.RGBA{20, 100, 30, 128})
			}
			frames := []lookmedia.Frame{
				lookmedia.NewFrame(f0, 120),
				lookmedia.NewFrame(f1, 180),
			}

			raw, err := lookmedia.EncodeAPNG(frames)
			if err != nil {
				t.Fatalf("EncodeAPNG: %v", err)
			}
			anim, err := lookmedia.Decode(raw)
			if err != nil {
				t.Fatalf("Decode APNG: %v", err)
			}
			if len(anim.Frames()) != 2 {
				t.Fatalf("decoded %d frames, want 2", len(anim.Frames()))
			}
			if got := anim.Frames()[0].Image().RGBAAt(0, 0); got != tc.checkPix0 {
				t.Errorf("frame 0 (0,0) = %v, want %v", got, tc.checkPix0)
			}
			if got := anim.Frames()[1].Image().RGBAAt(0, 0); got != tc.checkPix1 {
				t.Errorf("frame 1 (0,0) = %v, want %v", got, tc.checkPix1)
			}
			if got := anim.Frames()[0].Image().RGBAAt(36, 36); got != (color.RGBA{220, 40, 40, 255}) {
				t.Errorf("frame 0 center = %v, want red", got)
			}
			if got := anim.Frames()[1].Image().RGBAAt(36, 36); got != (color.RGBA{40, 200, 60, 255}) {
				t.Errorf("frame 1 center = %v, want green", got)
			}

			dotRaw, count, _, err := lookmedia.EncodeDotAPNG(frames, lookmedia.MaxDotFileBytes)
			if err != nil {
				t.Fatalf("EncodeDotAPNG: %v", err)
			}
			if count != 2 {
				t.Fatalf("EncodeDotAPNG count = %d, want 2", count)
			}
			dotAnim, err := lookmedia.Decode(dotRaw)
			if err != nil {
				t.Fatalf("Decode EncodeDotAPNG output: %v", err)
			}
			if len(dotAnim.Frames()) != 2 {
				t.Fatalf("EncodeDotAPNG decoded %d frames, want 2", len(dotAnim.Frames()))
			}
			if got := dotAnim.Frames()[0].Image().RGBAAt(0, 0); got != tc.checkPix0 {
				t.Errorf("dot frame 0 (0,0) = %v, want %v", got, tc.checkPix0)
			}
			if got := dotAnim.Frames()[1].Image().RGBAAt(0, 0); got != tc.checkPix1 {
				t.Errorf("dot frame 1 (0,0) = %v, want %v", got, tc.checkPix1)
			}
		})
	}
}

func TestEncodeAPNGRejectsMismatchedFrameDimensions(t *testing.T) {
	f0 := solidRGBA(72, 72, color.RGBA{220, 40, 40, 255})
	f1 := solidRGBA(64, 64, color.RGBA{40, 200, 60, 255})
	if _, err := lookmedia.EncodeAPNG([]lookmedia.Frame{
		lookmedia.NewFrame(f0, 120),
		lookmedia.NewFrame(f1, 120),
	}); err == nil {
		t.Fatal("EncodeAPNG accepted mismatched frame dimensions, want error")
	}
}
