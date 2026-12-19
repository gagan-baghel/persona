package connector

// Pictures in a read tool's answer (#8484, docs/protocol/connector-protocol.md "tools.call"): a connector can hand the
// model what it should look at (frames of a video, the pictures of a post) after the text. The hub holds each to what
// every model it serves takes, and leaves out the rest with a line that says so: a broken or oversized picture sent to
// a model can fail every later turn of the conversation.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/image/draw"
	"golang.org/x/image/webp"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/imageorient"
	"github.com/nwverse/persona/server/internal/proto"
)

// ToolImage is one picture of a read tool's answer (tools.call's images): base64 data, the type a hint only (the
// bytes say it), and a caption of one line said before it.
type ToolImage struct {
	Mime    string `json:"mime,omitempty"`
	Data    string `json:"data"`
	Caption string `json:"caption,omitempty"`
}

// ToolAnswer is a read tool's answer with its pictures and out-of-band views (ImageTools).
type ToolAnswer struct {
	Text   string
	Images []ToolImage
	Views  []wire.View
}

// ImageTools are ReadTools whose answers can carry pictures for the model: a connector program's (proc), or an
// in-process connector that has them. Not a capability of its own: a connector with tools that implements it is
// asked this way.
type ImageTools interface {
	ReadTools
	CallImages(ctx context.Context, name string, args json.RawMessage) (ToolAnswer, error)
}

// The limits of a tool's pictures, each one's and all of them together. 1 MiB keeps a picture whole in what the
// transcript keeps for the apps (transcript maxImageLen); 2000 pixels a side is the most Claude takes in a request
// with more than 20 pictures, which a conversation soon is; 4 MiB in all fits a source runtime's 8 MiB message with
// base64's third on top; 8 million pixels (about 11,000 tokens) keeps an answer well inside Claude Code's MCP output
// limit. Larger inputs up to ToolImageRawBytesMost are automatically downscaled and compressed to fit.
const (
	ToolImagesMost       = 16
	ToolImageBytesMost   = 1 << 20
	ToolImageSideMost    = 2000
	ToolImagesBytesMost  = 4 << 20
	ToolImagesPixelsMost = 8_000_000
	// ToolImageRawBytesMost is the raw encoded size cap accepted before refusing to decode and downscale.
	ToolImageRawBytesMost = 10 << 20
	// ToolImageCaptionMost is how much of a caption's first line is kept (runes).
	ToolImageCaptionMost = 200
)

// Decompression-bomb and per-call resize work guards applied before full pixel decoding.
const (
	toolImageRawSideMost      = 16384
	toolImageRawPixelsMost    = int64(64_000_000)
	toolImageFitMost          = ToolImagesMost             // cap decode+resize operations per ToolResult
	toolImageFitRawPixelsMost = 2 * toolImageRawPixelsMost // cap raw pixels decoded for resizing per ToolResult
	toolImageFitRejectedMost  = 3                          // stop resizing once 3 resized images exceed remaining byte budget
)

var toolImageJPEGQualities = []int{85, 75, 60, 45}

// Why a picture was left out, in the order the note says them.
const (
	leftTooMany   = "more than 16"
	leftTooBig    = "over 1 MiB"
	leftTooWide   = "over 2000 pixels a side"
	leftNotImage  = "not a whole JPEG, PNG or WebP"
	leftAllBytes  = "over 4 MiB in all"
	leftAllPixels = "over 8 million pixels in all"
)

var leftReasons = []string{leftTooMany, leftTooBig, leftTooWide, leftNotImage, leftAllBytes, leftAllPixels}

// toolImageTypes are the types a picture may be, as http.DetectContentType says them.
var toolImageTypes = []string{"image/jpeg", "image/png", "image/webp"}

