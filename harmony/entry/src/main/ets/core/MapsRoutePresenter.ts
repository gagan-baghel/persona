/**
 * Pure-TS parser, distance/duration formatter, and schematic polyline projection
 * for inline `MapsRouteCard` rendering in HarmonyOS chat turns (parity with iOS `PlaceMap.swift`).
 */

export type MapsCardKind = 'route' | 'handoff' | 'places' | 'here';
export type MapsTravelMode = 'driving' | 'walking' | 'transit';

export interface MapsRoutePoint {
  latitude: number;
  longitude: number;
}

export interface MapsCardPlace {
  name: string;
  address: string;
  latitude: number;
  longitude: number;
  distanceMeters?: number;
  category?: string;
  phone?: string;
}

export interface MapsRouteCardModel {
  kind: MapsCardKind;
  callId: string;
  places: MapsCardPlace[];
  mode?: MapsTravelMode;
  line: MapsRoutePoint[];
  expectedSeconds?: number;
  distanceMeters?: number;
  routeName?: string;
}

export interface ProjectedCanvasPoint {
  x: number;
  y: number;
}

export interface ProjectedRouteCanvas {
  line: ProjectedCanvasPoint[];
  pins: ProjectedCanvasPoint[];
}

const MAX_CARD_PLACES: number = 10;

export function mapsToolKind(rawToolName: string): MapsCardKind | undefined {
  const trimmed = (rawToolName || '').trim();
  const base = trimmed.split('__').pop() || trimmed;
  if (base === 'phone_maps_route') return 'route';
  if (base === 'phone_maps_navigate') return 'handoff';
  if (base === 'phone_maps_search_nearby' || base === 'phone_location_search') return 'places';
  if (base === 'phone_location_current') return 'here';
  return undefined;
}

function stripTimestampPrefix(text: string): string {
  const lines = text.split(/\r?\n/);
  let start = 0;
  while (start < lines.length && /^\[[^\]]+\]\s*$/.test(lines[start].trim())) {
    start++;
  }
  return lines.slice(start).join('\n').trim();
}

function validLatLon(lat: Object | undefined, lon: Object | undefined): boolean {
  return typeof lat === 'number' && Number.isFinite(lat) && lat >= -90 && lat <= 90 &&
    typeof lon === 'number' && Number.isFinite(lon) && lon >= -180 && lon <= 180;
}

function parsePlace(obj: Record<string, Object>, fallbackName: string, fallbackAddress: string): MapsCardPlace | undefined {
  if (!validLatLon(obj['latitude'], obj['longitude'])) return undefined;
  const name = typeof obj['name'] === 'string' && (obj['name'] as string).trim()
    ? (obj['name'] as string).trim()
    : fallbackName.trim();
  const address = typeof obj['address'] === 'string' && (obj['address'] as string).trim()
    ? (obj['address'] as string).trim()
    : fallbackAddress.trim();
  const dist = obj['distance_meters'];
  const category = typeof obj['category'] === 'string' ? (obj['category'] as string).trim() : '';
  const phone = typeof obj['phone'] === 'string' ? (obj['phone'] as string).trim() : '';
  return {
    name: name,
    address: address,
    latitude: obj['latitude'] as number,
    longitude: obj['longitude'] as number,
    distanceMeters: typeof dist === 'number' && Number.isFinite(dist) && dist >= 0 ? dist : undefined,
    category: category || undefined,
    phone: phone || undefined
  };
}

function parseLine(raw: Object | undefined): MapsRoutePoint[] {
  if (!Array.isArray(raw) || raw.length < 2) return [];
  const points: MapsRoutePoint[] = [];
  for (const item of raw as Object[]) {
    if (!Array.isArray(item) || item.length !== 2) return [];
    const lat = (item as Object[])[0];
    const lon = (item as Object[])[1];
    if (!validLatLon(lat, lon)) return [];
    points.push({ latitude: lat as number, longitude: lon as number });
  }
  return points;
}

function parseMode(raw: Object | undefined): MapsTravelMode | undefined {
  if (raw === 'driving') return 'driving';
  if (raw === 'walking') return 'walking';
  if (raw === 'transit') return 'transit';
  return undefined;
}

