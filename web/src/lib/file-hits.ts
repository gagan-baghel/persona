// What ⌘K's files section draws and acts on without searching (views/palette/FilesSection.tsx): where to search, a hit's
// path and its marked letters. The palette is in the idle tier, so it imports only this; the matcher and the loader
// (lib/file-find.ts) load when the palette first opens somewhere it can search (#20587).
import { joinPath } from "./files";
import type { Route } from "./router";
import { paneCwd, type TermSpace } from "./terminals";

export interface FileHit {
  /** The path as the node listed it: relative to the directory, with `/`. */
  path: string;
  score: number;
  /** Indexes into `path` of the characters that matched (ascending), to draw them. */
  matched: number[];
}

/** A stretch of text to draw, matched or not. */
export interface Run {
  text: string;
  hit: boolean;
}

/** `text` (the part of a hit's path starting at `offset`) cut into runs, the characters the hit matched apart. */
export function highlightRuns(text: string, offset: number, matched: readonly number[]): Run[] {
  const at = new Set(matched);
  const runs: Run[] = [];
  for (let i = 0; i < text.length; i++) {
    const hit = at.has(offset + i);
    const last = runs[runs.length - 1];
    if (last && last.hit === hit) last.text += text[i];
    else runs.push({ text: text[i], hit });
  }
  return runs;
}

/** What Mod+Enter copies: the path as the agent's input takes a file, `@path`. */
export const mentionOf = (hit: Pick<FileHit, "path">) => `@${hit.path}`;

/** Where the user is, as far as files go: a computer and a directory on it. */
export interface FileContext {
  mid: string;
  cwd: string;
}

/**
 * The directory to search: the conversation's (a session, or the pane a tab opens on), or the working directory of
 * the terminal pane the /terminal or /shell page has open. null elsewhere: there is nothing to search in.
 */
export function fileContext(
  route: Route,
  pane: { mid: string; sid: string } | undefined,
  sessionCwd: (mid: string, sid: string) => string | undefined,
  spacesOf: (mid: string) => readonly TermSpace[] | undefined,
): FileContext | null {
  if (pane) {
    const cwd = sessionCwd(pane.mid, pane.sid)?.trim();
    return cwd ? { mid: pane.mid, cwd } : null;
  }
  if ((route.name === "terminal" || route.name === "shell") && route.mid && route.id) {
    const spaces = spacesOf(route.mid);
    const cwd = spaces ? paneCwd(spaces, route.id).trim() : "";
    return cwd ? { mid: route.mid, cwd } : null;
  }
  return null;
}

/** The path the file viewer opens for a hit. */
export function hitPath(ctx: FileContext, hit: Pick<FileHit, "path">): string {
  return joinPath(ctx.cwd, hit.path);
}
