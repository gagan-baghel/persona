// Frames for the page's operations (lib/rum/rum.ts): a long animation frame's timings and the script that held it
// longest, and the intervals between frames while an operation runs (an approximate frame rate).
// A script is named by the app's own chunk (assets/<name>-<hash>.js: the name, and the hash apart, by which the
// manager finds the build's source index), its function name and the character it starts at; any other script, a
// browser extension's included, is `other`. A frame's `invoker` (which names elements) never leaves.

/** A long-animation-frame script, as much of PerformanceScriptTiming as is read. */
export interface ScriptTiming {
  duration: number;
  invokerType?: string;
  sourceURL?: string;
  sourceFunctionName?: string;
  sourceCharPosition?: number;
}

/** A long-animation-frame entry, as much of it as is read. */
export interface LongFrameEntry {
  startTime: number;
  duration: number;
  blockingDuration?: number;
  renderStart?: number;
  styleAndLayoutStart?: number;
  scripts?: readonly ScriptTiming[];
}

/** A frame this long, or longer, is a long frame (lib/web-telemetry.ts LONG_FRAME_MS). */
export const LONG_FRAME_MS = 50;
/** Frame intervals kept per operation at most. */
export const MAX_FRAMES = 600;

const INVOKER_TYPES = new Set(["user-callback", "event-listener", "resolve-promise", "reject-promise", "classic-script", "module-script"]);
const CHUNK = /\/assets\/([A-Za-z0-9_-]+?)-([A-Za-z0-9_-]{8})\.js$/;
const FUNCTION = /^[A-Za-z_$][\w$.]{0,63}$/;

/** The app's chunk a script came from: its name and its file's hash; `other` (no hash) for any other script, "" for
 *  none. */
export function scriptChunk(url: string | undefined, origin: string): { chunk: string; hash?: string } {
  if (!url) return { chunk: "" };
  try {
    const u = new URL(url, origin);
    const m = u.origin === origin ? CHUNK.exec(u.pathname) : null;
    return m ? { chunk: m[1]!, hash: m[2]! } : { chunk: "other" };
  } catch {
    return { chunk: "other" };
  }
}

const ms = (n: number | undefined) => (typeof n === "number" && Number.isFinite(n) && n > 0 ? Math.round(n) : 0);

/** A long frame's attributes: how long it blocked, rendered and laid out, and the longest script's chunk, function,
 *  position and invoker type. */
export function longFrameAttrs(e: LongFrameEntry, origin: string): Record<string, string | number> {
  const end = e.startTime + e.duration;
  const attrs: Record<string, string | number> = { blocking: ms(e.blockingDuration) };
  if (e.renderStart && e.renderStart > 0) attrs.render = ms(end - e.renderStart);
  if (e.styleAndLayoutStart && e.styleAndLayoutStart > 0) attrs.layout = ms(end - e.styleAndLayoutStart);
  const scripts = e.scripts ?? [];
  attrs.scripts = scripts.length;
  let top: ScriptTiming | undefined;
  for (const s of scripts) if (!top || s.duration > top.duration) top = s;
  if (top) {
    const { chunk, hash } = scriptChunk(top.sourceURL, origin);
    attrs.script_ms = ms(top.duration);
    if (chunk) attrs.chunk = chunk;
    attrs.invoker_type = top.invokerType && INVOKER_TYPES.has(top.invokerType) ? top.invokerType : "other";
    // A function's name and place only in the app's own code.
    if (hash) {
      attrs.chunk_hash = hash;
      if (top.sourceFunctionName && FUNCTION.test(top.sourceFunctionName)) attrs.fn = top.sourceFunctionName;
      if (typeof top.sourceCharPosition === "number" && top.sourceCharPosition >= 0) attrs.char_pos = Math.round(top.sourceCharPosition);
    }
  }
  return attrs;
}

/** The intervals between frames while an operation ran: how many, the median, the 95th percentile, the longest, and
 *  how many took more than twice the median (dropped frames). Empty under two frames. */
export function frameStats(intervals: readonly number[]): Record<string, number> {
  if (intervals.length < 2) return {};
  const sorted = [...intervals].sort((a, b) => a - b);
  const at = (q: number) => sorted[Math.min(sorted.length - 1, Math.floor(q * sorted.length))]!;
  const p50 = at(0.5);
  return {
    frames: intervals.length,
    frame_p50: Math.round(p50),
    frame_p95: Math.round(at(0.95)),
    frame_max: Math.round(sorted[sorted.length - 1]!),
    dropped: intervals.filter((i) => i > 2 * p50).length,
  };
}

/** A stretch of typing's times from a key to the next frame painted: how many, the median and the longest. */
export function keyStats(latencies: readonly number[]): Record<string, number> {
  if (latencies.length === 0) return { keys: 0 };
  const sorted = [...latencies].sort((a, b) => a - b);
  return {
    keys: latencies.length,
    key_p50: Math.round(sorted[Math.min(sorted.length - 1, Math.floor(0.5 * sorted.length))]!),
    key_max: Math.round(sorted[sorted.length - 1]!),
  };
}
