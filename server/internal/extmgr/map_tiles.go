package extmgr

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/remoteimage"
)

// Map tiles (#20774, docs/extensions/extensions.md "Base map"): the base map the apps draw under an extension's map
// component. GET /api/v1/map-tiles says which tiles there are (extwire.MapTiles): their path on the hub, coordinate
// system, attribution in the caller's language and zoom range, or none. GET /api/v1/map-tiles/{z}/{x}/{y} answers one,
// fetched from the source manager.json's map_tiles names (AMap's by default, which takes no key) through remoteimage's
// MapTiles profile and kept in cache/map-tiles: the apps only ever talk to the hub. Full devices only, as the avatars:
// no extension scope opens it (it would be a way out past an extension's own network permissions).

// AMap's raster tiles: GCJ-02, with tiles from zoom 3 to 18 (blank ones outside it).
const (
	amapTiles   = "https://webrd01.is.autonavi.com/appmaptile?lang=zh_cn&size=1&scale=1&style=8&x={x}&y={y}&z={z}"
	amapMinZoom = 3
	amapMaxZoom = 18
)

const (
	// mapTileZoomMost is the highest zoom a source may name (as the schema's).
	mapTileZoomMost = 22
	// mapTileOwnMaxZoom is an own source's highest zoom when manager.json names none.
	mapTileOwnMaxZoom = 18
	// mapTileCacheMost is how many bytes of tiles are kept; the least recently used go first.
	mapTileCacheMost = 256 << 20
	// mapTilesCaller is who every tile fetch counts against: the whole hub, so the source sees few new requests a
	// minute however many devices draw maps (remoteimage.MapTiles.PerCaller).
	mapTilesCaller = "hub"
	// mapTileMaxAge is how long an app may keep a tile: its path names the source's version, so a changed source is
	// never drawn from what an app kept.
	mapTileMaxAge = 7 * 24 * time.Hour
)

// mapTilesConfig is manager.json's map_tiles: where the base map's tiles come from. Absent, AMap's. Read when the
// manager starts.
type mapTilesConfig struct {
	// URL is the source's https address with {z}, {x} and {y} in it (XYZ tiles in Web Mercator); nil is AMap's, ""
	// no base map.
	URL *string `json:"url,omitempty"`
	// Coords is the tiles' coordinate system (wgs84, or gcj02 for tiles shifted as mainland China's maps are); an own
	// URL's is wgs84 when it names none.
	Coords extwire.MapTileCoords `json:"coords,omitempty"`
	// Attribution is who made an own URL's tiles, shown with them (AMap's is said in the caller's language).
	Attribution string `json:"attribution,omitempty"`
	// MinZoom and MaxZoom are the zooms an own URL has tiles for: 0 to 18 when it names none.
	MinZoom int `json:"min_zoom,omitempty"`
	MaxZoom int `json:"max_zoom,omitempty"`
}

// mapTileSource is the tile source the routes serve, read from manager.json once. The zero mapTileSource is none.
type mapTileSource struct {
	template         string // "": no base map
	coords           extwire.MapTileCoords
	attribution      string // "": AMap's, in the caller's language
	minZoom, maxZoom int
	version          string // MapTilePath's: the source's template, coordinates and zooms, hashed
}

// mapTileSourceOf is the source c names, and why it serves none when c names one it cannot use ("" otherwise).
func mapTileSourceOf(c mapTilesConfig) (mapTileSource, string) {
	if c.URL == nil {
		return withVersion(mapTileSource{template: amapTiles, coords: extwire.MapTileCoordsGcj02, minZoom: amapMinZoom, maxZoom: amapMaxZoom}), ""
	}
	template := strings.TrimSpace(*c.URL)
	if template == "" {
		return mapTileSource{}, ""
	}
	if err := checkTileTemplate(template); err != nil {
		return mapTileSource{}, err.Error()
	}
	coords := c.Coords
	if coords == "" {
		coords = extwire.MapTileCoordsWgs84
	}
	if !coords.Valid() {
		return mapTileSource{}, fmt.Sprintf("coords %q is neither wgs84 nor gcj02", coords)
	}
	maxZoom := c.MaxZoom
	if maxZoom == 0 {
		maxZoom = mapTileOwnMaxZoom
	}
	if c.MinZoom < 0 || c.MinZoom > maxZoom || maxZoom > mapTileZoomMost {
		return mapTileSource{}, fmt.Sprintf("zooms %d to %d are not within 0 to %d", c.MinZoom, maxZoom, mapTileZoomMost)
	}
	attribution := strings.TrimSpace(c.Attribution)
	return withVersion(mapTileSource{template: template, coords: coords, attribution: attribution, minZoom: c.MinZoom, maxZoom: maxZoom}), ""
}

// checkTileTemplate says why template is not a tile source's address: an https URL with a host that names {z}, {x}
// and {y}.
func checkTileTemplate(template string) error {
	for _, p := range []string{"{z}", "{x}", "{y}"} {
		if !strings.Contains(template, p) {
			return fmt.Errorf("url has no %s", p)
		}
	}
	u, err := url.Parse(strings.NewReplacer("{z}", "0", "{x}", "0", "{y}", "0").Replace(template))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return errors.New("url is not an https address")
	}
	return nil
}

func withVersion(s mapTileSource) mapTileSource {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%d\x00%d", s.template, s.coords, s.minZoom, s.maxZoom))
	s.version = hex.EncodeToString(sum[:6])
	return s
}

