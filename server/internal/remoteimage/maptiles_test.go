package remoteimage

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"testing"
)

// The map tiles route's profile (#20774, docs/extensions/extensions.md "Base map"): https only, tiles drawn at 256 px
// and kept as PNG even when opaque (JPEG would blur a map's lettering), a paletted tile staying paletted (small).

func TestMapTilesKeepTilesAsPNG(t *testing.T) {
	pal := image.NewPaletted(image.Rect(0, 0, 256, 256), color.Palette{color.White, color.RGBA{0xf2, 0x9b, 0x38, 0xff}})
	pal.SetColorIndex(10, 10, 1)
	var tile bytes.Buffer
	if err := png.Encode(&tile, pal); err != nil {
		t.Fatal(err)
	}
	r := newRigOf(t, MapTiles, map[string]string{"tiles.test": publicIP}, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		if req.URL.Path == "/big.png" {
			_, _ = w.Write(pngBytes(t, 512, 512, false))
			return
		}
		_, _ = w.Write(tile.Bytes())
	})
	if _, err := r.f.GetIn(t.Context(), "hub", "m202612", "http://tiles.test/3/6/3.png", 256); code(err) != CodeBadURL {
		t.Fatalf("an http source: %v, want %s", err, CodeBadURL)
	}
	img, err := r.f.GetIn(t.Context(), "hub", "m202612", "https://tiles.test/3/6/3.png", 256)
	if err != nil || img.Type != "image/png" || img.Width != 256 || img.Height != 256 {
		t.Fatalf("an opaque tile: %+v, %v; want a 256 px PNG", img, err)
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(img.Data)); err != nil {
		t.Fatal(err)
	} else if _, ok := cfg.ColorModel.(color.Palette); !ok {
		t.Fatalf("a paletted tile came back as %T", cfg.ColorModel)
	}
	img, err = r.f.GetIn(t.Context(), "hub", "m202612", "https://tiles.test/big.png", 256)
	if err != nil || img.Type != "image/png" || img.Width != 256 {
		t.Fatalf("a larger opaque tile: %+v, %v; want a 256 px PNG", img, err)
	}
}
