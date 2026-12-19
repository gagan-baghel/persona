import { BUNDLE_ASSETS_BYTES_MOST, BUNDLE_ASSETS_COUNT_MOST, BUNDLE_IMAGE_BYTES_MOST } from "./limits";
import type { BundleResources, WorkerBundleResources } from "./protocol";

const MEDIA = {
  png: "image/png", jpg: "image/jpeg", jpeg: "image/jpeg", webp: "image/webp", gif: "image/gif",
  avif: "image/avif", svg: "image/svg+xml", woff2: "font/woff2", woff: "font/woff", json: "application/json",
} as const;
export type VerifiedImageMediaType = Extract<(typeof MEDIA)[keyof typeof MEDIA], `image/${string}`>;

export function normalizeBundleAssetPath(raw: string): string | null {
  if (typeof raw !== "string" || !raw || raw.length > 4096) return null;
  const parts = raw.split("/").filter(part => part !== ".");
  if (!parts.length || parts.some(part => !/^[A-Za-z0-9._~-]*[A-Za-z0-9_~-]$/.test(part))) return null;
  return parts.join("/");
}

export function resolveBundlePath(base: string, raw: string): string | null {
  const path = normalizeBundleAssetPath(raw);
  return path && normalizeBundleAssetPath(base.slice(0, base.lastIndexOf("/") + 1) + path);
}

export function detectImageMediaType(bytes: Uint8Array): VerifiedImageMediaType | null {
  const header = String.fromCharCode(...bytes.subarray(0, 16));
  if (header.startsWith("\x89PNG\r\n\x1a\n")) return "image/png";
  if (header.startsWith("\xff\xd8\xff")) return "image/jpeg";
  if (header.startsWith("RIFF") && header.slice(8, 12) === "WEBP") return "image/webp";
  if (header.startsWith("GIF87a") || header.startsWith("GIF89a")) return "image/gif";
  if (header.slice(4, 8) === "ftyp") {
    const size = new DataView(bytes.buffer, bytes.byteOffset, bytes.length).getUint32(0);
    if (size < 16 || size > bytes.length || size % 4 !== 0) return null;
    for (let offset = 8; offset < size; offset += 4) {
      if (offset !== 12 && /^avi[fs]$/.test(String.fromCharCode(...bytes.subarray(offset, offset + 4)))) return "image/avif";
    }
  }
  return null;
}

const SVG_TAGS = new Set("svg g defs use symbol title desc path rect circle ellipse line polyline polygon text tspan linearGradient radialGradient stop clipPath mask pattern marker".split(" "));

