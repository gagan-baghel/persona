package lookmedia_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image/color"
	"testing"

	"github.com/nwverse/persona/server/internal/lookmedia"
)

func putTestLE24(b []byte, v int) {
	b[0], b[1], b[2] = byte(v), byte(v>>8), byte(v>>16)
}

func wrapTestWEBP(body []byte) []byte {
	var out bytes.Buffer
	out.WriteString("RIFF")
	var sz [4]byte
	binary.LittleEndian.PutUint32(sz[:], uint32(4+len(body)))
	out.Write(sz[:])
	out.WriteString("WEBP")
	out.Write(body)
	return out.Bytes()
}

func makeVP8LHeaderOnly(w, h int) []byte {
	hdr := uint32(w-1) | (uint32(h-1) << 14) | (1 << 28)
	out := make([]byte, 6)
	out[0] = 0x2F
	binary.LittleEndian.PutUint32(out[1:5], hdr)
	return out
}

func makeVP8HeaderOnly(w, h int) []byte {
	return []byte{
		0x30, 0x00, 0x00, // keyframe, version 0, show_frame=1, first_part_size=1
		0x9d, 0x01, 0x2a, // VP8 keyframe sync code
		byte(w), byte(w >> 8),
		byte(h), byte(h >> 8),
		0x00, 0x00,
	}
}

func makeExtendedStillWebP(vp8xW, vp8xH int, imageTag string, imagePayload []byte) []byte {
	var body bytes.Buffer
	var vp8x [10]byte
	vp8x[0] = 0x10 // alpha flag, non-animated
	putTestLE24(vp8x[4:7], vp8xW-1)
	putTestLE24(vp8x[7:10], vp8xH-1)
	body.Write(makeRIFFChunk("VP8X", vp8x[:]))
	body.Write(makeRIFFChunk(imageTag, imagePayload))
	return wrapTestWEBP(body.Bytes())
}

func makeSingleFrameAnimatedWebP(canvasW, canvasH, anmfW, anmfH int, imageTag string, imagePayload []byte) []byte {
	var body bytes.Buffer
	var vp8x [10]byte
	vp8x[0] = 0x12 // animation + alpha
	putTestLE24(vp8x[4:7], canvasW-1)
	putTestLE24(vp8x[7:10], canvasH-1)
	body.Write(makeRIFFChunk("VP8X", vp8x[:]))

	var anim [6]byte
	body.Write(makeRIFFChunk("ANIM", anim[:]))

	var hdr [16]byte
	putTestLE24(hdr[6:9], anmfW-1)
	putTestLE24(hdr[9:12], anmfH-1)
	putTestLE24(hdr[12:15], 120)
	var anmf bytes.Buffer
	anmf.Write(hdr[:])
	anmf.Write(makeRIFFChunk(imageTag, imagePayload))
	body.Write(makeRIFFChunk("ANMF", anmf.Bytes()))
	return wrapTestWEBP(body.Bytes())
}

