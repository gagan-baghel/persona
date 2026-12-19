package connector

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// Pictures in a read tool's answer (#8484): the text first, then each picture that passes with a line before it, and
// a line after the text for the ones left out.

func jpegOf(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func pngOf(t *testing.T, w, h int, noise bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	if noise { // incompressible: as many bytes as pixels hold
		r := rand.New(rand.NewPCG(1, 2))
		for i := range img.Pix {
			img.Pix[i] = byte(r.UintN(256))
		}
	} else {
		img.Set(0, 0, color.White)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// webp1x1 is a 1×1 lossless WebP.
const webp1x1 = "UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA=="

func pic(data []byte, caption string) ToolImage {
	return ToolImage{Mime: "image/jpeg", Data: base64.StdEncoding.EncodeToString(data), Caption: caption}
}

// texts are the result's text blocks, images its image blocks' types.
func blocks(r proto.ToolResult) (texts, images []string) {
	for _, c := range r.Content {
		if c.Type == "image" {
			images = append(images, c.MimeType)
		} else {
			texts = append(texts, c.Text)
		}
	}
	return texts, images
}

func TestToolResultWithoutImagesIsTheText(t *testing.T) {
	if got := ToolResult(ToolAnswer{Text: "two posts"}); len(got.Content) != 1 || got.Content[0] != (proto.Content{Type: "text", Text: "two posts"}) || got.IsError {
		t.Fatalf("%+v", got)
	}
}

func TestToolResultOrdersTextCaptionsAndImages(t *testing.T) {
	a := ToolAnswer{Text: "a video of 0:42", Images: []ToolImage{pic(jpegOf(t, 64, 36), "00:01 the title"), pic(jpegOf(t, 64, 36), "")}}
	got := ToolResult(a)
	want := []proto.Content{{Type: "text", Text: "a video of 0:42"}, {Type: "text", Text: "[image 1 of 2] 00:01 the title"}, {Type: "image"},
		{Type: "text", Text: "[image 2 of 2]"}, {Type: "image"}}
	if len(got.Content) != len(want) {
		t.Fatalf("%d blocks: %+v", len(got.Content), got.Content)
	}
	for i, w := range want {
		c := got.Content[i]
		if c.Type != w.Type || w.Type == "text" && c.Text != w.Text {
			t.Errorf("block %d: %s %q, want %s %q", i, c.Type, c.Text, w.Type, w.Text)
		}
		if c.Type == "image" {
			if c.MimeType != "image/jpeg" || c.Data != a.Images[0].Data {
				t.Errorf("block %d: %s, %d bytes of base64", i, c.MimeType, len(c.Data))
			}
		}
	}
}

func TestToolResultLeavesOutWhatIsOverALimit(t *testing.T) {
	small := jpegOf(t, 32, 32)
	whole := jpegOf(t, 256, 256)
	many := make([]ToolImage, 17)
	for i := range many {
		many[i] = pic(small, "")
	}
	noise := pngOf(t, 420, 420, true) // about 0.7 MiB: six are over 4 MiB in all
	if len(noise) > ToolImageBytesMost || 6*len(noise) <= ToolImagesBytesMost || 5*len(noise) > ToolImagesBytesMost {
		t.Fatalf("a noise PNG of %d bytes does not make the case", len(noise))
	}
	heavy := make([]ToolImage, 6)
	for i := range heavy {
		heavy[i] = pic(noise, "")
	}
	big := pngOf(t, 2000, 1500, false) // 3 million pixels: the third is over 8 million in all
	for _, c := range []struct {
		name   string
		images []ToolImage
		kept   int
		note   string
	}{
		{"a 17th", many, 16, "[1 image left out: more than 16]"},
		{"over 1 MiB", []ToolImage{pic(small, ""), pic(bytes.Repeat([]byte{0xff}, ToolImageRawBytesMost+1), "")}, 1, "[1 image left out: over 1 MiB]"},
		{"over 2000 px a side", []ToolImage{pic(hugePNG(t, 16385, 1), ""), pic(hugePNG(t, 1, 16385), "")}, 0, "[2 images left out: over 2000 pixels a side]"},
		{"cut short", []ToolImage{pic(whole[:len(whole)/2], "")}, 0, "[1 image left out: not a whole JPEG, PNG or WebP]"},
		{"not an image", []ToolImage{pic([]byte("hello, not a picture"), "")}, 0, "[1 image left out: not a whole JPEG, PNG or WebP]"},
		{"not base64", []ToolImage{{Data: "not base64!"}}, 0, "[1 image left out: not a whole JPEG, PNG or WebP]"},
		{"a GIF", []ToolImage{pic([]byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"), "")}, 0, "[1 image left out: not a whole JPEG, PNG or WebP]"},
		{"over 4 MiB in all", heavy, 5, "[1 image left out: over 4 MiB in all]"},
		{"over 8 million pixels in all", []ToolImage{pic(big, ""), pic(big, ""), pic(big, ""), pic(small, "")}, 3, "[1 image left out: over 8 million pixels in all]"},
		{"two reasons, in order", []ToolImage{pic([]byte("x"), ""), pic(bytes.Repeat([]byte{1}, ToolImageRawBytesMost+1), ""), pic(small, "")}, 1,
			"[1 image left out: over 1 MiB; 1 image left out: not a whole JPEG, PNG or WebP]"},
	} {
		got := ToolResult(ToolAnswer{Text: "the post", Images: c.images})
		texts, images := blocks(got)
		if len(images) != c.kept {
			t.Errorf("%s: kept %d, want %d", c.name, len(images), c.kept)
		}
		if want := "the post\n\n" + c.note; texts[0] != want {
			t.Errorf("%s: text %q, want %q", c.name, texts[0], want)
		}
	}
}

// The type is the bytes', whatever the program said: a mislabelled picture goes as what it is.
func TestToolResultTypeIsTheBytes(t *testing.T) {
	webp, _ := base64.StdEncoding.DecodeString(webp1x1)
	got := ToolResult(ToolAnswer{Images: []ToolImage{pic(pngOf(t, 8, 8, false), ""), {Mime: "image/png", Data: webp1x1}, pic(jpegOf(t, 8, 8), "")}})
	if _, types := blocks(got); strings.Join(types, " ") != "image/png image/webp image/jpeg" {
		t.Fatalf("types %v (webp %d bytes)", types, len(webp))
	}
	// No text: the first block is empty, the lines and pictures follow.
	if got.Content[0].Text != "" || got.Content[1].Text != "[image 1 of 3]" {
		t.Fatalf("%+v", got.Content[:2])
	}
	if got := ToolResult(ToolAnswer{Images: []ToolImage{{Data: "AAAA"}}}); got.Content[0].Text != "[1 image left out: not a whole JPEG, PNG or WebP]" {
		t.Fatalf("all left out without text: %q", got.Content[0].Text)
	}
}

func TestCaptionLine(t *testing.T) {
	for in, want := range map[string]string{
		"  00:12 kitchen  ":         "00:12 kitchen",
		"first line\nsecond line":   "first line",
		"cr\rsecond":                "cr",
		"bell\a and ‮right-to-left": "bell and right-to-left",
		strings.Repeat("字", 250):    strings.Repeat("字", ToolImageCaptionMost) + "…",
	} {
		if got := captionLine(in); got != want {
			t.Errorf("captionLine(%q) = %q, want %q", in, got, want)
		}
	}
}

// imageFake is fake whose read tool answers with pictures.
type imageFake struct{ *fake }

func (f imageFake) CallImages(_ context.Context, name string, args json.RawMessage) (ToolAnswer, error) {
	return ToolAnswer{Text: "frames of " + name, Images: []ToolImage{{Mime: "image/png", Data: base64.StdEncoding.EncodeToString(pngOfSize(4)), Caption: "00:00"}}}, nil
}

func pngOfSize(n int) []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewGray(image.Rect(0, 0, n, n)))
	return b.Bytes()
}

// A connector with pictures answers the model with them; one without answers its text as before.
func TestRegistryCallsWithImages(t *testing.T) {
	ctx := context.Background()
	r := NewRegistry(nil)
	if err := r.Add(imageFake{&fake{id: "pics", status: Status{State: StateOK}}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(&fake{id: "words", status: Status{State: StateOK}}); err != nil {
		t.Fatal(err)
	}
	texts, images := blocks(r.Call(ctx, "pics_read", nil, nil))
	if strings.Join(texts, "|") != "frames of pics_read|[image 1 of 1] 00:00" || len(images) != 1 || images[0] != "image/png" {
		t.Fatalf("with pictures: %q %v", texts, images)
	}
	if got := r.Call(ctx, "words_read", json.RawMessage(`{}`), nil); len(got.Content) != 1 || got.Content[0].Text != "read {}" {
		t.Fatalf("without: %+v", got)
	}
}

// hugePNG builds a tiny valid PNG header declaring w x h pixels so bomb guards can be tested without allocating pixels.
func hugePNG(t *testing.T, w, h uint32) []byte {
	t.Helper()
	data := pngOf(t, 1, 1, false)
	binary.BigEndian.PutUint32(data[16:20], w)
	binary.BigEndian.PutUint32(data[20:24], h)
	binary.BigEndian.PutUint32(data[29:33], crc32.ChecksumIEEE(data[12:29]))
	return data
}

func opaqueScreenshotPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 245, 247, 250, 255
	}
	for y := h / 4; y < h/2; y++ {
		for x := w / 4; x < w/2; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 30, G: 100, B: 220, A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func withJPEGOrientation(jpg []byte, orientation uint16) []byte {
	var tiff bytes.Buffer
	tiff.WriteString("MM\x00\x2a")
	_ = binary.Write(&tiff, binary.BigEndian, uint32(8))
	_ = binary.Write(&tiff, binary.BigEndian, uint16(1))
	_ = binary.Write(&tiff, binary.BigEndian, []uint16{0x0112, 3})
	_ = binary.Write(&tiff, binary.BigEndian, uint32(1))
	_ = binary.Write(&tiff, binary.BigEndian, []uint16{orientation, 0})
	_ = binary.Write(&tiff, binary.BigEndian, uint32(0))
	body := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	seg := []byte{0xff, 0xe1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(body)+2))
	out := append([]byte{0xff, 0xd8}, seg...)
	out = append(out, body...)
	return append(out, jpg[2:]...)
}

// solidWebP builds a valid RFC 9649 lossless VP8L WebP for a solid w x h rectangle.
func solidWebP(w, h int, c color.NRGBA) []byte {
	vp8l := encodeTestSolidVP8L(w, h, c)
	return wrapTestWebP(makeTestRIFFChunk("VP8L", vp8l))
}

func encodeTestSolidVP8L(w, h int, c color.NRGBA) []byte {
	var bits []byte
	var cur byte
	nbits := 0
	put := func(val uint32, n int) {
		for range n {
			if (val & 1) != 0 {
				cur |= 1 << nbits
			}
			val >>= 1
			nbits++
			if nbits == 8 {
				bits = append(bits, cur)
				cur = 0
				nbits = 0
			}
		}
	}
	putSimple1 := func(sym byte) {
		put(1, 1)
		put(0, 1)
		put(1, 1)
		put(uint32(sym), 8)
	}
	put(0, 1) // no transforms
	put(0, 1) // no color cache
	put(0, 1) // no meta Huffman
	putSimple1(c.G)
	putSimple1(c.R)
	putSimple1(c.B)
	putSimple1(c.A)
	putSimple1(0)
	if nbits > 0 {
		bits = append(bits, cur)
	}
	hdr := uint32(w-1) | (uint32(h-1) << 14) | (1 << 28)
	out := make([]byte, 5+len(bits))
	out[0] = 0x2F
	binary.LittleEndian.PutUint32(out[1:5], hdr)
	copy(out[5:], bits)
	return out
}

func makeTestRIFFChunk(tag string, payload []byte) []byte {
	var buf bytes.Buffer
	buf.WriteString(tag)
	var sz [4]byte
	binary.LittleEndian.PutUint32(sz[:], uint32(len(payload)))
	buf.Write(sz[:])
	buf.Write(payload)
	if len(payload)&1 == 1 {
		buf.WriteByte(0)
	}
	return buf.Bytes()
}

func wrapTestWebP(body []byte) []byte {
	var out bytes.Buffer
	out.WriteString("RIFF")
	var sz [4]byte
	binary.LittleEndian.PutUint32(sz[:], uint32(4+len(body)))
	out.Write(sz[:])
	out.WriteString("WEBP")
	out.Write(body)
	return out.Bytes()
}

func makeTestVP8XWebP(canvasW, canvasH int, imageTag string, imagePayload []byte) []byte {
	var body bytes.Buffer
	var vp8x [10]byte
	vp8x[0] = 0x10 // alpha flag, non-animated
	vp8x[4], vp8x[5], vp8x[6] = byte(canvasW-1), byte((canvasW-1)>>8), byte((canvasW-1)>>16)
	vp8x[7], vp8x[8], vp8x[9] = byte(canvasH-1), byte((canvasH-1)>>8), byte((canvasH-1)>>16)
	body.Write(makeTestRIFFChunk("VP8X", vp8x[:]))
	body.Write(makeTestRIFFChunk(imageTag, imagePayload))
	return wrapTestWebP(body.Bytes())
}

func decodeResultImage(t *testing.T, r proto.ToolResult, idx int) ([]byte, string, image.Image) {
	t.Helper()
	seen := 0
	for _, c := range r.Content {
		if c.Type != "image" {
			continue
		}
		if seen == idx {
			raw, err := base64.StdEncoding.DecodeString(c.Data)
			if err != nil {
				t.Fatalf("image %d base64: %v", idx, err)
			}
			img, _, err := image.Decode(bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("image %d decode (%s, %d bytes): %v", idx, c.MimeType, len(raw), err)
			}
			return raw, c.MimeType, img
		}
		seen++
	}
	t.Fatalf("result has only %d images, want index %d", seen, idx)
	return nil, "", nil
}

func TestToolResultDownscalesRetinaPNGScreenshots(t *testing.T) {
	for _, tc := range []struct {
		name         string
		inW, inH     int
		wantW, wantH int
	}{
		{"macbook retina 2880x1800", 2880, 1800, 2000, 1250},
		{"4k retina 3840x2160", 3840, 2160, 2000, 1125},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := opaqueScreenshotPNG(t, tc.inW, tc.inH)
			res := ToolResult(ToolAnswer{Text: "screenshot", Images: []ToolImage{pic(raw, "screen")}})
			texts, images := blocks(res)
			if len(images) != 1 || texts[0] != "screenshot" {
				t.Fatalf("texts=%q images=%v", texts, images)
			}
			out, mime, img := decodeResultImage(t, res, 0)
			if mime != "image/png" {
				t.Fatalf("mime=%q, want image/png", mime)
			}
			if len(out) > ToolImageBytesMost {
				t.Fatalf("encoded size %d > %d", len(out), ToolImageBytesMost)
			}
			if b := img.Bounds(); b.Dx() != tc.wantW || b.Dy() != tc.wantH {
				t.Fatalf("got %dx%d, want %dx%d", b.Dx(), b.Dy(), tc.wantW, tc.wantH)
			}
		})
	}
}

func TestToolResultCompressesOversizedOpaquePNGToJPEG(t *testing.T) {
	// 1200x1000 opaque RGB noise PNG is ~3.6 MiB (> 1 MiB, <= 10 MiB); PNG stays > 1 MiB so JPEG ladder kicks in.
	img := image.NewRGBA(image.Rect(0, 0, 1200, 1000))
	rng := rand.New(rand.NewPCG(7, 11))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i] = byte(rng.UintN(256))
		img.Pix[i+1] = byte(rng.UintN(256))
		img.Pix[i+2] = byte(rng.UintN(256))
		img.Pix[i+3] = 255
	}
	var raw bytes.Buffer
	if err := png.Encode(&raw, img); err != nil {
		t.Fatal(err)
	}
	if raw.Len() <= ToolImageBytesMost || raw.Len() > ToolImageRawBytesMost {
		t.Fatalf("fixture size %d not in (1 MiB, 10 MiB]", raw.Len())
	}
	res := ToolResult(ToolAnswer{Text: "noisy png", Images: []ToolImage{pic(raw.Bytes(), "")}})
	texts, images := blocks(res)
	if len(images) != 1 || texts[0] != "noisy png" {
		t.Fatalf("texts=%q images=%v", texts, images)
	}
	out, mime, decoded := decodeResultImage(t, res, 0)
	if mime != "image/jpeg" {
		t.Fatalf("mime=%q, want image/jpeg", mime)
	}
	if len(out) > ToolImageBytesMost {
		t.Fatalf("encoded size %d > %d", len(out), ToolImageBytesMost)
	}
	if b := decoded.Bounds(); b.Dx() != 1200 || b.Dy() != 1000 {
		t.Fatalf("got %dx%d, want 1200x1000", b.Dx(), b.Dy())
	}
}

func TestToolResultTransparentOversizedPNG(t *testing.T) {
	t.Run("keeps alpha PNG when compressed fits 1 MiB", func(t *testing.T) {
		img := image.NewNRGBA(image.Rect(0, 0, 2400, 1200))
		for y := 200; y < 1000; y++ {
			for x := 400; x < 2000; x++ {
				img.SetNRGBA(x, y, color.NRGBA{R: 40, G: 120, B: 200, A: 255})
			}
		}
		// Leave outer margin transparent (A=0) and add a translucent drop-shadow border (A=128).
		for y := 1000; y < 1060; y++ {
			for x := 400; x < 2000; x++ {
				img.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 128})
			}
		}
		var raw bytes.Buffer
		if err := png.Encode(&raw, img); err != nil {
			t.Fatal(err)
		}
		res := ToolResult(ToolAnswer{Text: "window shot", Images: []ToolImage{pic(raw.Bytes(), "")}})
		out, mime, decoded := decodeResultImage(t, res, 0)
		if mime != "image/png" {
			t.Fatalf("mime=%q, want image/png", mime)
		}
		if len(out) > ToolImageBytesMost {
			t.Fatalf("size %d > %d", len(out), ToolImageBytesMost)
		}
		if b := decoded.Bounds(); b.Dx() != 2000 || b.Dy() != 1000 {
			t.Fatalf("got %dx%d, want 2000x1000", b.Dx(), b.Dy())
		}
		if _, _, _, a := decoded.At(5, 5).RGBA(); a != 0 {
			t.Fatalf("corner alpha = %d, want 0 (preserved transparency)", a)
		}
	})

	t.Run("flattens uncompressible transparent PNG onto white JPEG", func(t *testing.T) {
		img := image.NewNRGBA(image.Rect(0, 0, 1000, 1000))
		rng := rand.New(rand.NewPCG(19, 23))
		for i := range img.Pix {
			img.Pix[i] = byte(rng.UintN(256))
		}
		// Clear top-left 100x100 corner to fully transparent black (0,0,0,0) so white compositing is observable.
		for y := 0; y < 100; y++ {
			for x := 0; x < 100; x++ {
				img.SetNRGBA(x, y, color.NRGBA{0, 0, 0, 0})
			}
		}
		var raw bytes.Buffer
		if err := png.Encode(&raw, img); err != nil {
			t.Fatal(err)
		}
		if raw.Len() <= ToolImageBytesMost || raw.Len() > ToolImageRawBytesMost {
			t.Fatalf("fixture size %d not in (1 MiB, 10 MiB]", raw.Len())
		}
		res := ToolResult(ToolAnswer{Text: "heavy alpha", Images: []ToolImage{pic(raw.Bytes(), "")}})
		out, mime, decoded := decodeResultImage(t, res, 0)
		if mime != "image/jpeg" {
			t.Fatalf("mime=%q, want image/jpeg", mime)
		}
		if len(out) > ToolImageBytesMost {
			t.Fatalf("size %d > %d", len(out), ToolImageBytesMost)
		}
		r, g, b, _ := decoded.At(30, 30).RGBA()
		if r>>8 < 240 || g>>8 < 240 || b>>8 < 240 {
			t.Fatalf("transparent corner composited to rgb(%d,%d,%d), want near white", r>>8, g>>8, b>>8)
		}
	})
}

