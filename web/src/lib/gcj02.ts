// GCJ-02, the shifted coordinates mainland China's maps use (#20774, docs/extensions/extensions.md "Base map"). An
// extension's map is WGS-84; on GCJ-02 tiles (AMap's) its points are shifted as AMap's own are before they are drawn,
// and the view's centre is shifted back for the coordinate readout. The boxes and the formula are the AMap extension's
// conversion (its coord.go), pinned by spec/fixtures/map-tiles/gcj02.json.

/** A point in degrees. */
export interface LatLon {
  lat: number;
  lon: number;
}

type Box = readonly [minLon: number, minLat: number, maxLon: number, maxLat: number];

// Mainland China, Hong Kong, Macau and Taiwan (where AMap shifts), coarsely, and the neighbours they overlap most cut
// out (northern Vietnam and Laos, Mongolia and the Russian Far East).
const CHINA: readonly Box[] = [
  [79.4462, 42.8899, 96.33, 49.2204],
  [109.6872, 39.3742, 135.0002, 54.1415],
  [73.1246, 29.5297, 124.143255, 42.8899],
  [82.9684, 26.7186, 97.0352, 29.5297],
  [97.0253, 20.4986, 124.367395, 29.5297],
  [107.975793, 17.871542, 111.744104, 20.4986],
  [119.3, 21.8, 122.1, 25.4], // Taiwan and Penghu
];
const NOT_CHINA: readonly Box[] = [
  [101.865234, 20.098899, 106.665039, 22.284305],
  [106.452637, 20.487448, 108.051758, 21.542627],
  [109.032715, 50.325122, 119.127197, 55.81731],
  [127.456055, 49.557533, 137.022705, 55.81731],
  [131.266479, 42.569264, 137.022705, 44.892162],
];

// The Krasovsky 1940 ellipsoid the shift is defined on.
const A = 6378245.0;
const EE = 0.00669342162296594323;

const inBox = (p: LatLon, [minLon, minLat, maxLon, maxLat]: Box) =>
  p.lon >= minLon && p.lon <= maxLon && p.lat >= minLat && p.lat <= maxLat;

/** Whether AMap shifts the point. */
export function isShifted(p: LatLon): boolean {
  if (NOT_CHINA.some((b) => inBox(p, b))) return false;
  return CHINA.some((b) => inBox(p, b));
}

function shiftLat(x: number, y: number): number {
  let r = -100.0 + 2.0 * x + 3.0 * y + 0.2 * y * y + 0.1 * x * y + 0.2 * Math.sqrt(Math.abs(x));
  r += ((20.0 * Math.sin(6.0 * x * Math.PI) + 20.0 * Math.sin(2.0 * x * Math.PI)) * 2.0) / 3.0;
  r += ((20.0 * Math.sin(y * Math.PI) + 40.0 * Math.sin((y / 3.0) * Math.PI)) * 2.0) / 3.0;
  r += ((160.0 * Math.sin((y / 12.0) * Math.PI) + 320 * Math.sin((y * Math.PI) / 30.0)) * 2.0) / 3.0;
  return r;
}

function shiftLon(x: number, y: number): number {
  let r = 300.0 + x + 2.0 * y + 0.1 * x * x + 0.1 * x * y + 0.1 * Math.sqrt(Math.abs(x));
  r += ((20.0 * Math.sin(6.0 * x * Math.PI) + 20.0 * Math.sin(2.0 * x * Math.PI)) * 2.0) / 3.0;
  r += ((20.0 * Math.sin(x * Math.PI) + 40.0 * Math.sin((x / 3.0) * Math.PI)) * 2.0) / 3.0;
  r += ((150.0 * Math.sin((x / 12.0) * Math.PI) + 300.0 * Math.sin((x / 30.0) * Math.PI)) * 2.0) / 3.0;
  return r;
}

/** The WGS-84 point as AMap draws it (unchanged where AMap does not shift). */
export function toGCJ02(p: LatLon): LatLon {
  if (!isShifted(p)) return p;
  let dLat = shiftLat(p.lon - 105.0, p.lat - 35.0);
  let dLon = shiftLon(p.lon - 105.0, p.lat - 35.0);
  const rad = (p.lat / 180.0) * Math.PI;
  let m = Math.sin(rad);
  m = 1 - EE * m * m;
  const s = Math.sqrt(m);
  dLat = (dLat * 180.0) / (((A * (1 - EE)) / (m * s)) * Math.PI);
  dLon = (dLon * 180.0) / ((A / s) * Math.cos(rad) * Math.PI);
  return { lat: p.lat + dLat, lon: p.lon + dLon };
}

/** The WGS-84 point AMap draws at g: the shift has no closed inverse, so it is found by iteration (well under a metre
 *  after a few rounds). */
export function fromGCJ02(g: LatLon): LatLon {
  if (!isShifted(g)) return g;
  let w = g;
  for (let i = 0; i < 10; i++) {
    const s = toGCJ02(w);
    const dLat = g.lat - s.lat;
    const dLon = g.lon - s.lon;
    w = { lat: w.lat + dLat, lon: w.lon + dLon };
    if (Math.abs(dLat) < 1e-8 && Math.abs(dLon) < 1e-8) break;
  }
  return w;
}
