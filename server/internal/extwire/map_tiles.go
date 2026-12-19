package extwire

// Map tiles (#20774, docs/extensions/extensions.md "Base map"): the base map the apps draw under an extension's map
// component. The manager fetches raster tiles from the source manager.json's map_tiles names and keeps them, so the
// apps load them from their hub only and the source never sees a device. MapTilesRoute says which tiles there are
// (MapTiles, map_tiles_gen.go); MapTileRoute answers one.

// MapTilesRoute answers MapTiles, its attribution in the caller's language (the manager's, extmgr/map_tiles.go).
const MapTilesRoute = "GET /api/v1/map-tiles"

// MapTileRoute answers one tile, MapTileSize pixels square (Web Mercator, the XYZ scheme), as a picture.
const MapTileRoute = "GET /api/v1/map-tiles/{z}/{x}/{y}"

const mapTilesPath = "/api/v1/map-tiles"

// MapTileSize is the side of every tile MapTileRoute answers, in pixels.
const MapTileSize = 256

// MapTilePath is MapTiles.Tiles for a tile source whose version is version: MapTileRoute's path with the placeholders
// the apps fill, then the version, so tiles an app kept from another source are never drawn as this one's.
func MapTilePath(version string) string {
	return mapTilesPath + "/{z}/{x}/{y}?v=" + version
}