func TestDecodeWebPRefusesBitstreamDimensionMismatchAndPixelBomb(t *testing.T) {
	t.Run("animated_anmf_vp8l_exceeds_max_canvas_pixels", func(t *testing.T) {
		raw := makeSingleFrameAnimatedWebP(64, 64, 64, 64, "VP8L", makeVP8LHeaderOnly(7000, 7000))
		if _, err := lookmedia.Decode(raw); !errors.Is(err, lookmedia.ErrTooManyPixels) {
			t.Fatalf("animated VP8L pixel bomb: got %v, want ErrTooManyPixels", err)
		}
	})

	t.Run("animated_anmf_vp8_exceeds_max_canvas_pixels", func(t *testing.T) {
		raw := makeSingleFrameAnimatedWebP(64, 64, 64, 64, "VP8 ", makeVP8HeaderOnly(7000, 7000))
		if _, err := lookmedia.Decode(raw); !errors.Is(err, lookmedia.ErrTooManyPixels) {
			t.Fatalf("animated VP8 pixel bomb: got %v, want ErrTooManyPixels", err)
		}
	})

	t.Run("animated_anmf_vp8l_dimension_mismatch", func(t *testing.T) {
		raw := makeSingleFrameAnimatedWebP(64, 64, 64, 64, "VP8L", encodeSolidVP8L(128, 128, color.NRGBA{200, 50, 50, 255}))
		if _, err := lookmedia.Decode(raw); !errors.Is(err, lookmedia.ErrNotImage) {
			t.Fatalf("animated VP8L mismatch: got %v, want ErrNotImage", err)
		}
	})

	t.Run("still_vp8x_vp8l_exceeds_max_canvas_pixels", func(t *testing.T) {
		raw := makeExtendedStillWebP(64, 64, "VP8L", makeVP8LHeaderOnly(7000, 7000))
		if _, err := lookmedia.Decode(raw); !errors.Is(err, lookmedia.ErrTooManyPixels) {
			t.Fatalf("still VP8X VP8L pixel bomb: got %v, want ErrTooManyPixels", err)
		}
	})

	t.Run("still_vp8x_vp8_exceeds_max_canvas_pixels", func(t *testing.T) {
		raw := makeExtendedStillWebP(64, 64, "VP8 ", makeVP8HeaderOnly(7000, 7000))
		if _, err := lookmedia.Decode(raw); !errors.Is(err, lookmedia.ErrTooManyPixels) {
			t.Fatalf("still VP8X VP8 pixel bomb: got %v, want ErrTooManyPixels", err)
		}
	})

	t.Run("still_vp8x_vp8l_dimension_mismatch", func(t *testing.T) {
		raw := makeExtendedStillWebP(64, 64, "VP8L", encodeSolidVP8L(128, 128, color.NRGBA{50, 200, 50, 255}))
		if _, err := lookmedia.Decode(raw); !errors.Is(err, lookmedia.ErrNotImage) {
			t.Fatalf("still VP8X VP8L mismatch: got %v, want ErrNotImage", err)
		}
	})

	t.Run("still_vp8x_matching_dimensions_succeeds", func(t *testing.T) {
		raw := makeExtendedStillWebP(80, 80, "VP8L", encodeSolidVP8L(80, 80, color.NRGBA{30, 90, 210, 255}))
		anim, err := lookmedia.Decode(raw)
		if err != nil {
			t.Fatalf("valid still VP8X: %v", err)
		}
		if anim.Width() != 80 || anim.Height() != 80 || len(anim.Frames()) != 1 {
			t.Fatalf("got %dx%d (%d frames), want 80x80 (1 frame)", anim.Width(), anim.Height(), len(anim.Frames()))
		}
		if got := anim.Frames()[0].Image().RGBAAt(10, 10); got != (color.RGBA{30, 90, 210, 255}) {
			t.Fatalf("pixel = %v, want blue", got)
		}
	})

	t.Run("animated_small_subframe_below_min_side_succeeds", func(t *testing.T) {
		raw := makeAnimatedWebP(80, 80, color.NRGBA{0, 0, 0, 0}, []testWebPFrame{
			{x: 0, y: 0, w: 80, h: 80, delayMS: 120, noBlend: true, col: color.NRGBA{20, 40, 200, 255}},
			{x: 10, y: 10, w: 16, h: 16, delayMS: 120, noBlend: true, col: color.NRGBA{200, 40, 20, 255}},
		})
		anim, err := lookmedia.Decode(raw)
		if err != nil {
			t.Fatalf("valid animated WebP with small subframe: %v", err)
		}
		if len(anim.Frames()) != 2 {
			t.Fatalf("frames = %d, want 2", len(anim.Frames()))
		}
		if got := anim.Frames()[1].Image().RGBAAt(15, 15); got != (color.RGBA{200, 40, 20, 255}) {
			t.Fatalf("subframe pixel = %v, want red", got)
		}
	})
}

func makeVP8XChunk(flags byte, w, h int) []byte {
	var vp8x [10]byte
	vp8x[0] = flags
	putTestLE24(vp8x[4:7], w-1)
	putTestLE24(vp8x[7:10], h-1)
	return makeRIFFChunk("VP8X", vp8x[:])
}

