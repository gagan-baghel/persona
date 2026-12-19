// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "./api";
import {
  answerMapTilesForTests, EARTH_RADIUS, knownBaseMap, loadBaseMap, MOST_TILES, placeTiles, readBaseMap, TILE_SIZE,
  tileZoom, type BaseMap, type MercatorView,
} from "./map-tiles";
import type { MapTiles } from "./map-tiles-wire";

// The base map under an extension's map (#20774): the hub's answers (spec/fixtures/map-tiles/descriptors.json, which
// the manager's TestMapTilesFromManagerJSON makes too) and where a view's tiles go.
const fixture = JSON.parse(readFileSync(join(__dirname, "../../../spec/fixtures/map-tiles/descriptors.json"), "utf8")) as {
  cases: { name: string; expected: { map_tiles: MapTiles } }[];
};

const BASE: BaseMap = { tiles: "/api/v1/map-tiles/{z}/{x}/{y}?v=test", coords: "wgs84", attribution: "© Example Tiles", minZoom: 3, maxZoom: 18 };

const mercator = (lat: number) => Math.log(Math.tan(Math.PI / 4 + (lat * Math.PI) / 360));

/** A view centred on (lat, lon), its frame's reference there, at the scale whose tiles are zoom z's exactly. */
function viewAt(lat: number, lon: number, z: number, width = 640, height = 360): MercatorView {
  const k = EARTH_RADIUS * Math.cos((lat * Math.PI) / 180);
  return { refLon: lon, mercRef: mercator(lat), k, cx: 0, cy: 0, scale: (TILE_SIZE * 2 ** z) / (2 * Math.PI * k), width, height };
}