// ToolResult is a read tool's answer as the model gets it: its text, then each picture that passes the limits, a line
// before each ("[image 1 of 2] its caption"). A picture over a limit is left out, and a line after the text says how
// many and why. Without pictures it is the text alone, as before.
func ToolResult(a ToolAnswer) proto.ToolResult {
	views := SanitizeToolViews(a.Views)
	if len(a.Images) == 0 {
		out := proto.TextResult(a.Text, false)
		out.ToolViews = views
		return out
	}
	type kept struct {
		data    []byte
		mime    string
		caption string
	}
	var keep []kept
	left := map[string]int{}
	bytesSoFar, pixelsSoFar := 0, 0
	fitAttempts, fitBytesRejected := 0, 0
	var fitRawPixels int64
	for _, img := range a.Images {
		if len(keep) >= ToolImagesMost {
			left[leftTooMany]++
			continue
		}
		data, mime, cfg, why := checkToolImageHeader(img)
		if why != "" {
			left[why]++
			continue
		}
		w, h := cfg.Width, cfg.Height
		needsFit := len(data) > ToolImageBytesMost || w > ToolImageSideMost || h > ToolImageSideMost
		if !needsFit {
			switch {
			case bytesSoFar+len(data) > ToolImagesBytesMost:
				why = leftAllBytes
			case pixelsSoFar+w*h > ToolImagesPixelsMost:
				why = leftAllPixels
			case !decodes(data):
				why = leftNotImage
			}
			if why != "" {
				left[why]++
				continue
			}
			bytesSoFar, pixelsSoFar = bytesSoFar+len(data), pixelsSoFar+w*h
			keep = append(keep, kept{data: data, mime: mime, caption: captionLine(img.Caption)})
			continue
		}

		// Check combined pixel, byte, and per-call resize work budgets before full decoding.
		// fitToolImageSize(w, h) has the same pixel area under EXIF 90/270-degree swaps.
		outW, outH := fitToolImageSize(w, h, ToolImageSideMost)
		rawPixels := int64(w) * int64(h)
		switch {
		case bytesSoFar >= ToolImagesBytesMost:
			why = leftAllBytes
		case pixelsSoFar+outW*outH > ToolImagesPixelsMost:
			why = leftAllPixels
		case fitBytesRejected >= toolImageFitRejectedMost:
			why = leftAllBytes
		case fitAttempts >= toolImageFitMost || fitRawPixels+rawPixels > toolImageFitRawPixelsMost:
			if w > ToolImageSideMost || h > ToolImageSideMost {
				why = leftTooWide
			} else {
				why = leftTooBig
			}
		}
		if why != "" {
			left[why]++
			continue
		}

		fitAttempts++
		fitRawPixels += rawPixels
		data, mime, w, h, why = fitToolImage(data, mime)
		if why != "" {
			left[why]++
			continue
		}
		switch {
		case bytesSoFar+len(data) > ToolImagesBytesMost:
			fitBytesRejected++
			why = leftAllBytes
		case pixelsSoFar+w*h > ToolImagesPixelsMost:
			why = leftAllPixels
		}
		if why != "" {
			left[why]++
			continue
		}
		bytesSoFar, pixelsSoFar = bytesSoFar+len(data), pixelsSoFar+w*h
		keep = append(keep, kept{data: data, mime: mime, caption: captionLine(img.Caption)})
	}
	text := a.Text
	if note := leftNote(left); note != "" {
		if strings.TrimSpace(text) != "" {
			text = strings.TrimRight(text, "\n") + "\n\n"
		}
		text += note
	}
	out := proto.TextResult(text, false)
	for i, k := range keep {
		line := fmt.Sprintf("[image %d of %d]", i+1, len(keep))
		if k.caption != "" {
			line += " " + k.caption
		}
		out.Content = append(out.Content, proto.Content{Type: "text", Text: line},
			proto.Content{Type: "image", Data: base64.StdEncoding.EncodeToString(k.data), MimeType: k.mime})
	}
	out.ToolViews = views
	return out
}

