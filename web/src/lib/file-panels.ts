// The file and Git panels' helpers and the file viewer's (badges, diff splitting, what a file is drawn as, text and JSON
// preparation): lazily loaded with those panels, apart from lib/files.ts, which the first screen reads (#35560).

import { below, DELIMITED_EXTS, extOf, OFFICE_CONVERTED, OFFICE_RENDERED, WORKBOOK_EXTS, type FileContent, type GitFile, type GitStatus, type ViewKind } from "./files";

// ── Git ───────────────────────────────────────────────────

export const isUntracked = (f: GitFile) => f.index === "?";
export const isConflicted = (f: GitFile) => f.index === "U" || f.worktree === "U";
export const isStaged = (f: GitFile) => !isUntracked(f) && f.index !== ".";
export const hasUnstaged = (f: GitFile) => !isUntracked(f) && f.worktree !== ".";

/** The one letter in the change list: untracked U, conflict !, then the staged change, then the working tree's. */
export function gitLetter(f: GitFile): string {
  if (isUntracked(f)) return "U";
  if (isConflicted(f)) return "!";
  return f.index !== "." ? f.index : f.worktree;
}

export type GitTone = "add" | "del" | "moved" | "changed";

/** How a letter is colored, like editors do: added green, deleted / conflicted red, renamed quiet, the rest changed. */
export function gitTone(letter: string): GitTone {
  if (letter === "A" || letter === "U") return "add";
  if (letter === "D" || letter === "!") return "del";
  if (letter === "R" || letter === "C") return "moved";
  return "changed";
}

/** The letter of a file, or for a folder the letter of the first change inside it; null when unchanged. */
export function gitMark(status: GitStatus | null | undefined, full: string, dir: boolean): string | null {
  if (!status?.is_repo || !status.root || !status.files.length) return null;
  const rel = below(status.root, full);
  if (!rel || !rel.length) return null;
  const r = rel.join("/");
  const f = dir ? status.files.find((x) => x.path.startsWith(r + "/")) : status.files.find((x) => x.path === r);
  return f ? gitLetter(f) : null;
}

/** The Git panel's header badge: commits ahead (↑) and behind (↓) the upstream and `*` for a dirty tree; "" when none. */
export function syncBadge(status: GitStatus | null | undefined): string {
  const parts = aheadBehind(status) ? [aheadBehind(status)] : [];
  if (status?.is_repo && status.files.length > 0) parts.push("*");
  return parts.join(" ");
}

/** "↑2 ↓1": commits ahead of and behind the upstream, "" when level (or not a repository). */
export function aheadBehind(status: GitStatus | null | undefined): string {
  if (!status?.is_repo) return "";
  const parts: string[] = [];
  if ((status.ahead ?? 0) > 0) parts.push(`↑${status.ahead}`);
  if ((status.behind ?? 0) > 0) parts.push(`↓${status.behind}`);
  return parts.join(" ");
}

/** Branch / tag names pointing at a commit ("HEAD -> main, origin/main" → ["main", "origin/main"]). */
export function refNames(refs?: string): string[] {
  return (refs ?? "")
    .split(",")
    .map((r) => r.trim())
    .map((r) => (r.startsWith("HEAD -> ") ? r.slice(8) : r))
    .filter((r) => r && r !== "HEAD");
}

export function diffTotals(files: GitFile[]): { added: number; deleted: number } {
  return files.reduce((t, f) => ({ added: t.added + (f.added || 0), deleted: t.deleted + (f.deleted || 0) }), { added: 0, deleted: 0 });
}

/** Git C-quotes special path bytes even with core.quotepath off (node gitCmd / gitQuote). */
function unquoteGitPath(path: string): string | null {
  const escapes: Record<string, number> = { a: 7, b: 8, t: 9, n: 10, v: 11, f: 12, r: 13, '"': 34, "\\": 92 };
  const bytes: number[] = [];
  for (const token of path.match(/\\(?:[0-7]{1,3}|.)|[^\\]+/g) ?? []) {
    if (!token.startsWith("\\")) bytes.push(...new TextEncoder().encode(token));
    else {
      const byte = /^[0-7]/.test(token[1]) ? parseInt(token.slice(1), 8) : escapes[token[1]];
      if (byte === undefined || byte > 255) return null;
      bytes.push(byte);
    }
  }
  return new TextDecoder("utf-8", { ignoreBOM: true }).decode(new Uint8Array(bytes));
}

/** A multi-file diff (git show) cut into one diff per file, keyed by the new path. */
export function splitDiff(diff: string): Record<string, string> {
  const res: Record<string, string> = Object.create(null);
  let path: string | null = null;
  let buf: string[] = [];
  let hdr = false;
  const unq = (s: string) => (s[0] === '"' ? unquoteGitPath(s.slice(1, -1)) : s);
  const flush = () => {
    if (path !== null) res[path] = buf.join("\n");
  };
  for (const line of diff.split("\n")) {
    if (line.startsWith("diff --git ")) {
      flush();
      buf = [];
      hdr = true;
      // The -z file list uses raw paths; the diff headers may quote the same names.
      const s = line.slice(11);
      const m = (s.length - 1) >> 1;
      const q = / "b\/((?:[^"\\]|\\.)*)"$/.exec(line);
      const i = line.lastIndexOf(" b/");
      path = q ? unquoteGitPath(q[1]) : s.slice(m, m + 3) === " b/" && s.slice(2, m) === s.slice(m + 3) ? s.slice(m + 3) : i >= 0 ? line.slice(i + 3) : null;
    } else if (hdr) {
      if (line.startsWith("@@")) hdr = false;
      else if (/^(rename|copy) to /.test(line)) path = unq(line.replace(/^(rename|copy) to /, ""));
      // git ends a ---/+++ line with a tab when the name has a space (for GNU patch); the tab is not part of the name.
      else if (/^\+\+\+ "?b\//.test(line)) path = unq(line.slice(4).replace(/\t$/, ""))?.slice(2) ?? null;
    }
    buf.push(line);
  }
  flush();
  return res;
}

