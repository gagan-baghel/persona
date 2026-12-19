import { fileDownloadURL } from "../lib/api";
import { isMachineRef, resolveRef } from "../lib/files";
import { withToken } from "../lib/media-url";
import { fetchWithAuth, fileOpenRoutePath } from "../lib/url-sign";

const MAX_ASSET_BYTES = 8 * 1024 * 1024;
const IMAGE_EXT_MIME: Record<string, string> = {
  ".png": "image/png",
  ".jpg": "image/jpeg",
  ".jpeg": "image/jpeg",
  ".gif": "image/gif",
  ".webp": "image/webp",
  ".svg": "image/svg+xml",
};

export interface LocalAssetCandidate {
  originalRef: string;
  resolvedPath: string;
  filename: string;
  mimeType: string;
}

export interface ResolvedReviewAsset {
  originalRef: string;
  resolvedPath: string;
  filename: string;
  mimeType: string;
  sizeBytes: number;
  dataBase64: string;
  status: "ready" | "failed" | "too_large" | "unsupported";
}

function extOf(p: string): string {
  const clean = p.split(/[?#]/)[0];
  const dot = clean.lastIndexOf(".");
  return dot >= 0 ? clean.slice(dot).toLowerCase() : "";
}

function fileNameOf(p: string): string {
  const clean = p.split(/[?#]/)[0].replace(/\\/g, "/");
  const idx = clean.lastIndexOf("/");
  return idx >= 0 ? clean.slice(idx + 1) || "asset" : clean || "asset";
}

/** A title line as words: inline Markdown (emphasis, code, links, a leading list or quote marker) taken off, so the
 *  title field and the public page's heading never show `**`. */
function plainTitle(line: string): string {
  return line
    .replace(/^(?:>\s*)+/, "")
    .replace(/^(?:[-*+]|\d+[.)])\s+/, "")
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/(\*\*|__)(.+?)\1/g, "$2")
    .replace(/(^|[^\w*])[*_]([^*_\s][^*_]*?)[*_](?=[^\w*]|$)/g, "$1$2")
    .replace(/`([^`]+)`/g, "$1")
    .replace(/~~(.+?)~~/g, "$1")
    .trim();
}

/** Extracts a concise default review title from Markdown or falls back to conversation title. */
export function defaultReviewTitle(markdown: string, fallback = "Document Review"): string {
  for (const line of markdown.split(/\r?\n/)) {
    const m = /^#{1,6}\s+(.+?)\s*#*$/.exec(line.trim());
    const heading = m?.[1] ? plainTitle(m[1]) : "";
    if (heading) return heading.slice(0, 180);
  }
  const firstLine = markdown.split(/\r?\n/).map((l) => plainTitle(l.trim())).find(Boolean);
  if (firstLine) return firstLine.slice(0, 120);
  return fallback.slice(0, 180) || "Document Review";
}

/**
 * Finds explicitly referenced local image/SVG links in Markdown outside fenced and inline code:
 * - Markdown images: `![alt](ref)`
 * - Markdown links pointing directly to image/SVG extensions: `[label](ref.svg)`
 */
export function extractLocalReviewAssets(markdown: string, cwd?: string): LocalAssetCandidate[] {
  const seen = new Set<string>();
  const out: LocalAssetCandidate[] = [];
  let fence: string | null = null;

  for (const line of markdown.split(/\r?\n/)) {
    const t = line.trim();
    const open = /^(`{3,}|~{3,})/.exec(t)?.[1];
    if (fence) {
      if (open && open[0] === fence[0] && open.length >= fence.length && t.slice(open.length).trim() === "") fence = null;
      continue;
    }
    if (open && !(open[0] === "`" && t.slice(open.length).includes("`"))) {
      fence = open;
      continue;
    }
    const noCode = line.replace(/`[^`]*`/g, "");
    for (const m of noCode.matchAll(/(!?)\[[^\]]*\]\(\s*(?:<([^>\n]+)>|([^\s)]+))(?:\s+["'][^"'\n]*["'])?\s*\)/g)) {
      const isImg = m[1] === "!";
      const rawRef = (m[2] ?? m[3] ?? "").trim();
      if (!rawRef || !isMachineRef(rawRef)) continue;
      const mimeType = IMAGE_EXT_MIME[extOf(rawRef)];
      if (!isImg && !mimeType) continue;
      if (seen.has(rawRef)) continue;
      seen.add(rawRef);
      const resolvedPath = resolveRef(cwd ?? "", rawRef) || rawRef;
      out.push({
        originalRef: rawRef,
        resolvedPath,
        filename: fileNameOf(resolvedPath),
        mimeType: mimeType || "",
      });
    }
  }
  return out;
}

function bytesToBase64(bytes: Uint8Array): string {
  let bin = "";
  const chunk = 0x8000;
  for (let i = 0; i < bytes.length; i += chunk) {
    bin += String.fromCharCode(...bytes.subarray(i, i + chunk));
  }
  return btoa(bin);
}

export async function resolveLocalReviewAssets(
  markdown: string,
  mid: string | undefined,
  cwd: string | undefined,
  signal?: AbortSignal,
): Promise<ResolvedReviewAsset[]> {
  const candidates = extractLocalReviewAssets(markdown, cwd);
  if (!candidates.length) return [];
  if (!mid) {
    return candidates.map((c) => ({
      ...c,
      sizeBytes: 0,
      dataBase64: "",
      status: "failed",
    }));
  }

  return Promise.all(
    candidates.map(async (c): Promise<ResolvedReviewAsset> => {
      try {
        const res = await fetchWithAuth(fileDownloadURL(mid, c.resolvedPath, cwd, { inline: true }), { signal });
        if (!res.ok) {
          return { ...c, sizeBytes: 0, dataBase64: "", status: "failed" };
        }
        const rawCt = (res.headers.get("Content-Type") ?? "").split(";")[0].trim().toLowerCase();
        const mimeType = Object.values(IMAGE_EXT_MIME).includes(rawCt) ? rawCt : c.mimeType;
        if (!mimeType || !Object.values(IMAGE_EXT_MIME).includes(mimeType)) {
          return { ...c, mimeType: rawCt || c.mimeType, sizeBytes: 0, dataBase64: "", status: "unsupported" };
        }
        const buf = new Uint8Array(await res.arrayBuffer());
        if (buf.byteLength === 0) {
          return { ...c, mimeType, sizeBytes: 0, dataBase64: "", status: "failed" };
        }
        if (buf.byteLength > MAX_ASSET_BYTES) {
          return { ...c, mimeType, sizeBytes: buf.byteLength, dataBase64: "", status: "too_large" };
        }
        return {
          ...c,
          mimeType,
          sizeBytes: buf.byteLength,
          dataBase64: bytesToBase64(buf),
          status: "ready",
        };
      } catch {
        return { ...c, sizeBytes: 0, dataBase64: "", status: "failed" };
      }
    }),
  );
}

function normalizeAssetRef(raw: string): string {
  return raw
    .trim()
    .replace(/\\/g, "/")
    .replace(/^(\.\/)+/, "")
    .split(/[?#]/)[0];
}

/** Rewrites relative/local image references in snapshot Markdown to authenticated owner asset URLs outside fenced/inline code. */
export function rewriteReviewMarkdownAssets(
  markdown: string,
  reviewId: string,
  assets: readonly { id: string; original_ref: string; filename?: string }[],
): string {
  if (!markdown || !reviewId || assets.length === 0) return markdown;
  const assetByExact = new Map<string, string>();
  const assetByNorm = new Map<string, string>();
  const assetByName = new Map<string, string>();
  for (const a of assets) {
    const ownerURL = withToken(`/api/v1/review-shares/${encodeURIComponent(reviewId)}/assets/${encodeURIComponent(a.id)}`);
    if (!ownerURL) continue;
    assetByExact.set(a.original_ref, ownerURL);
    const norm = normalizeAssetRef(a.original_ref);
    if (norm && !assetByNorm.has(norm)) assetByNorm.set(norm, ownerURL);
    const name = a.filename || fileNameOf(a.original_ref);
    if (name && !assetByName.has(name)) assetByName.set(name, ownerURL);
  }
  const lookup = (ref: string): string | undefined =>
    assetByExact.get(ref) ?? assetByNorm.get(normalizeAssetRef(ref)) ?? assetByName.get(fileNameOf(ref));

  const lines = markdown.split(/\r?\n/);
  let fence: string | null = null;
  const rewritten = lines.map((line) => {
    const trimmed = line.trim();
    const open = /^(`{3,}|~{3,})/.exec(trimmed)?.[1];
    if (fence) {
      if (open && open[0] === fence[0] && open.length >= fence.length && trimmed.slice(open.length).trim() === "") {
        fence = null;
      }
      return line;
    }
    if (open && !(open[0] === "`" && trimmed.slice(open.length).includes("`"))) {
      fence = open;
      return line;
    }
    // Preserve inline code spans while rewriting Markdown links/images outside them.
    return line
      .split(/(`[^`]*`)/g)
      .map((seg, idx) =>
        idx % 2 === 1
          ? seg
          : seg.replace(
              /(!?\[[^\]]*\]\()\s*(?:<([^>\n]+)>|([^\s)]+))(\s+["'][^"'\n]*["'])?(\s*\))/g,
              (full, head: string, angRef: string | undefined, plainRef: string | undefined, title: string | undefined, tail: string) => {
                const rawRef = (angRef ?? plainRef ?? "").trim();
                if (!rawRef || !isMachineRef(rawRef)) return full;
                const mapped = lookup(rawRef);
                if (!mapped) return full;
                const dest = head.startsWith("!") ? mapped : fileOpenRoutePath(mapped);
                return `${head}${dest}${title ?? ""}${tail}`;
              },
            ),
      )
      .join("");
  });
  return rewritten.join("\n");
}