func TestToolResultWebPPassthroughAndDownscale(t *testing.T) {
	t.Run("small WebP passes through byte-identical", func(t *testing.T) {
		res := ToolResult(ToolAnswer{Text: "small webp", Images: []ToolImage{{Mime: "image/png", Data: webp1x1}}})
		if len(res.Content) != 3 || res.Content[2].MimeType != "image/webp" || res.Content[2].Data != webp1x1 {
			t.Fatalf("unexpected passthrough: %+v", res.Content)
		}
	})

	t.Run("oversized opaque WebP downscales to JPEG", func(t *testing.T) {
		raw := solidWebP(2400, 1200, color.NRGBA{R: 20, G: 140, B: 220, A: 255})
		res := ToolResult(ToolAnswer{Text: "big webp", Images: []ToolImage{pic(raw, "")}})
		out, mime, decoded := decodeResultImage(t, res, 0)
		if mime != "image/jpeg" {
			t.Fatalf("mime=%q, want image/jpeg", mime)
		}
		if len(out) > ToolImageBytesMost {
			t.Fatalf("size %d > %d", len(out), ToolImageBytesMost)
		}
		if b := decoded.Bounds(); b.Dx() != 2000 || b.Dy() != 1000 {
			t.Fatalf("got %dx%d, want 2000x1000", b.Dx(), b.Dy())
		}
	})

	t.Run("oversized transparent WebP downscales to PNG preserving alpha", func(t *testing.T) {
		raw := solidWebP(2400, 1200, color.NRGBA{R: 20, G: 140, B: 220, A: 128})
		res := ToolResult(ToolAnswer{Text: "alpha webp", Images: []ToolImage{pic(raw, "")}})
		out, mime, decoded := decodeResultImage(t, res, 0)
		if mime != "image/png" {
			t.Fatalf("mime=%q, want image/png", mime)
		}
		if len(out) > ToolImageBytesMost {
			t.Fatalf("size %d > %d", len(out), ToolImageBytesMost)
		}
		if b := decoded.Bounds(); b.Dx() != 2000 || b.Dy() != 1000 {
			t.Fatalf("got %dx%d, want 2000x1000", b.Dx(), b.Dy())
		}
		if _, _, _, a := decoded.At(100, 100).RGBA(); a>>8 >= 200 {
			t.Fatalf("alpha=%d, want preserved translucency", a>>8)
		}
	})

	t.Run("extended VP8X matching dimensions downscales cleanly", func(t *testing.T) {
		raw := makeTestVP8XWebP(2400, 1200, "VP8L", encodeTestSolidVP8L(2400, 1200, color.NRGBA{R: 10, G: 200, B: 50, A: 255}))
		res := ToolResult(ToolAnswer{Text: "vp8x webp", Images: []ToolImage{pic(raw, "")}})
		_, mime, decoded := decodeResultImage(t, res, 0)
		if mime != "image/jpeg" {
			t.Fatalf("mime=%q, want image/jpeg", mime)
		}
		if b := decoded.Bounds(); b.Dx() != 2000 || b.Dy() != 1000 {
			t.Fatalf("got %dx%d, want 2000x1000", b.Dx(), b.Dy())
		}
	})
}

