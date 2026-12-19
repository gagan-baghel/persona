package nodekit

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// makeSyntheticScreen builds a deterministic realistic photographic+UI screen so PNG cannot trivially LZ-collapse it
// and JPEG Q85 beats PNG cleanly on large frames, matching real desktop screenshots.
func makeSyntheticScreen(w, h int, seed uint8) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	state := uint32(seed)*2654435761 + 0x9e3779b9
	for y := 0; y < h; y++ {
		off := y * img.Stride
		for x := 0; x < w; x++ {
			// xorshift32 for subtle photographic grain that defeats PNG deflate while JPEG compresses smoothly.
			state ^= state << 13
			state ^= state >> 17
			state ^= state << 5
			grain := uint8(state & 0x0f)
			r := uint8((x*255/max(w, 1) + int(grain)) & 0xff)
			g := uint8((y*255/max(h, 1) + int((state>>4)&0x0f)) & 0xff)
			b := uint8((((x + y) * 127 / max(w+h, 1)) + int((state>>8)&0x0f)) & 0xff)
			img.Pix[off+0] = r
			img.Pix[off+1] = g
			img.Pix[off+2] = b
			img.Pix[off+3] = 0xff
			off += 4
		}
	}
	return img
}

func encodePNGBytes(t testing.TB, img image.Image, level png.CompressionLevel) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: level}).Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func decodeProtoImage(t testing.TB, im *proto.Image) (image.Image, string) {
	t.Helper()
	if im == nil {
		t.Fatal("expected non-nil proto.Image")
	}
	raw, err := base64.StdEncoding.DecodeString(im.Data)
	if err != nil {
		t.Fatalf("base64 decode: %v", err)
	}
	decoded, format, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("image decode: %v", err)
	}
	return decoded, format
}

func TestScreenshotFromBytesAndFileBackwardCompat(t *testing.T) {
	// Missing / empty file returns nil.
	if got := ScreenshotImage(filepath.Join(t.TempDir(), "missing.png")); got != nil {
		t.Fatalf("missing file: %+v", got)
	}
	if got := ScreenshotFromBytes(nil); got != nil {
		t.Fatalf("nil bytes: %+v", got)
	}

	// Large opaque textured PNG converts to smaller JPEG via zero-copy opaque path.
	big := makeSyntheticScreen(640, 360, 1)
	bigPNG := encodePNGBytes(t, big, png.DefaultCompression)
	p := filepath.Join(t.TempDir(), "big.png")
	if err := os.WriteFile(p, bigPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	gotFile := ScreenshotImage(p)
	gotMem := ScreenshotFromBytes(bigPNG)
	if gotFile == nil || gotMem == nil {
		t.Fatal("expected encoded images")
	}
	if gotFile.Mime != "image/jpeg" || gotMem.Mime != "image/jpeg" {
		t.Fatalf("expected jpeg compression for textured PNG: file=%s mem=%s", gotFile.Mime, gotMem.Mime)
	}
	if gotFile.Data != gotMem.Data || gotFile.Width != 640 || gotFile.Height != 360 {
		t.Fatalf("file vs mem mismatch: %dx%d", gotFile.Width, gotFile.Height)
	}

	// Transparent pixels are composited on white when converted to JPEG.
	trans := makeSyntheticScreen(320, 200, 2)
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			trans.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 0})
		}
	}
	transPNG := encodePNGBytes(t, trans, png.DefaultCompression)
	gotTrans := ScreenshotFromBytes(transPNG)
	dec, format := decodeProtoImage(t, gotTrans)
	if format != "jpeg" {
		t.Fatalf("expected jpeg for large transparent screenshot, got %s", format)
	}
	r, g, b, _ := dec.At(4, 4).RGBA()
	if r>>8 < 245 || g>>8 < 245 || b>>8 < 245 {
		t.Fatalf("expected transparent corner matted on white, got rgb=(%d,%d,%d)", r>>8, g>>8, b>>8)
	}

	// YCbCr (already JPEG) passes through opaque fast path cleanly.
	var jbuf bytes.Buffer
	if err := jpeg.Encode(&jbuf, big, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	gotJPG := ScreenshotFromBytes(jbuf.Bytes())
	if gotJPG == nil || gotJPG.Width != 640 || gotJPG.Height != 360 || gotJPG.Mime != "image/jpeg" {
		t.Fatalf("unexpected jpeg roundtrip: %+v", gotJPG)
	}

	// Non-image bytes fall back to passthrough without error.
	weird := []byte("not-a-valid-image-payload")
	gotWeird := ScreenshotFromBytes(weird)
	if gotWeird == nil || gotWeird.Data != base64.StdEncoding.EncodeToString(weird) {
		t.Fatalf("expected raw passthrough: %+v", gotWeird)
	}
}

func BenchmarkScreenshotEncode(b *testing.B) {
	opaque := makeSyntheticScreen(1920, 1080, 1)
	opaquePNG := encodePNGBytes(b, opaque, png.BestSpeed)

	b.Run("Opaque1080pFromBytes", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(opaquePNG)))
		for i := 0; i < b.N; i++ {
			if im := ScreenshotFromBytes(opaquePNG); im == nil {
				b.Fatal("nil image")
			}
		}
	})

	b.Run("Opaque1080pEncodeOnly", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if im := EncodeImage(opaque, nil); im == nil {
				b.Fatal("nil image")
			}
		}
	})
}