/** Parse a completed non-error MCP tool result JSON into a renderable `MapsRouteCardModel`. */
export function parseMapsToolResult(
  callId: string,
  toolName: string,
  resultText: string,
  isError: boolean = false
): MapsRouteCardModel | undefined {
  if (isError || !resultText) return undefined;
  const kind = mapsToolKind(toolName);
  if (!kind) return undefined;
  const cleaned = stripTimestampPrefix(resultText);
  if (!cleaned.startsWith('{')) return undefined;
  let obj: Record<string, Object>;
  try {
    const parsed = JSON.parse(cleaned) as Object;
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return undefined;
    obj = parsed as Record<string, Object>;
  } catch (_) {
    return undefined;
  }

  const places: MapsCardPlace[] = [];
  if (kind === 'here') {
    const addrObj = obj['address'] && typeof obj['address'] === 'object' && !Array.isArray(obj['address'])
      ? (obj['address'] as Record<string, Object>)
      : undefined;
    const formatted = addrObj && typeof addrObj['formatted'] === 'string'
      ? (addrObj['formatted'] as string)
      : (addrObj && typeof addrObj['name'] === 'string' ? (addrObj['name'] as string) : '');
    const place = parsePlace(obj, '', formatted);
    if (place) places.push(place);
  } else if (kind === 'places') {
    const rawList = Array.isArray(obj['places'])
      ? (obj['places'] as Object[])
      : (Array.isArray(obj['results']) ? (obj['results'] as Object[]) : []);
    for (const entry of rawList) {
      if (!entry || typeof entry !== 'object' || Array.isArray(entry)) continue;
      const p = parsePlace(entry as Record<string, Object>, '', '');
      if (p) places.push(p);
      if (places.length >= MAX_CARD_PLACES) break;
    }
  } else if (kind === 'route') {
    const destName = typeof obj['destination'] === 'string' ? (obj['destination'] as string) : '';
    const place = parsePlace(obj, destName, '');
    if (place) places.push(place);
  } else if (kind === 'handoff') {
    if (obj['opened'] !== 'maps') return undefined;
    const destName = typeof obj['destination'] === 'string' ? (obj['destination'] as string) : '';
    const place = parsePlace(obj, destName, '');
    if (place) places.push(place);
  }

  if (places.length === 0) return undefined;
  const mode = (kind === 'route' || kind === 'handoff') ? parseMode(obj['mode']) : undefined;
  const line = kind === 'route' ? parseLine(obj['line']) : [];
  const rawSeconds = obj['expected_seconds'];
  const rawDistance = obj['distance_meters'];
  const routeName = typeof obj['route_name'] === 'string' ? (obj['route_name'] as string).trim() : '';

  return {
    kind: kind,
    callId: callId,
    places: places,
    mode: mode,
    line: line,
    expectedSeconds: kind === 'route' && typeof rawSeconds === 'number' && Number.isFinite(rawSeconds) && rawSeconds >= 0 ? rawSeconds : undefined,
    distanceMeters: typeof rawDistance === 'number' && Number.isFinite(rawDistance) && rawDistance >= 0 ? rawDistance : places[0].distanceMeters,
    routeName: routeName || undefined
  };
}

export function formatRouteDistance(meters: number): string {
  if (!Number.isFinite(meters) || meters < 0) return '';
  if (meters < 1000) return String(Math.round(meters)) + ' m';
  const km = meters / 1000;
  return (km >= 10 ? String(Math.round(km)) : (Math.round(km * 10) / 10).toFixed(1)) + ' km';
}

export function formatRouteDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return '';
  const totalMinutes = Math.max(1, Math.round(seconds / 60));
  if (totalMinutes < 60) return String(totalMinutes) + ' min';
  const hours = Math.floor(totalMinutes / 60);
  const mins = totalMinutes % 60;
  return mins > 0 ? String(hours) + ' h ' + String(mins) + ' min' : String(hours) + ' h';
}

/**
 * Project route polyline & place coordinates into bounded 2D canvas space for crisp schematic rendering.
 */
export function projectRoutePolylineToViewport(
  line: MapsRoutePoint[],
  places: MapsCardPlace[],
  width: number,
  height: number,
  padding: number = 18
): ProjectedRouteCanvas {
  const allPoints: MapsRoutePoint[] = [];
  for (const pt of line) allPoints.push(pt);
  for (const p of places) allPoints.push({ latitude: p.latitude, longitude: p.longitude });
  if (allPoints.length === 0 || width <= padding * 2 || height <= padding * 2) {
    return { line: [], pins: [] };
  }
  let minLat = allPoints[0].latitude;
  let maxLat = allPoints[0].latitude;
  let minLon = allPoints[0].longitude;
  let maxLon = allPoints[0].longitude;
  for (const pt of allPoints) {
    if (pt.latitude < minLat) minLat = pt.latitude;
    if (pt.latitude > maxLat) maxLat = pt.latitude;
    if (pt.longitude < minLon) minLon = pt.longitude;
    if (pt.longitude > maxLon) maxLon = pt.longitude;
  }
  const latSpan = Math.max(maxLat - minLat, 0.002);
  const cosScale = Math.max(0.2, Math.cos((((minLat + maxLat) / 2) * Math.PI) / 180));
  const lonSpan = Math.max((maxLon - minLon) * cosScale, 0.002);
  const innerW = width - padding * 2;
  const innerH = height - padding * 2;
  const scale = Math.min(innerW / lonSpan, innerH / latSpan);
  const usedW = lonSpan * scale;
  const usedH = latSpan * scale;
  const offsetX = padding + (innerW - usedW) / 2;
  const offsetY = padding + (innerH - usedH) / 2;

  const project = (pt: MapsRoutePoint): ProjectedCanvasPoint => {
    const x = offsetX + (pt.longitude - minLon) * cosScale * scale;
    const y = offsetY + (maxLat - pt.latitude) * scale;
    return { x: Math.round(x * 10) / 10, y: Math.round(y * 10) / 10 };
  };

  return {
    line: line.map(project),
    pins: places.map((p: MapsCardPlace): ProjectedCanvasPoint => project({ latitude: p.latitude, longitude: p.longitude }))
  };
}