func makeANMFChunk(x, y, w, h, delayMS int, imageTag string, imagePayload []byte) []byte {
	var hdr [16]byte
	putTestLE24(hdr[0:3], x/2)
	putTestLE24(hdr[3:6], y/2)
	putTestLE24(hdr[6:9], w-1)
	putTestLE24(hdr[9:12], h-1)
	putTestLE24(hdr[12:15], delayMS)
	var anmf bytes.Buffer
	anmf.Write(hdr[:])
	anmf.Write(makeRIFFChunk(imageTag, imagePayload))
	return makeRIFFChunk("ANMF", anmf.Bytes())
}

func TestDecodeWebPRefusesDuplicateAndMisplacedVP8X(t *testing.T) {
	t.Run("duplicate_vp8x_expands_canvas_past_source_pixel_budget", func(t *testing.T) {
		var body bytes.Buffer
		body.Write(makeVP8XChunk(0x12, 64, 64))
		var anim [6]byte
		body.Write(makeRIFFChunk("ANIM", anim[:]))
		framePayload := encodeSolidVP8L(2, 2, color.NRGBA{20, 40, 200, 255})
		for range 10 {
			body.Write(makeANMFChunk(0, 0, 2, 2, 100, "VP8L", framePayload))
		}
		// 10 * 4500 * 4500 = 202,500,000 > MaxSourcePixels (200,000,000), while 4500*4500 <= MaxCanvasPixels.
		body.Write(makeVP8XChunk(0x12, 4500, 4500))
		raw := wrapTestWEBP(body.Bytes())
		if decoded, err := lookmedia.Decode(raw); !errors.Is(err, lookmedia.ErrNotImage) {
			t.Fatalf("duplicate VP8X budget bypass: decoded=%v err=%v, want ErrNotImage", decoded != nil, err)
		}
	})

	t.Run("duplicate_vp8x_changes_canvas_dimensions", func(t *testing.T) {
		var body bytes.Buffer
		body.Write(makeVP8XChunk(0x12, 64, 64))
		var anim [6]byte
		body.Write(makeRIFFChunk("ANIM", anim[:]))
		framePayload := encodeSolidVP8L(16, 16, color.NRGBA{20, 40, 200, 255})
		body.Write(makeANMFChunk(0, 0, 16, 16, 120, "VP8L", framePayload))
		body.Write(makeANMFChunk(0, 0, 16, 16, 120, "VP8L", framePayload))
		body.Write(makeVP8XChunk(0x12, 128, 128))
		raw := wrapTestWEBP(body.Bytes())
		if decoded, err := lookmedia.Decode(raw); !errors.Is(err, lookmedia.ErrNotImage) {
			t.Fatalf("duplicate VP8X canvas change: decoded=%v err=%v, want ErrNotImage", decoded != nil, err)
		}
	})

	t.Run("duplicate_vp8x_shrinks_canvas_below_frame_bounds", func(t *testing.T) {
		var body bytes.Buffer
		body.Write(makeVP8XChunk(0x12, 128, 128))
		var anim [6]byte
		body.Write(makeRIFFChunk("ANIM", anim[:]))
		framePayload := encodeSolidVP8L(64, 64, color.NRGBA{200, 40, 20, 255})
		body.Write(makeANMFChunk(64, 64, 64, 64, 120, "VP8L", framePayload))
		body.Write(makeVP8XChunk(0x12, 64, 64))
		raw := wrapTestWEBP(body.Bytes())
		if decoded, err := lookmedia.Decode(raw); !errors.Is(err, lookmedia.ErrNotImage) {
			t.Fatalf("duplicate VP8X shrink: decoded=%v err=%v, want ErrNotImage", decoded != nil, err)
		}
	})

	t.Run("misplaced_vp8x_after_image_chunk", func(t *testing.T) {
		var body bytes.Buffer
		body.Write(makeRIFFChunk("VP8L", encodeSolidVP8L(64, 64, color.NRGBA{30, 90, 210, 255})))
		body.Write(makeVP8XChunk(0x10, 64, 64))
		raw := wrapTestWEBP(body.Bytes())
		if decoded, err := lookmedia.Decode(raw); !errors.Is(err, lookmedia.ErrNotImage) {
			t.Fatalf("misplaced VP8X after VP8L: decoded=%v err=%v, want ErrNotImage", decoded != nil, err)
		}
	})
}