func TestToolResultAppliesEXIFOrientationOnResize(t *testing.T) {
	// Raw 3000x2000 with red top-left corner; Orientation 6 rotates 90 deg clockwise to 2000x3000,
	// then scales to 1333x2000 with the red corner at the top-right.
	rawImg := image.NewRGBA(image.Rect(0, 0, 3000, 2000))
	for i := 0; i < len(rawImg.Pix); i += 4 {
		rawImg.Pix[i], rawImg.Pix[i+1], rawImg.Pix[i+2], rawImg.Pix[i+3] = 20, 40, 220, 255
	}
	for y := 0; y < 600; y++ {
		for x := 0; x < 600; x++ {
			rawImg.SetRGBA(x, y, color.RGBA{R: 235, G: 20, B: 20, A: 255})
		}
	}
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, rawImg, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	rotated := withJPEGOrientation(jpg.Bytes(), 6)

	res := ToolResult(ToolAnswer{Text: "rotated photo", Images: []ToolImage{pic(rotated, "")}})
	out, mime, decoded := decodeResultImage(t, res, 0)
	if mime != "image/jpeg" || len(out) > ToolImageBytesMost {
		t.Fatalf("mime=%q len=%d", mime, len(out))
	}
	if b := decoded.Bounds(); b.Dx() != 1333 || b.Dy() != 2000 {
		t.Fatalf("got %dx%d, want 1333x2000", b.Dx(), b.Dy())
	}
	trR, _, trB, _ := decoded.At(1200, 100).RGBA()
	if trR>>8 < 180 || trB>>8 > 80 {
		t.Fatalf("top-right pixel rgb=(%d,*,%d), want red after 90-deg CW EXIF upright", trR>>8, trB>>8)
	}
	tlR, _, tlB, _ := decoded.At(100, 100).RGBA()
	if tlB>>8 < 180 || tlR>>8 > 80 {
		t.Fatalf("top-left pixel rgb=(%d,*,%d), want blue after 90-deg CW EXIF upright", tlR>>8, tlB>>8)
	}
}