describe("map tiles", () => {
  beforeEach(() => answerMapTilesForTests(async () => ({})));

  it.each(fixture.cases.map((c) => [c.name, c] as const))("reads %s", (_, c) => {
    const raw = c.expected.map_tiles;
    const base = readBaseMap(raw);
    if (!raw.tiles) {
      expect(base).toBeNull();
      return;
    }
    expect(base).toEqual({ tiles: raw.tiles, coords: raw.coords, attribution: raw.attribution, minZoom: raw.min_zoom ?? 0, maxZoom: raw.max_zoom ?? 18 });
  });

  it("reads no base map from an answer it cannot draw", () => {
    const tiles = "/api/v1/map-tiles/{z}/{x}/{y}?v=1";
    expect(readBaseMap({ tiles, coords: "bd09" as never })).toBeNull();
    expect(readBaseMap({ tiles: "/api/v1/map-tiles/{z}/{x}?v=1" })).toBeNull();
    expect(readBaseMap({ tiles: "https://tiles.example.com/{z}/{x}/{y}.png" })).toBeNull();
    expect(readBaseMap({ tiles, min_zoom: 12, max_zoom: 9 })).toBeNull();
    expect(readBaseMap(null)).toBeNull();
    expect(readBaseMap({ tiles })).toEqual({ tiles, coords: "wgs84", attribution: "", minZoom: 0, maxZoom: 18 });
  });

  it("picks the zoom whose tiles are nearest their size, within the base map's", () => {
    const at = (z: number) => viewAt(30.25, 120.15, z);
    expect(tileZoom(at(12), BASE)).toBe(12);
    expect(tileZoom({ ...at(12), scale: at(12).scale * 1.3 }, BASE)).toBe(12);
    expect(tileZoom({ ...at(12), scale: at(12).scale * 1.5 }, BASE)).toBe(13);
    expect(tileZoom(at(20), BASE)).toBe(18); // enlarged past the highest
    expect(tileZoom(at(2), BASE)).toBeNull(); // farther out than the lowest
  });

  it("places the tiles under the view, edge to edge, with the centre where its tile says", () => {
    const lat = 30.25;
    const lon = 120.15;
    const z = 12;
    const tiles = placeTiles(viewAt(lat, lon, z), BASE);
    expect(tiles.length).toBeGreaterThanOrEqual(6);
    for (const t of tiles) {
      expect(t.url).toMatch(/^\/api\/v1\/map-tiles\/12\/\d+\/\d+\?v=test$/);
      expect(Math.abs(t.width - TILE_SIZE)).toBeLessThanOrEqual(1);
      expect(Math.abs(t.height - TILE_SIZE)).toBeLessThanOrEqual(1);
    }
    const byKey = new Map(tiles.map((t) => [t.key, t]));
    for (const t of tiles) {
      const [, x, y] = t.key.split("/").map(Number);
      const right = byKey.get(`${z}/${x + 1}/${y}`);
      const below = byKey.get(`${z}/${x}/${y + 1}`);
      if (right) expect(right.x).toBe(t.x + t.width);
      if (below) expect(below.y).toBe(t.y + t.height);
    }
    // The centre of the stage is the point the view centres on: in its tile at the point's own fraction.
    const n = 2 ** z;
    const u = ((lon + 180) / 360) * n;
    const v = ((1 - mercator(lat) / Math.PI) / 2) * n;
    const centre = byKey.get(`${z}/${Math.floor(u)}/${Math.floor(v)}`)!;
    expect(centre.x + (u - Math.floor(u)) * centre.width).toBeCloseTo(320, 0);
    expect(centre.y + (v - Math.floor(v)) * centre.height).toBeCloseTo(180, 0);
  });

  it("draws none past its most tiles or farther out than the base map's lowest zoom", () => {
    expect(placeTiles(viewAt(30.25, 120.15, 2), BASE)).toEqual([]);
    const wide = viewAt(30.25, 120.15, 12, TILE_SIZE * 12, TILE_SIZE * 12);
    expect(placeTiles(wide, BASE)).toEqual([]); // 12 or 13 a side, past MOST_TILES
    expect(MOST_TILES).toBeLessThan(12 * 12);
  });

  it("asks the hub's GET /api/v1/map-tiles", async () => {
    const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ tiles: BASE.tiles, coords: "wgs84" }), {
      status: 200, headers: { "Content-Type": "application/json" },
    }));
    answerMapTilesForTests();
    try {
      expect(await loadBaseMap()).toEqual({ ...BASE, attribution: "", minZoom: 0 });
      expect(new URL(String(fetch.mock.calls[0][0]), "http://hub.test").pathname).toBe("/api/v1/map-tiles");
    } finally {
      fetch.mockRestore();
    }
  });

  it("asks the hub once; an older hub's 404 is none for good, a failure is asked again", async () => {
    const answer = vi.fn(async (): Promise<MapTiles> => ({ tiles: BASE.tiles, coords: "gcj02", attribution: "© AMap", min_zoom: 3, max_zoom: 18 }));
    answerMapTilesForTests(answer);
    expect(knownBaseMap()).toBeUndefined();
    const [a, b] = await Promise.all([loadBaseMap(), loadBaseMap()]);
    expect(a).toEqual({ ...BASE, coords: "gcj02", attribution: "© AMap" });
    expect(b).toBe(a);
    expect(knownBaseMap()).toBe(a);
    expect(answer).toHaveBeenCalledTimes(1);

    const gone = vi.fn(async (): Promise<MapTiles> => {
      throw new ApiError(404, "not found", {});
    });
    answerMapTilesForTests(gone);
    expect(await loadBaseMap()).toBeNull();
    expect(await loadBaseMap()).toBeNull();
    expect(gone).toHaveBeenCalledTimes(1);
    expect(knownBaseMap()).toBeNull();

    const down = vi.fn(async (): Promise<MapTiles> => {
      throw new ApiError(502, "bad gateway", {});
    });
    answerMapTilesForTests(down);
    expect(await loadBaseMap()).toBeNull();
    expect(knownBaseMap()).toBeUndefined();
    expect(await loadBaseMap()).toBeNull();
    expect(down).toHaveBeenCalledTimes(2);
  });
});