const VIDEO_EXTS = ["mp4", "m4v", "mov", "webm", "mkv", "ogv", "avi"];
const AUDIO_EXTS = ["mp3", "m4a", "aac", "wav", "flac", "ogg", "oga", "opus", "caf", "aiff", "aif"];

/** How the viewer shows a file. */
export function viewKind(f: FileContent): ViewKind {
  if (f.is_dir) return "directory";
  const mime = f.mime ?? "";
  if (f.text === undefined || f.text === null) {
    if (mime.startsWith("image/")) return "image";
    if (mime.startsWith("video/") || VIDEO_EXTS.includes(extOf(f.name))) return "video";
    if (mime.startsWith("audio/") || AUDIO_EXTS.includes(extOf(f.name))) return "audio";
    if (mime === "application/pdf" || extOf(f.name) === "pdf") return "pdf";
    if (WORKBOOK_EXTS.includes(extOf(f.name))) return "workbook";
    if ([...OFFICE_RENDERED, ...OFFICE_CONVERTED].includes(extOf(f.name))) return "office";
    return "binary";
  }
  const ext = extOf(f.name);
  if (ext === "rtf") return "office"; // RTF is text, but its source is markup nobody reads
  if (ext === "ipynb") return "notebook";
  if (["html", "htm", "xhtml"].includes(ext)) return "html";
  if (ext === "svg") return "image"; // drawn by <img>, where its scripts never run
  if (DELIMITED_EXTS.includes(ext) || mime === "text/csv" || mime === "text/tab-separated-values") return "sheet";
  if (["md", "markdown", "mdx", "mkd"].includes(ext) || mime === "text/markdown") return ext ? "markdown" : "code";
  if (["json", "jsonc", "json5", "geojson", "webmanifest"].includes(ext) || (mime.includes("json") && !["jsonl", "ndjson"].includes(ext))) return "json";
  return "code";
}

/** What a machine can draw a thumbnail of (node file.thumb: images; PDF, video, Office and iWork through Quick Look on
 * a Mac or pdftoppm / ffmpeg elsewhere), as iOS asks (FileThumbnails.extensions). Code and text keep their glyph; an
 * empty file has nothing to draw. */
export function thumbable(name: string, size: number): boolean {
  if (size <= 0) return false;
  const ext = extOf(name);
  return ["png", "jpg", "jpeg", "gif", "webp", "heic", "heif", "tiff", "tif", "bmp", "svg", "avif", "pdf"].includes(ext) || [...VIDEO_EXTS, ...OFFICE_RENDERED, ...OFFICE_CONVERTED, ...WORKBOOK_EXTS].includes(ext);
}

/** Text into lines; a final newline does not make an empty last line. */
export function splitLines(text: string): string[] {
  if (!text) return [];
  const lines = text.split(/\r?\n/);
  if (lines.length > 1 && lines[lines.length - 1] === "") lines.pop();
  return lines;
}

/** Columns a line takes in a monospaced font: wide (CJK, emoji) characters take two. */
export function columns(s: string): number {
  let n = 0;
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i);
    if (c >= 0xd800 && c <= 0xdbff) {
      n += 2;
      i++;
    } else n += c >= 0x1100 && (c <= 0x115f || (c >= 0x2e80 && c <= 0xa4cf) || (c >= 0xac00 && c <= 0xd7a3) || (c >= 0xf900 && c <= 0xfaff) || (c >= 0xfe30 && c <= 0xfe4f) || (c >= 0xff00 && c <= 0xff60) || (c >= 0xffe0 && c <= 0xffe6)) ? 2 : 1;
  }
  return n;
}

/** A blob's bytes from base64. */
export function base64Bytes(data: string): Uint8Array<ArrayBuffer> {
  const bin = atob(data);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

/**
 * JSON re-indented without parsing its values: key order and big numbers stay exactly as written (JSON.parse would
 * put integer-like keys first and round 64-bit ids). Returns null when the text is not valid JSON.
 */
export function prettyJSON(text: string, indent = "  "): string | null {
  try {
    JSON.parse(text);
  } catch {
    return null;
  }
  let out = "";
  let depth = 0;
  const n = text.length;
  for (let i = 0; i < n; i++) {
    const c = text[i];
    if (c === '"') {
      let j = i + 1;
      while (j < n && text[j] !== '"') j += text[j] === "\\" ? 2 : 1;
      out += text.slice(i, j + 1);
      i = j;
    } else if (c === "{" || c === "[") {
      let j = i + 1;
      while (j < n && /\s/.test(text[j])) j++;
      if (text[j] === (c === "{" ? "}" : "]")) {
        out += c + text[j];
        i = j;
      } else {
        depth++;
        out += c + "\n" + indent.repeat(depth);
      }
    } else if (c === "}" || c === "]") {
      depth--;
      out += "\n" + indent.repeat(depth) + c;
    } else if (c === ",") {
      out += ",\n" + indent.repeat(depth);
    } else if (c === ":") {
      out += ": ";
    } else if (!/\s/.test(c)) {
      out += c;
    }
  }
  return out;
}
