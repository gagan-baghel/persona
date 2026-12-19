// The base map under an extension's map (#20774, docs/extensions/extensions.md "Base map"): what GET /api/v1/map-tiles
// names (MapTiles, generated from schema/wire/map-tiles.schema.json), asked once per signed-in hub, and which of its
// tiles a view draws where. The map canvas (views/extensions/ViewBody12.tsx) is Web Mercator scaled to metres at its
// reference latitude, so a tile's place is a straight line from its index.
import { ApiError, api, credentialOwner } from "./api";
import { withToken } from "./media-url";
import { parseMapTileCoords, type MapTileCoords, type MapTiles } from "./map-tiles-wire";

/** A base map the web can draw. */
export interface BaseMap {
  /** The hub path of a tile, with {z}, {x} and {y}. */
  tiles: string;
  coords: MapTileCoords;
  attribution: string;
  minZoom: number;
  maxZoom: number;
}

/** The side of a tile, in pixels (extwire.MapTileSize). */
export const TILE_SIZE = 256;
/** The most tiles a view draws: past it (a view far wider than a screen) it draws none. */
export const MOST_TILES = 120;
/** The sphere Web Mercator is drawn on, in metres. */
export const EARTH_RADIUS = 6_378_137;

const PLACEHOLDERS = ["{z}", "{x}", "{y}"];

const zoom = (v: unknown, fallback: number) =>
  typeof v === "number" && Number.isInteger(v) && v >= 0 && v <= 22 ? v : fallback;

/** The base map an answer names, or null for none: no tiles, a path without its placeholders, a coordinate system this
 *  app does not know, or zooms out of order. */
export function readBaseMap(raw: MapTiles | null | undefined): BaseMap | null {
  const tiles = raw?.tiles;
  if (typeof tiles !== "string" || !tiles.startsWith("/api/") || !PLACEHOLDERS.every((p) => tiles.includes(p))) return null;
  const coords = parseMapTileCoords(typeof raw?.coords === "string" ? raw.coords : "wgs84");
  if (typeof coords !== "string") return null;
  const minZoom = zoom(raw?.min_zoom, 0);
  const maxZoom = zoom(raw?.max_zoom, 18);
  if (minZoom > maxZoom) return null;
  const attribution = typeof raw?.attribution === "string" ? raw.attribution.trim() : "";
  return { tiles, coords, attribution, minZoom, maxZoom };
}

const askHub = (): Promise<MapTiles> => api<MapTiles>("/map-tiles"); // GET /api/v1/map-tiles
let ask = askHub;
const asked = new Map<string, Promise<BaseMap | null>>();
const known = new Map<string, BaseMap | null>();

/** The base map the signed-in hub names, once it has answered (undefined before). */
export function knownBaseMap(): BaseMap | null | undefined {
  return known.get(credentialOwner());
}

/** The signed-in hub's base map, asked once: an older hub's 404 is none for good; a failure is none this time and asked
 *  again by the next map. */
export function loadBaseMap(): Promise<BaseMap | null> {
  const owner = credentialOwner();
  let p = asked.get(owner);
  if (!p) {
    p = ask().then(
      (raw) => {
        const base = readBaseMap(raw);
        known.set(owner, base);
        return base;
      },
      (e: unknown) => {
        if (e instanceof ApiError && e.status === 404) known.set(owner, null);
        else asked.delete(owner);
        return null;
      },
    );
    asked.set(owner, p);
  }
  return p;
}

/** Tests: what the hub answers from now on (the hub itself without one), nothing asked yet. */
export function answerMapTilesForTests(answer?: () => Promise<MapTiles>): void {
  ask = answer ?? askHub;
  asked.clear();
  known.clear();
}

/** Where the map canvas looks: its frame (Web Mercator in metres at the reference latitude) and camera. */
export interface MercatorView {
  /** The frame's reference longitude, in degrees. */
  refLon: number;
  /** ln(tan(π/4 + φ/2)) at the reference latitude. */
  mercRef: number;
  /** Metres per radian: EARTH_RADIUS × cos(reference latitude). */
  k: number;
  /** The camera's centre in frame metres and its pixels per metre. */
  cx: number;
  cy: number;
  scale: number;
  /** The stage, in pixels. */
  width: number;
  height: number;
}

/** One tile placed on the stage, in whole pixels so neighbours meet without a seam. */
export interface PlacedTile {
  key: string;
  url: string;
  x: number;
  y: number;
  width: number;
  height: number;
}

/** The zoom whose tiles are closest to TILE_SIZE on screen, within the base map's (enlarged past its highest), or null
 *  farther out than its lowest. */
export function tileZoom(view: Pick<MercatorView, "k" | "scale">, base: Pick<BaseMap, "minZoom" | "maxZoom">): number | null {
  const z = Math.round(Math.log2((view.scale * 2 * Math.PI * view.k) / TILE_SIZE));
  if (!Number.isFinite(z) || z < base.minZoom) return null;
  return Math.min(z, base.maxZoom);
}

/** The tile path with its index filled in, loadable by an <image> (the token in the query). */
export function tileURL(tiles: string, z: number, x: number, y: number): string {
  return withToken(tiles.replace("{z}", String(z)).replace("{x}", String(x)).replace("{y}", String(y))) ?? "";
}

/** The tiles that cover the view, placed on its stage. */
export function placeTiles(view: MercatorView, base: BaseMap): PlacedTile[] {
  const z = tileZoom(view, base);
  if (z === null || !(view.scale > 0) || !(view.k > 0)) return [];
  const n = 2 ** z;
  const lonRef = (view.refLon * Math.PI) / 180;
  // A world fraction (u eastward from the antimeridian, v southward from the top) and frame metres, both ways.
  const xOf = (u: number) => (2 * Math.PI * u - Math.PI - lonRef) * view.k;
  const yOf = (v: number) => (2 * Math.PI * v - Math.PI + view.mercRef) * view.k;
  const uOf = (x: number) => (x / view.k + lonRef + Math.PI) / (2 * Math.PI);
  const vOf = (y: number) => (y / view.k - view.mercRef + Math.PI) / (2 * Math.PI);
  const index = (f: number) => Math.min(n - 1, Math.max(0, Math.floor(f * n)));
  const halfW = view.width / (2 * view.scale);
  const halfH = view.height / (2 * view.scale);
  const x0 = index(uOf(view.cx - halfW));
  const x1 = index(uOf(view.cx + halfW));
  const y0 = index(vOf(view.cy - halfH));
  const y1 = index(vOf(view.cy + halfH));
  if ((x1 - x0 + 1) * (y1 - y0 + 1) > MOST_TILES) return [];
  const sx = (x: number) => Math.round(view.width / 2 + (x - view.cx) * view.scale);
  const sy = (y: number) => Math.round(view.height / 2 + (y - view.cy) * view.scale);
  const out: PlacedTile[] = [];
  for (let ty = y0; ty <= y1; ty++) {
    const top = sy(yOf(ty / n));
    const bottom = sy(yOf((ty + 1) / n));
    for (let tx = x0; tx <= x1; tx++) {
      const left = sx(xOf(tx / n));
      const right = sx(xOf((tx + 1) / n));
      out.push({ key: `${z}/${tx}/${ty}`, url: tileURL(base.tiles, z, tx, ty), x: left, y: top, width: right - left, height: bottom - top });
    }
  }
  return out;
}