// checkToolImageHeader decodes base64 and validates MIME type, header dimensions, and decompression-bomb
// guards without decoding pixel buffers.
func checkToolImageHeader(img ToolImage) (data []byte, mime string, cfg image.Config, why string) {
	if base64.StdEncoding.DecodedLen(len(img.Data)) > ToolImageRawBytesMost+3 {
		return nil, "", image.Config{}, leftTooBig
	}
	data, err := base64.StdEncoding.DecodeString(img.Data)
	if err != nil || len(data) == 0 {
		return nil, "", image.Config{}, leftNotImage
	}
	if len(data) > ToolImageRawBytesMost {
		return nil, "", image.Config{}, leftTooBig
	}
	mime = http.DetectContentType(data)
	if !slices.Contains(toolImageTypes, mime) {
		return nil, "", image.Config{}, leftNotImage
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || format != strings.TrimPrefix(mime, "image/") {
		return nil, "", image.Config{}, leftNotImage
	}
	if cfg.Width > toolImageRawSideMost || cfg.Height > toolImageRawSideMost ||
		int64(cfg.Width)*int64(cfg.Height) > toolImageRawPixelsMost {
		return nil, "", image.Config{}, leftTooWide
	}
	if mime == "image/webp" {
		if why := checkWebPBitstream(data, cfg.Width, cfg.Height); why != "" {
			return nil, "", image.Config{}, why
		}
	}
	return data, mime, cfg, ""
}

// checkWebPBitstream enforces RFC 9649 leading WebP chunks ("VP8 ", "VP8L", or "VP8X") and, for
// extended (VP8X) WebP, verifies that the embedded VP8/VP8L frame header agrees with the VP8X canvas
// and stays within the decompression-bomb bounds before full decoding.
func checkWebPBitstream(data []byte, cfgW, cfgH int) string {
	if len(data) < 16 {
		return leftNotImage
	}
	switch string(data[12:16]) {
	case "VP8 ", "VP8L":
		return ""
	case "VP8X":
	default:
		return leftNotImage
	}
	riffSize := uint64(binary.LittleEndian.Uint32(data[4:8]))
	if riffSize < 4 {
		return leftNotImage
	}
	limit := len(data)
	if 8+riffSize < uint64(limit) {
		limit = 8 + int(riffSize)
	}
	for pos := 12; pos+8 <= limit; {
		tag := string(data[pos : pos+4])
		size := uint64(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
		if size > uint64(limit-(pos+8)) {
			return leftNotImage
		}
		end := pos + 8 + int(size)
		switch tag {
		case "VP8X":
			if pos != 12 || size != 10 || data[pos+8]&0x02 != 0 {
				return leftNotImage
			}
		case "VP8 ", "VP8L":
			chunk := data[pos:end]
			padded := len(chunk) + (len(chunk) & 1)
			var hdr [12]byte
			copy(hdr[0:4], "RIFF")
			binary.LittleEndian.PutUint32(hdr[4:8], uint32(4+padded))
			copy(hdr[8:12], "WEBP")
			var r io.Reader
			if len(chunk)&1 == 1 {
				r = io.MultiReader(bytes.NewReader(hdr[:]), bytes.NewReader(chunk), bytes.NewReader([]byte{0}))
			} else {
				r = io.MultiReader(bytes.NewReader(hdr[:]), bytes.NewReader(chunk))
			}
			bcfg, err := webp.DecodeConfig(r)
			if err != nil || bcfg.Width <= 0 || bcfg.Height <= 0 {
				return leftNotImage
			}
			if bcfg.Width > toolImageRawSideMost || bcfg.Height > toolImageRawSideMost ||
				int64(bcfg.Width)*int64(bcfg.Height) > toolImageRawPixelsMost {
				return leftTooWide
			}
			if bcfg.Width != cfgW || bcfg.Height != cfgH {
				return leftNotImage
			}
			return ""
		}
		pos = end + int(size&1)
	}
	return leftNotImage
}

// fitToolImage decodes an oversized picture, applies EXIF orientation for JPEG, scales proportionally to
// at most ToolImageSideMost on each side, and re-encodes to fit within ToolImageBytesMost.
func fitToolImage(data []byte, mime string) (out []byte, outMime string, w, h int, why string) {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", 0, 0, leftNotImage
	}
	if mime == "image/jpeg" {
		if o := imageorient.JPEG(bytes.NewReader(data), int64(len(data))); o >= 2 && o <= 8 {
			src = imageorient.Image{Image: src, Orientation: o}
		}
	}
	b := src.Bounds()
	w, h = b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, "", 0, 0, leftNotImage
	}
	opaque := isOpaqueImage(src)
	if w > ToolImageSideMost || h > ToolImageSideMost {
		nw, nh := fitToolImageSize(w, h, ToolImageSideMost)
		if opaque {
			dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
			draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
			// Pin alpha on scaled opaque images so CatmullRom rounding never turns an opaque PNG into RGBA.
			for i := 3; i < len(dst.Pix); i += 4 {
				dst.Pix[i] = 0xff
			}
			src = dst
		} else {
			dst := image.NewNRGBA(image.Rect(0, 0, nw, nh))
			draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
			src = dst
		}
		w, h = nw, nh
	}
	if !opaque {
		for _, level := range []png.CompressionLevel{png.DefaultCompression, png.BestCompression} {
			if encoded, ok := encodeToolPNG(src, level); ok {
				return encoded, "image/png", w, h, ""
			}
		}
		// Flatten onto white before JPEG fallback so drop-shadow screenshots do not get black halos.
		flat := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(flat, flat.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
		draw.Draw(flat, flat.Bounds(), src, src.Bounds().Min, draw.Over)
		src = flat
	} else if mime == "image/png" {
		if encoded, ok := encodeToolPNG(src, png.DefaultCompression); ok {
			return encoded, "image/png", w, h, ""
		}
	}
	for _, q := range toolImageJPEGQualities {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: q}); err != nil {
			return nil, "", 0, 0, leftNotImage
		}
		if buf.Len() <= ToolImageBytesMost {
			return buf.Bytes(), "image/jpeg", w, h, ""
		}
	}
	return nil, "", 0, 0, leftTooBig
}