// wire is what GET /api/v1/map-tiles answers in lang.
func (s mapTileSource) wire(lang i18n.Lang) extwire.MapTiles {
	if s.template == "" {
		return extwire.MapTiles{}
	}
	attribution := s.attribution
	if attribution == "" {
		attribution = i18n.T(lang, "extmgr-map_tiles.attribution_amap")
	}
	return extwire.MapTiles{Tiles: extwire.MapTilePath(s.version), Coords: s.coords, Attribution: attribution,
		MinZoom: s.minZoom, MaxZoom: s.maxZoom}
}

// tile is the tile the path's z, x and y name, false for one the source does not have: plain decimal numbers, a zoom
// within the source's, x and y within it.
func (s mapTileSource) tile(zs, xs, ys string) (z, x, y int, ok bool) {
	z, okZ := tileIndex(zs)
	x, okX := tileIndex(xs)
	y, okY := tileIndex(ys)
	if !okZ || !okX || !okY || z < s.minZoom || z > s.maxZoom {
		return 0, 0, 0, false
	}
	n := 1 << z
	return z, x, y, x < n && y < n
}

// tileIndex is s as a tile index: 1 to 7 decimal digits (2^22 has 7), nothing else.
func tileIndex(s string) (int, bool) {
	if s == "" || len(s) > 7 || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// address is the source's address of tile z/x/y.
func (s mapTileSource) address(z, x, y int) string {
	return strings.NewReplacer("{z}", strconv.Itoa(z), "{x}", strconv.Itoa(x), "{y}", strconv.Itoa(y)).Replace(s.template)
}

// mapTiles serves the routes: the source and what fetches and keeps its tiles.
type mapTiles struct {
	src mapTileSource
	// get is the tile at addr (remoteimage's GetIn on the MapTiles profile; tests put a fake).
	get func(ctx context.Context, caller, sub, addr string, size int) (*remoteimage.Image, error)
	now func() time.Time
}

// newMapTiles is the map tiles of cfg's map_tiles, kept under its dir's cache/map-tiles ("" keeps none on disk:
// tests). A source it cannot use is said once, and none is served.
func newMapTiles(cfg *Config, doh func() string, logf func(string, ...any)) *mapTiles {
	src, why := mapTileSourceOf(cfg.MapTiles)
	if why != "" {
		logf("manager.json map_tiles: %s; no base map", why)
	}
	o := remoteimage.Options{Profile: remoteimage.MapTiles, CacheMax: mapTileCacheMost, DoH: doh, Logf: logf}
	if cfg.dir != "" {
		o.CacheDir = filepath.Join(cfg.dir, "cache", "map-tiles")
	}
	return &mapTiles{src: src, get: remoteimage.New(o).GetIn, now: time.Now}
}

// sub is the cache directory a tile is kept in now: one a month, so a tile is fetched again a month after it was
// first kept at most (the old month's go first when the cache is full, being the least recently used).
func (t *mapTiles) sub() string { return "m" + t.now().UTC().Format("200601") }

func (h *Manager) mapTileRoutes(api *http.ServeMux) {
	api.HandleFunc(extwire.MapTilesRoute, h.getMapTiles)
	api.HandleFunc(extwire.MapTileRoute, h.getMapTile)
}

// ownDevice says whether r comes from one of the user's own full devices, not an extension.
func ownDevice(r *http.Request) bool {
	p := principalOf(r.Context())
	return p.Role == roleFull && p.Extension == ""
}

func (h *Manager) getMapTiles(w http.ResponseWriter, r *http.Request) {
	if !ownDevice(r) {
		writeErrCode(w, http.StatusForbidden, "forbidden", errors.New("map tiles are for the user's own devices"))
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	writeJSON(w, h.mapTiles.src.wire(h.requestLang(r)))
}

func (h *Manager) getMapTile(w http.ResponseWriter, r *http.Request) {
	if !ownDevice(r) {
		writeErrCode(w, http.StatusForbidden, "forbidden", errors.New("map tiles are for the user's own devices"))
		return
	}
	t := h.mapTiles
	if t.src.template == "" {
		writeErrCode(w, http.StatusNotFound, "map_tiles_off", errors.New("no base map"))
		return
	}
	z, x, y, ok := t.src.tile(r.PathValue("z"), r.PathValue("x"), r.PathValue("y"))
	if !ok {
		writeErrCode(w, http.StatusNotFound, "no_tile", errors.New("not a tile of this source"))
		return
	}
	img, err := t.get(r.Context(), mapTilesCaller, t.sub(), t.src.address(z, x, y), extwire.MapTileSize)
	if err != nil {
		var e *remoteimage.Error
		if !errors.As(err, &e) {
			return // the caller went away
		}
		if e.Status >= http.StatusInternalServerError {
			h.logf("map tile %d/%d/%d: %s", z, x, y, e)
		}
		if e.Code == remoteimage.CodeRateLimited {
			w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(e.RetryAfter.Seconds())))))
		}
		writeErrCode(w, e.Status, e.Code, e)
		return
	}
	hd := w.Header()
	hd.Set("Content-Type", img.Type)
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	hd.Set("Cache-Control", "private, max-age="+strconv.Itoa(int(mapTileMaxAge.Seconds())))
	hd.Set("Content-Length", strconv.Itoa(len(img.Data)))
	_, _ = w.Write(img.Data)
}
