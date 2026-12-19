package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/remoteimage"
)

// The base map's source (#20774): spec/fixtures/map-tiles/descriptors.json pins what manager.json's map_tiles makes of
// GET /api/v1/map-tiles, which the web reads too (web/src/lib/map-tiles.test.ts).
func TestMapTilesFromManagerJSON(t *testing.T) {
	raw, err := os.ReadFile("../../../spec/fixtures/map-tiles/descriptors.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []struct {
			Name  string `json:"name"`
			Input struct {
				Config json.RawMessage `json:"config"`
				Lang   string          `json:"lang"`
			} `json:"input"`
			Expected struct {
				Source   string           `json:"source"`
				MapTiles extwire.MapTiles `json:"map_tiles"`
				Refused  bool             `json:"refused"`
			} `json:"expected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range doc.Cases {
		t.Run(c.Name, func(t *testing.T) {
			var cfg Config // as manager.json's section reads
			if err := json.Unmarshal([]byte(`{"map_tiles":`+string(c.Input.Config)+`}`), &cfg); err != nil {
				t.Fatal(err)
			}
			src, why := mapTileSourceOf(cfg.MapTiles)
			if (why != "") != c.Expected.Refused {
				t.Fatalf("refused %q, want refused %v", why, c.Expected.Refused)
			}
			if src.template != c.Expected.Source {
				t.Fatalf("source %q, want %q", src.template, c.Expected.Source)
			}
			if got := src.wire(i18n.Lang(c.Input.Lang)); !reflect.DeepEqual(got, c.Expected.MapTiles) {
				t.Fatalf("answer %+v, want %+v", got, c.Expected.MapTiles)
			}
		})
	}
}

// A source's address of a tile, and the tiles a path may name.
func TestMapTileSourceTiles(t *testing.T) {
	src, _ := mapTileSourceOf(mapTilesConfig{})
	if got := src.address(10, 857, 418); got != "https://webrd01.is.autonavi.com/appmaptile?lang=zh_cn&size=1&scale=1&style=8&x=857&y=418&z=10" {
		t.Fatalf("address %q", got)
	}
	for _, c := range []struct {
		z, x, y string
		ok      bool
	}{
		{"3", "0", "0", true}, {"3", "7", "7", true}, {"18", "262143", "262143", true},
		{"3", "8", "0", false}, {"3", "0", "8", false}, // past the zoom's last tile
		{"2", "0", "0", false}, {"19", "0", "0", false}, // zooms AMap has no tiles for
		{"03", "1", "1", true}, {"3", "+1", "1", false}, {"3", "-1", "1", false}, {"3", "1.0", "1", false},
		{"3", "", "1", false}, {"3", "1e2", "1", false}, {"3", "12345678", "1", false},
	} {
		if _, _, _, ok := src.tile(c.z, c.x, c.y); ok != c.ok {
			t.Errorf("%s/%s/%s: %v, want %v", c.z, c.x, c.y, ok, c.ok)
		}
	}
}

func tilePNG() []byte {
	img := image.NewPaletted(image.Rect(0, 0, 256, 256), color.Palette{color.White, color.Black})
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// The routes: the user's own devices get the source and its tiles, fetched for the whole hub and kept a month at
// most; an extension, a missing tile and a switched-off base map get none.
func TestMapTilesRoutes(t *testing.T) {
	h := newTestManager(t)
	mux := h.routes()
	var mu sync.Mutex
	var asked []string
	h.mapTiles.now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }
	h.mapTiles.get = func(_ context.Context, caller, sub, addr string, size int) (*remoteimage.Image, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, fmt.Sprintf("%s %s %s %d", caller, sub, addr, size))
		if strings.Contains(addr, "x=1&") {
			return nil, &remoteimage.Error{Code: remoteimage.CodeRateLimited, Status: http.StatusTooManyRequests, RetryAfter: 1500 * time.Millisecond}
		}
		return &remoteimage.Image{Type: "image/png", Data: tilePNG(), Width: 256, Height: 256}, nil
	}
	phone := deviceToken("phone", roleFull)
	watch := deviceToken("watch", "answer")
	get := func(token, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept-Language", "en")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}

	w := get(phone, "/api/v1/map-tiles")
	var tiles extwire.MapTiles
	if err := json.Unmarshal(w.Body.Bytes(), &tiles); w.Code != 200 || err != nil || tiles.Coords != extwire.MapTileCoordsGcj02 ||
		!strings.HasPrefix(tiles.Tiles, "/api/v1/map-tiles/{z}/{x}/{y}?v=") || tiles.Attribution == "" {
		t.Fatalf("the source: %d %s", w.Code, w.Body)
	}
	tile := strings.NewReplacer("{z}", "3", "{x}", "6", "{y}", "3").Replace(tiles.Tiles)
	w = get(phone, tile)
	hd := w.Header()
	if w.Code != 200 || hd.Get("Content-Type") != "image/png" || hd.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(hd.Get("Content-Security-Policy"), "sandbox") || hd.Get("Cache-Control") != "private, max-age=604800" {
		t.Fatalf("a tile: %d %v", w.Code, hd)
	}
	if want := "hub m202612 https://webrd01.is.autonavi.com/appmaptile?lang=zh_cn&size=1&scale=1&style=8&x=6&y=3&z=3 256"; len(asked) != 1 || asked[0] != want {
		t.Fatalf("fetched %q, want %q", asked, want)
	}
	if w = get(phone, "/api/v1/map-tiles/3/1/3"); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "2" {
		t.Fatalf("over the hub's limit: %d %v", w.Code, w.Header())
	}
	for _, path := range []string{"/api/v1/map-tiles/2/0/0", "/api/v1/map-tiles/3/8/0", "/api/v1/map-tiles/3/x/0"} {
		if w = get(phone, path); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", path, w.Code)
		}
	}
	for _, path := range []string{"/api/v1/map-tiles", tile} {
		if w = get(watch, path); w.Code != http.StatusForbidden {
			t.Errorf("a watch's %s: %d, want 403", path, w.Code)
		}
	}
	if len(asked) != 2 {
		t.Fatalf("fetched %q: refused paths fetched nothing", asked)
	}

	h.mapTiles.src = mapTileSource{} // map_tiles.url ""
	if w = get(phone, "/api/v1/map-tiles"); w.Code != 200 || strings.TrimSpace(w.Body.String()) != "{}" {
		t.Fatalf("switched off: %d %s", w.Code, w.Body)
	}
	if w = get(phone, tile); w.Code != http.StatusNotFound {
		t.Fatalf("a tile switched off: %d", w.Code)
	}
}
