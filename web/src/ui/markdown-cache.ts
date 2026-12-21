// Finished Markdown compiled once per content (docs/web/web.md "Markdown cache and on-demand highlighting"). The
// worker (ui/markdown.worker.ts) or the synchronous fallback compiles a finished block to the compact render IR
// (ui/markdown-ir.ts); the IR is kept here in a module-level LRU, so a block drawn again from the same input skips the
// whole parse (micromark, GFM, CJK emphasis, remark-math, rehype-katex, path links, reply images) and draws at once
// from the kept tree: a conversation opened again (ChatView remounts per conversation) or a reply re-rendering for
// another reason. The key is everything the compiled tree depends on: the source text, the remark/plugin set, the
// path-link set and machine/directory/overrides; anything new a tree is made from must join the key, or a kept tree
// is drawn stale. A tree is plain data (elements and text, no React, no functions), so one tree can be drawn in
// several places at once. Streaming and fading blocks are not kept: they change at every update.
import type { RenderRoot } from "./markdown-ir";

/** Rollback switch: off draws every block through <ReactMarkdown> again, as before #2465. */
export const markdownCache = { on: true };

/** At most this many characters of keys (the source, mostly) are kept; the least recently drawn blocks go first. A
 *  compiled tree is smaller than the parsed HAST it came from (~13 bytes of heap per character of Markdown), so this
 *  stays roughly 25 MB at most. */
const MAX_CHARS = 2_000_000;
/** At most this many blocks: well above a long conversation's count, so drawing one again in order does not push out
 *  the blocks it is about to draw (a 200-turn chat has about 600). */
const MAX_BLOCKS = 4_000;
/** A block longer than this is drawn but not kept: one long document would push out a whole chat. */
const MAX_BLOCK_CHARS = MAX_CHARS / 8;

const PREP_MAX_CHARS = 1_000_000;
const PREP_MAX_BLOCKS = 4_000;

const trees = new Map<string, RenderRoot>();
let chars = 0;

/** What preprocessing found (without the compiled tree): the paths the text names and whether it has a formula. Small
 *  enough to keep under its own budget so a remount knows its path-link/KaTeX keys synchronously before compiling. */
export type PreparedInfo = { paths: string[]; hasMath: boolean };
const prepared = new Map<string, PreparedInfo>();
let preparedChars = 0;

/**
 * The key of a block: `plugins` names the rehype plugins that run (their options included), `mid` / `cwd` the link
 * components (none without a machine). Separated by NUL, which neither a machine id, a path nor the plugin names have.
 */
export function markdownKey(md: string, plugins: string, mid: string | undefined, cwd: string | undefined): string {
  return `${plugins}\0${mid ?? ""}\0${mid ? (cwd ?? "\u0001") : ""}\0${md}`;
}

/** The compiled tree kept under `key`, moved to the most-recent end; undefined on a miss. */
export function getCompiledMarkdown(key: string): RenderRoot | undefined {
  const hit = trees.get(key);
  if (!hit) return undefined;
  trees.delete(key);
  trees.set(key, hit);
  return hit;
}

/** Keeps a compiled tree under `key` (unless the block is too long to keep), evicting the least recently drawn blocks. */
export function rememberCompiledMarkdown(key: string, tree: RenderRoot): RenderRoot {
  if (key.length > MAX_BLOCK_CHARS) return tree;
  const previous = trees.get(key);
  if (previous) {
    trees.delete(key);
    chars -= key.length;
  }
  trees.set(key, tree);
  chars += key.length;
  for (const old of trees.keys()) {
    if (chars <= MAX_CHARS && trees.size <= MAX_BLOCKS) break;
    trees.delete(old);
    chars -= old.length;
  }
  return tree;
}

export function getPreparedMarkdown(key: string): PreparedInfo | undefined {
  const hit = prepared.get(key);
  if (!hit) return undefined;
  prepared.delete(key);
  prepared.set(key, hit);
  return hit;
}

export function rememberPreparedMarkdown(key: string, info: PreparedInfo): PreparedInfo {
  if (key.length > MAX_BLOCK_CHARS) return info;
  const previous = prepared.get(key);
  if (previous) {
    prepared.delete(key);
    preparedChars -= key.length;
  }
  prepared.set(key, info);
  preparedChars += key.length;
  for (const old of prepared.keys()) {
    if (preparedChars <= PREP_MAX_CHARS && prepared.size <= PREP_MAX_BLOCKS) break;
    prepared.delete(old);
    preparedChars -= old.length;
  }
  return info;
}


/** Tests: forget every kept tree and preprocessing answer. */
export function forgetMarkdown(): void {
  trees.clear();
  chars = 0;
  prepared.clear();
  preparedChars = 0;
}
