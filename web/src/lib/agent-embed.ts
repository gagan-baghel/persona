// Parsing, validation and trust policy for Antigravity `<agent-embed src="file:///...html">` tags.
// Keeps `file://` parsing aligned with `integrations/antigravity/src/file-links.ts`, restricted to `.html` / `.htm`.

export const AGENT_EMBED_MAX_BYTES = 2 * 1024 * 1024;

const WIN_DRIVE_RE = /^\/([A-Za-z])(?::|%3[Aa])\/(.+)$/;
const CTRL_RE = /[\x00-\x1f\x7f]/;
const CTRL_OR_NUL_RE = /[\x00-\x1f\x7f]|%00/i;
const HTML_EXT_RE = /\.(?:html|htm)$/i;

// Matches a standalone `<agent-embed ...></agent-embed>` or `<agent-embed ... />` block with no inner content.
const STANDALONE_EMBED_RE = /^<agent-embed\b([^<>]*?)(?:\/>|>\s*<\/agent-embed>)$/i;
// Extracts HTML attributes (`name="value"` or `name='value'`) inside the opening tag.
const ATTR_RE = /(?:^|\s)([A-Za-z_:][\w:.-]*)\s*=\s*(?:"([^"]*)"|'([^']*)')/g;

function decodeSafe(input: string): string {
  return input.replace(/(?:%[\da-f]{2})+/gi, (match) => {
    const bytes = new Uint8Array(match.length / 3);
    for (let i = 0; i < bytes.length; i++) {
      bytes[i] = parseInt(match.slice(i * 3 + 1, i * 3 + 3), 16);
    }
    try {
      return new TextDecoder("utf-8", { fatal: false }).decode(bytes);
    } catch {
      return match;
    }
  });
}

function normalizePosix(p: string): string {
  const abs = p.startsWith("/");
  const out: string[] = [];
  for (const part of p.split("/")) {
    if (!part || part === ".") continue;
    if (part === "..") {
      if (out.length && out[out.length - 1] !== ".." && out[out.length - 1] !== "~") out.pop();
      else if (!abs) out.push("..");
    } else {
      out.push(part);
    }
  }
  return (abs ? "/" : "") + out.join("/");
}

function normalizeWindowsDrive(drive: string, rest: string): string {
  const out: string[] = [];
  for (const part of rest.split(/[\\/]+/)) {
    if (!part || part === ".") continue;
    if (part === "..") {
      if (out.length) out.pop();
    } else {
      out.push(part);
    }
  }
  return `${drive}:/${out.join("/")}`;
}

/**
 * Parses and validates a `file://` URL from `<agent-embed src="...">` into a normalized local `.html` / `.htm` path.
 * Returns `""` when the URL is malformed, contains control characters or queries, points to an internal hub route,
 * uses a non-local host, or does not end in `.html` / `.htm`.
 */
export function localFileURLToHtmlPath(dest: unknown): string {
  if (typeof dest !== "string" || dest.length <= 8 || !/^file:\/\//i.test(dest) || CTRL_OR_NUL_RE.test(dest)) {
    return "";
  }
  const hash = dest.indexOf("#");
  const raw = hash >= 0 ? dest.slice(7, hash) : dest.slice(7);
  if (raw.includes("?")) return "";
  const path = raw[0] === "/" ? raw : /^localhost\//i.test(raw) ? raw.slice(9) : "";
  if (!path) return "";
  const decoded = decodeSafe(path);
  if (
    /^\/(?:\/|$)/.test(path) ||
    /^\/(?:\/|$)/.test(decoded) ||
    CTRL_RE.test(decoded)
  ) {
    return "";
  }
  const posixCheck = normalizePosix(decoded.replace(/\\/g, "/"));
  if (/^\/api\/v1(?:\/|$)/i.test(posixCheck)) {
    return "";
  }
  const win = WIN_DRIVE_RE.exec(path);
  const normalized = win
    ? normalizeWindowsDrive(win[1], decodeSafe(win[2]))
    : normalizePosix(decoded);
  if (!normalized || !HTML_EXT_RE.test(normalized)) {
    return "";
  }
  return normalized;
}

/**
 * Normalizes a local path (POSIX, `~/...`, or Windows drive) for trust checks.
 */
export function normalizeLocalPath(input: string): string {
  const trimmed = input.trim();
  if (!trimmed || CTRL_RE.test(trimmed)) return "";
  const win = /^([A-Za-z]):[\\/](.*)$/.exec(trimmed);
  if (win) return normalizeWindowsDrive(win[1], win[2]);
  return normalizePosix(trimmed.replace(/\\/g, "/"));
}

const TRUSTED_BRAIN_PATTERNS = [
  /^~\/\.gemini\/antigravity\/brain\/.+/,
  /^\/Users\/([^/]+)\/\.gemini\/antigravity\/brain\/.+/,
  /^\/home\/([^/]+)\/\.gemini\/antigravity\/brain\/.+/,
  /^[A-Za-z]:\/Users\/([^/]+)\/\.gemini\/antigravity\/brain\/.+/i,
] as const;

/**
 * Only HTML files under `~/.gemini/antigravity/brain/` (including macOS `/Users/<user>/...`,
 * Linux `/home/<user>/...`, and Windows `<drive>:/Users/<user>/...`) auto-render by default.
 * Any other path requires an explicit user click first.
 */
export function isTrustedAgentEmbedPath(path: string): boolean {
  const normalized = normalizeLocalPath(path);
  if (!normalized || !HTML_EXT_RE.test(normalized)) return false;
  for (const re of TRUSTED_BRAIN_PATTERNS) {
    const match = re.exec(normalized);
    if (!match) continue;
    const user = match[1];
    if (user !== undefined && (user === "." || user === "..")) return false;
    return true;
  }
  return false;
}

export interface ParsedAgentEmbed {
  rawSrc: string;
  path: string;
}

/**
 * Parses a standalone `<agent-embed src="file:///...html"></agent-embed>` or self-closing tag.
 * Returns `null` if the string is not a standalone embed tag or its `src` fails validation.
 */
export function parseStandaloneAgentEmbedTag(raw: string): ParsedAgentEmbed | null {
  const trimmed = raw.trim();
  if (!trimmed || !trimmed.toLowerCase().startsWith("<agent-embed")) return null;
  const match = STANDALONE_EMBED_RE.exec(trimmed);
  if (!match) return null;
  const attrs = match[1] ?? "";
  let rawSrc = "";
  ATTR_RE.lastIndex = 0;
  for (let m = ATTR_RE.exec(attrs); m; m = ATTR_RE.exec(attrs)) {
    if (m[1].toLowerCase() === "src") {
      rawSrc = (m[2] ?? m[3] ?? "").trim();
      break;
    }
  }
  if (!rawSrc) return null;
  const path = localFileURLToHtmlPath(rawSrc);
  if (!path) return null;
  return { rawSrc, path };
}