func TestToolResultDecompressionBombAndCompressionFailureGuards(t *testing.T) {
	// Truncated > 1 MiB JPEG: valid header, truncated payload padded past 1 MiB.
	validJPG := jpegOf(t, 256, 256)
	truncLargeJPG := append(append([]byte(nil), validJPG[:len(validJPG)/2]...), bytes.Repeat([]byte{0x00}, ToolImageBytesMost+1024)...)

	// Oversized GIF (> 1 MiB).
	largeGIF := append([]byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"), bytes.Repeat([]byte{0x00}, ToolImageBytesMost+1024)...)

	// WebP VP8X smuggled bombs: tiny VP8X canvas hiding oversized or mismatched VP8L bitstream,
	// and a leading unknown "VP8Z" chunk attempting to bypass VP8X inspection.
	vp8lBombHdr := make([]byte, 6)
	vp8lBombHdr[0] = 0x2F
	binary.LittleEndian.PutUint32(vp8lBombHdr[1:5], uint32(16384-1)|(uint32(16384-1)<<14)|(1<<28)) // 16384x16384 = 268M px
	vp8xPixelBomb := makeTestVP8XWebP(64, 64, "VP8L", vp8lBombHdr)
	vp8xMismatch := makeTestVP8XWebP(64, 64, "VP8L", encodeTestSolidVP8L(128, 128, color.NRGBA{10, 20, 30, 255}))
	var vp8zBody bytes.Buffer
	vp8zBody.Write(makeTestRIFFChunk("VP8Z", nil))
	var vp8x64 [10]byte
	vp8x64[0] = 0x10
	vp8x64[4], vp8x64[5], vp8x64[6] = byte(64-1), 0, 0
	vp8x64[7], vp8x64[8], vp8x64[9] = byte(64-1), 0, 0
	vp8zBody.Write(makeTestRIFFChunk("VP8X", vp8x64[:]))
	vp8zBody.Write(makeTestRIFFChunk("VP8L", vp8lBombHdr))
	vp8zLeadingBomb := wrapTestWebP(vp8zBody.Bytes())

	// Uncompressible 2000x2000 high-frequency random noise JPEG (> 1 MiB even at Q=45, raw <= 10 MiB).
	noiseImg := image.NewRGBA(image.Rect(0, 0, 2000, 2000))
	rng := rand.New(rand.NewPCG(42, 99))
	for i := 0; i < len(noiseImg.Pix); i += 4 {
		noiseImg.Pix[i] = byte(rng.UintN(256))
		noiseImg.Pix[i+1] = byte(rng.UintN(256))
		noiseImg.Pix[i+2] = byte(rng.UintN(256))
		noiseImg.Pix[i+3] = 255
	}
	var noiseJPG bytes.Buffer
	if err := jpeg.Encode(&noiseJPG, noiseImg, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	if noiseJPG.Len() <= ToolImageBytesMost || noiseJPG.Len() > ToolImageRawBytesMost {
		t.Fatalf("noise JPEG size %d not in (1 MiB, 10 MiB]", noiseJPG.Len())
	}

	for _, tc := range []struct {
		name string
		data []byte
		note string
	}{
		{"over 10 MiB raw", bytes.Repeat([]byte{0xff}, ToolImageRawBytesMost+1), "[1 image left out: over 1 MiB]"},
		{"side over 16384", hugePNG(t, 16385, 1), "[1 image left out: over 2000 pixels a side]"},
		{"pixels over 64M", hugePNG(t, 9000, 9000), "[1 image left out: over 2000 pixels a side]"},
		{"webp vp8x smuggled pixel bomb", vp8xPixelBomb, "[1 image left out: over 2000 pixels a side]"},
		{"webp vp8x dimension mismatch", vp8xMismatch, "[1 image left out: not a whole JPEG, PNG or WebP]"},
		{"webp unknown leading VP8Z chunk before VP8X bomb", vp8zLeadingBomb, "[1 image left out: not a whole JPEG, PNG or WebP]"},
		{"truncated over 1 MiB jpeg", truncLargeJPG, "[1 image left out: not a whole JPEG, PNG or WebP]"},
		{"oversized gif", largeGIF, "[1 image left out: not a whole JPEG, PNG or WebP]"},
		{"uncompressible noise fails Q=45", noiseJPG.Bytes(), "[1 image left out: over 1 MiB]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := ToolResult(ToolAnswer{Text: "check", Images: []ToolImage{pic(tc.data, "")}})
			texts, images := blocks(res)
			if len(images) != 0 {
				t.Fatalf("kept %d images, want 0", len(images))
			}
			if want := "check\n\n" + tc.note; texts[0] != want {
				t.Fatalf("text = %q, want %q", texts[0], want)
			}
		})
	}
}

func TestToolResultCountsPostResizeBudget(t *testing.T) {
	// Each 3840x2160 Retina screenshot downscales to 2000x1125 (2.25M pixels).
	// Three fit within the 8M pixel budget (6.75M <= 8M); a fourth pushes it to 9M and is left out.
	shot := opaqueScreenshotPNG(t, 3840, 2160)
	small := jpegOf(t, 32, 32)
	res := ToolResult(ToolAnswer{
		Text: "four retina shots",
		Images: []ToolImage{
			pic(shot, "1"),
			pic(shot, "2"),
			pic(shot, "3"),
			pic(shot, "4"),
			pic(small, "5"),
		},
	})
	texts, images := blocks(res)
	if len(images) != 4 {
		t.Fatalf("kept %d images, want 4 (3 downscaled Retina + 1 small); texts=%q", len(images), texts)
	}
	if want := "four retina shots\n\n[1 image left out: over 8 million pixels in all]"; texts[0] != want {
		t.Fatalf("text = %q, want %q", texts[0], want)
	}
}

type plainImage struct{ img image.Image }

func (p plainImage) ColorModel() color.Model { return p.img.ColorModel() }
func (p plainImage) Bounds() image.Rectangle { return p.img.Bounds() }
func (p plainImage) At(x, y int) color.Color { return p.img.At(x, y) }

func TestIsOpaqueImageFallback(t *testing.T) {
	opaque := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for i := 3; i < len(opaque.Pix); i += 4 {
		opaque.Pix[i] = 255
	}
	if !isOpaqueImage(plainImage{opaque}) {
		t.Fatal("expected opaque plainImage to report true")
	}
	opaque.SetNRGBA(2, 2, color.NRGBA{R: 10, G: 20, B: 30, A: 200})
	if isOpaqueImage(plainImage{opaque}) {
		t.Fatal("expected translucent plainImage to report false")
	}
}

func TestToolResultAppliesEXIFOrientationOnCompressionOnlyPath(t *testing.T) {
	// Raw 1600x1200 (<= 2000 px on both sides, so no downscaling) encoded at Q=100 with a noisy center
	// so raw size exceeds 1 MiB. Orientation 6 rotates 90 deg CW to upright 1200x1600, moving the
	// raw top-left red corner to upright top-right while keeping upright top-left blue.
	rawImg := image.NewRGBA(image.Rect(0, 0, 1600, 1200))
	for i := 0; i < len(rawImg.Pix); i += 4 {
		rawImg.Pix[i], rawImg.Pix[i+1], rawImg.Pix[i+2], rawImg.Pix[i+3] = 20, 40, 220, 255
	}
	rng := rand.New(rand.NewPCG(31, 37))
	for y := 350; y < 1150; y++ {
		for x := 350; x < 1550; x++ {
			rawImg.SetRGBA(x, y, color.RGBA{
				R: byte(rng.UintN(256)),
				G: byte(rng.UintN(256)),
				B: byte(rng.UintN(256)),
				A: 255,
			})
		}
	}
	for y := 0; y < 300; y++ {
		for x := 0; x < 300; x++ {
			rawImg.SetRGBA(x, y, color.RGBA{R: 235, G: 20, B: 20, A: 255})
		}
	}
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, rawImg, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	rotated := withJPEGOrientation(jpg.Bytes(), 6)
	if len(rotated) <= ToolImageBytesMost || len(rotated) > ToolImageRawBytesMost {
		t.Fatalf("fixture size %d not in (1 MiB, 10 MiB]", len(rotated))
	}

	res := ToolResult(ToolAnswer{Text: "exif compress only", Images: []ToolImage{pic(rotated, "")}})
	out, mime, decoded := decodeResultImage(t, res, 0)
	if mime != "image/jpeg" || len(out) > ToolImageBytesMost {
		t.Fatalf("mime=%q len=%d", mime, len(out))
	}
	if b := decoded.Bounds(); b.Dx() != 1200 || b.Dy() != 1600 {
		t.Fatalf("got %dx%d, want 1200x1600", b.Dx(), b.Dy())
	}
	trR, _, trB, _ := decoded.At(1050, 150).RGBA()
	if trR>>8 < 180 || trB>>8 > 80 {
		t.Fatalf("top-right pixel rgb=(%d,*,%d), want red after 90-deg CW EXIF upright", trR>>8, trB>>8)
	}
	tlR, _, tlB, _ := decoded.At(150, 150).RGBA()
	if tlB>>8 < 180 || tlR>>8 > 80 {
		t.Fatalf("top-left pixel rgb=(%d,*,%d), want blue after 90-deg CW EXIF upright", tlR>>8, tlB>>8)
	}
}

func TestToolResultShortCircuitsResizeWhenBudgetsExhausted(t *testing.T) {
	t.Run("pixel budget exhausted skips fitToolImage", func(t *testing.T) {
		// Two 2000x2000 fast-path PNGs fill the 8M pixel budget exactly.
		// Trailing 8000x8000 PNGs have valid IHDR headers and truncated IDAT bodies: if fitToolImage
		// ran, they would fail with leftNotImage instead of short-circuiting as leftAllPixels.
		full := pngOf(t, 2000, 2000, false)
		brokenOversized := hugePNG(t, 8000, 8000)
		imgs := []ToolImage{pic(full, ""), pic(full, "")}
		for range 50 {
			imgs = append(imgs, pic(brokenOversized, ""))
		}
		res := ToolResult(ToolAnswer{Text: "pixel cap", Images: imgs})
		texts, images := blocks(res)
		if len(images) != 2 {
			t.Fatalf("kept %d images, want 2", len(images))
		}
		if want := "pixel cap\n\n[50 images left out: over 8 million pixels in all]"; texts[0] != want {
			t.Fatalf("text = %q, want %q", texts[0], want)
		}
	})

	t.Run("near-full byte budget bounds trailing oversized PNG burst", func(t *testing.T) {
		// Four ~1018 KiB noisy 510x510 PNGs consume ~3.98 MiB (leaving ~24 KiB and only 1.04M pixels).
		// Three valid 2001x500 PNGs exceed the remaining ~24 KiB after resizing, exhausting
		// toolImageFitRejectedMost; 50 trailing broken-body 2001x500 PNGs must short-circuit as
		// leftAllBytes without decoding (otherwise they would report leftNotImage).
		filler := pngOf(t, 510, 510, true)
		if len(filler) > ToolImageBytesMost || 4*len(filler) > ToolImagesBytesMost || ToolImagesBytesMost-4*len(filler) > 64<<10 {
			t.Fatalf("filler PNG of %d bytes does not leave a tight <64 KiB byte margin", len(filler))
		}
		overImg := image.NewRGBA(image.Rect(0, 0, 2001, 500))
		rng := rand.New(rand.NewPCG(71, 73))
		for y := 0; y < 80; y++ {
			for x := 0; x < 2001; x++ {
				overImg.SetRGBA(x, y, color.RGBA{
					R: byte(rng.UintN(256)),
					G: byte(rng.UintN(256)),
					B: byte(rng.UintN(256)),
					A: 255,
				})
			}
		}
		for y := 80; y < 500; y++ {
			for x := 0; x < 2001; x++ {
				overImg.SetRGBA(x, y, color.RGBA{R: 200, G: 200, B: 200, A: 255})
			}
		}
		var overBuf bytes.Buffer
		if err := png.Encode(&overBuf, overImg); err != nil {
			t.Fatal(err)
		}
		brokenOver := hugePNG(t, 2001, 500)

		imgs := []ToolImage{pic(filler, ""), pic(filler, ""), pic(filler, ""), pic(filler, "")}
		for range toolImageFitRejectedMost {
			imgs = append(imgs, pic(overBuf.Bytes(), ""))
		}
		for range 50 {
			imgs = append(imgs, pic(brokenOver, ""))
		}
		res := ToolResult(ToolAnswer{Text: "byte cap", Images: imgs})
		texts, images := blocks(res)
		if len(images) != 4 {
			t.Fatalf("kept %d images, want 4", len(images))
		}
		if want := "byte cap\n\n[53 images left out: over 4 MiB in all]"; texts[0] != want {
			t.Fatalf("text = %q, want %q", texts[0], want)
		}
	})

	t.Run("per-call fitAttempts cap stops repeated oversized decode failures", func(t *testing.T) {
		broken := hugePNG(t, 2001, 1)
		var imgs []ToolImage
		for range toolImageFitMost + 5 {
			imgs = append(imgs, pic(broken, ""))
		}
		res := ToolResult(ToolAnswer{Text: "fit cap", Images: imgs})
		texts, images := blocks(res)
		if len(images) != 0 {
			t.Fatalf("kept %d images, want 0", len(images))
		}
		want := "fit cap\n\n[5 images left out: over 2000 pixels a side; 16 images left out: not a whole JPEG, PNG or WebP]"
		if texts[0] != want {
			t.Fatalf("text = %q, want %q", texts[0], want)
		}
	})
}