func isOpaqueImage(img image.Image) bool {
	if o, ok := img.(interface{ Opaque() bool }); ok {
		return o.Opaque()
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a != 0xffff {
				return false
			}
		}
	}
	return true
}

func fitToolImageSize(w, h, limit int) (int, int) {
	if w <= limit && h <= limit {
		return w, h
	}
	if w >= h {
		return limit, max(1, int(int64(h)*int64(limit)/int64(w)))
	}
	return max(1, int(int64(w)*int64(limit)/int64(h))), limit
}

func encodeToolPNG(src image.Image, level png.CompressionLevel) ([]byte, bool) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: level}
	if err := enc.Encode(&buf, src); err != nil || buf.Len() > ToolImageBytesMost {
		return nil, false
	}
	return buf.Bytes(), true
}

// decodes says whether data decodes whole: a header that reads with a body cut short or broken is refused here, not
// by the model's provider in every later turn.
func decodes(data []byte) bool {
	_, _, err := image.Decode(bytes.NewReader(data))
	return err == nil
}

// captionLine is a caption as said before its picture: its first line, without control or format characters, cut to
// ToolImageCaptionMost runes.
func captionLine(s string) string {
	s, _, _ = strings.Cut(strings.ReplaceAll(s, "\r", "\n"), "\n")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > ToolImageCaptionMost {
		s = strings.TrimSpace(string(r[:ToolImageCaptionMost])) + "…"
	}
	return s
}

// leftNote is the line that says which pictures were left out and why ("" for none).
func leftNote(left map[string]int) string {
	var parts []string
	for _, why := range leftReasons {
		switch n := left[why]; {
		case n == 1:
			parts = append(parts, "1 image left out: "+why)
		case n > 1:
			parts = append(parts, fmt.Sprintf("%d images left out: %s", n, why))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "[" + strings.Join(parts, "; ") + "]"
}