function staticSvg(text: string): boolean {
  if (typeof DOMParser === "undefined" || /<!DOCTYPE|<\?(?!xml\s)/i.test(text)) return false;
  const doc = new DOMParser().parseFromString(text, "image/svg+xml");
  if (doc.documentElement.localName !== "svg") return false;
  for (const node of doc.getElementsByTagName("*")) {
    if (!SVG_TAGS.has(node.localName) || (node.namespaceURI && node.namespaceURI !== "http://www.w3.org/2000/svg")) return false;
    for (const attr of node.attributes) {
      if (attr.name === "xmlns" || attr.prefix === "xmlns") continue;
      const value = attr.value.trim().replace(/url\(\s*['"]?#[\w.-]+['"]?\s*\)/gi, "");
      if (/^on|^(base|src)$/i.test(attr.localName) || (attr.localName.toLowerCase() === "href" && !value.startsWith("#")) ||
          /[\\@]|\/\*|url\s*\(|\/\/|javascript:/i.test(value)) return false;
    }
  }
  return true;
}

function decodeAsset(payload: string): Uint8Array {
  return Uint8Array.from(atob(payload), char => char.charCodeAt(0));
}

export function decodeText(payload: string): string {
  return new TextDecoder("utf-8", { fatal: true }).decode(decodeAsset(payload));
}

function verifyDataUrl(raw: string, maxBytes: number, expected?: string): string | null {
  if (typeof raw !== "string" || raw.length > maxBytes) return null;
  const match = /^data:([^;,]+);base64,([a-z0-9+/\s]+={0,2})$/i.exec(raw);
  if (!match) return null;
  const media = match[1].toLowerCase();
  if (expected ? media !== expected : !media.startsWith("image/")) return null;
  const payload = match[2].replace(/\s+/g, "");
  if (!payload || payload.length % 4 !== 0) return null;
  try {
    if (media === MEDIA.svg) {
      if (!staticSvg(decodeText(payload))) return null;
    } else if (media === MEDIA.json) {
      JSON.parse(decodeText(payload));
    } else if (media === MEDIA.woff || media === MEDIA.woff2) {
      if (!atob(payload.slice(0, 8)).startsWith(media === MEDIA.woff ? "wOFF" : "wOF2")) return null;
    } else if (detectImageMediaType(decodeAsset(media === MEDIA.avif ? payload : payload.slice(0, 24))) !== media) {
      return null;
    }
  } catch {
    return null;
  }
  return `data:${media};base64,${payload}`;
}

export function verifyBundleImageDataUrl(raw: string, maxBytes = BUNDLE_IMAGE_BYTES_MOST): string | null {
  return verifyDataUrl(raw, maxBytes);
}

export interface BundleAssetLimits {
  maxImageBytes?: number;
  maxTotalBytes?: number;
  maxCount?: number;
}

export function buildVerifiedBundleAssets(
  rawAssets: Readonly<Record<string, string>> | null | undefined,
  limits: BundleAssetLimits = {},
): ReadonlyMap<string, string> {
  const out = new Map<string, string>();
  const maxImageBytes = limits.maxImageBytes ?? BUNDLE_IMAGE_BYTES_MOST;
  const maxTotalBytes = limits.maxTotalBytes ?? BUNDLE_ASSETS_BYTES_MOST;
  const maxCount = limits.maxCount ?? BUNDLE_ASSETS_COUNT_MOST;
  let totalBytes = 0;
  for (const [rawPath, rawUrl] of Object.entries(rawAssets ?? {})) {
    if (out.size >= maxCount) break;
    const path = normalizeBundleAssetPath(rawPath);
    if (!path || out.has(path)) continue;
    const ext = path.slice(path.lastIndexOf(".") + 1).toLowerCase();
    if (!Object.hasOwn(MEDIA, ext)) continue;
    const verified = verifyDataUrl(rawUrl, maxImageBytes, MEDIA[ext as keyof typeof MEDIA]);
    if (!verified || totalBytes + verified.length > maxTotalBytes) continue;
    totalBytes += verified.length;
    out.set(path, verified);
  }
  return out;
}

export function relativeAssets(files: Readonly<Record<string, string>> | undefined, entry: string, suffix?: RegExp): Record<string, string> {
  const base = entry.slice(0, entry.lastIndexOf("/") + 1);
  return Object.fromEntries(Object.entries(files ?? {}).filter(([name]) => name.startsWith(base) && (!suffix || suffix.test(name)) && normalizeBundleAssetPath(name) === name)
    .map(([name, data]) => [name.slice(base.length), data]));
}

export function workerResources(entry: string, resources?: BundleResources, assets?: ReadonlyMap<string, string>): WorkerBundleResources {
  const scripts = relativeAssets(resources?.scripts, entry, /\.m?js$/i);
  const styles = relativeAssets(resources?.styles, entry, /\.css$/i);
  const imports: Record<string, string[]> = {};
  for (const [path, css] of Object.entries(styles)) {
    const sheet = css.replace(/@import\s+(?:url\(\s*)?(['"]?)([\w./~-]+)\1\s*\)?\s*;/gi, (_, _quote, name: string) => {
      const resolved = resolveBundlePath(path, name);
      if (resolved && Object.hasOwn(styles, resolved)) (imports[path] ??= []).push(resolved);
      return "";
    });
    styles[path] = sheet.replace(/url\(\s*(['"]?)([^'"()\s]+)\1\s*\)/gi, (original, _quote, name: string) => {
      if (name.startsWith("#")) return original;
      const resolved = resolveBundlePath(path, name);
      return resolved && assets?.has(resolved) ? `url("${resolved}")` : "none";
    });
  }
  const json: Record<string, string> = {};
  for (const [path, url] of assets ?? []) {
    if (url.startsWith("data:application/json;base64,")) json[path] = decodeText(url.slice(url.indexOf(",") + 1));
  }
  return { scripts, styles, imports, json };
}
