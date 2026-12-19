package nodecmd

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"

	_ "golang.org/x/image/webp"
)

// jpegDigest reproduces a quality-85 JPEG upload for the companion's exact media
// check. Only the queued source bytes cross stdin. No transcript paths are opened.
func jpegDigest(args []string, in io.Reader, out io.Writer) error {
	const maxBytes = 8 << 20
	src, err := io.ReadAll(io.LimitReader(in, maxBytes+1))
	if err != nil {
		return err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(src))
	if err != nil || len(src) > maxBytes || len(args) != 1 || args[0] != "image/"+format ||
		(format != "png" && format != "webp" && format != "jpeg") ||
		cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 2000 || cfg.Height > 2000 {
		return errors.New("unsupported JPEG source")
	}
	img, _, err := image.Decode(bytes.NewReader(src))
	if err != nil {
		return err
	}
	// Match imageDigest in queued-inputs.ts, including the MIME separator.
	h := sha256.New()
	io.WriteString(h, "image/jpeg\x00")
	enc := base64.NewEncoder(base64.StdEncoding, h)
	if err := jpeg.Encode(enc, img, &jpeg.Options{Quality: 85}); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%x", h.Sum(nil))
	return err
}
