// The Terminal page's tab menu (`/shell`, docs/web/web.md "Terminal" › Tabs; docs/integrations/terminal.md §19): rename and
// close a tab of My terminals from the strip. What closing would stop, where the page goes when the tab on screen
// closes, and the strip as the user's edits leave it before the computer's next listing says so. Pure, no words: the
// page (views/terminal/ShellTabs.tsx) says them. Loaded with the page only.
import { homeSpace, type HomeShell } from "./home-terminal";
import type { PanesResponse } from "./terminals";

// ── what closing a tab stops ─────────────────────────────

/** The shells a tab closes without asking first: at their prompt nothing else runs there. */
export const SHELL_PROGRAMS: readonly string[] = ["zsh", "bash", "fish", "sh"];

/** A pane's program in front as a bare name: "-zsh" (a login shell) and "/bin/zsh" are "zsh"; "" when it does not say. */
export function programName(foreground: string | undefined): string {
  const word = (foreground ?? "").trim().split(/\s+/)[0] ?? "";
  return (word.split("/").pop() ?? "").replace(/^-/, "");
}

/** Whether the program in front is a plain shell at its prompt (unknown is not: it may be anything). */
export const isShellProgram = (foreground: string | undefined) => SHELL_PROGRAMS.includes(programName(foreground).toLowerCase());

/** What closing a tab stops: an Agent (`agent`, its kind as the node reports it, which the page names as the app does)
 *  or a program in front (`program`, "" when a pane does not say what runs there). */
export type TabStops = { agent: string } | { program: string };

/** What closing tab `tabId` of the home space would stop. null: nothing, every pane in it is a shell at its prompt (or
 *  the tab is not listed), so it closes at once. Else the first pane's that is not a shell, and the page asks first. */
export function closeStops(resp: PanesResponse | undefined, tabId: string): TabStops | null {
  const found = homeSpace(resp);
  if (!found) return null;
  for (const p of found.host.panes ?? []) {
    if (p.workspace_id !== found.space.id || p.tab_id !== tabId) continue;
    if (p.agent) return { agent: p.agent };
    if (!isShellProgram(p.foreground)) return { program: programName(p.foreground) };
  }
  return null;
}

/** The terminals in tab `tabId` of the home space (a tab split in two has two). */
export function tabTerminals(resp: PanesResponse | undefined, tabId: string): string[] {
  const found = homeSpace(resp);
  if (!found) return [];
  return (found.host.panes ?? []).filter((p) => p.workspace_id === found.space.id && p.tab_id === tabId).map((p) => p.terminal);
}

/** Where the page goes when tab `tabId` closes while one of its shells is on screen: the next shell to its right in the
 *  strip, else the last one to its left (as a browser's tabs). undefined: no other is left, and the page says the
 *  terminal was closed and offers a new one; it never asks the hub for one by itself. */
export function nextAfterClose(shells: readonly Pick<HomeShell, "id" | "tabId">[], tabId: string): string | undefined {
  const at = shells.findIndex((s) => s.tabId === tabId);
  const after = at < 0 ? undefined : shells.slice(at).find((s) => s.tabId !== tabId);
  return (after ?? shells.filter((s) => s.tabId !== tabId).at(-1))?.id;
}

// ── the strip with the user's edits under way ────────────

/** A shell as the strip draws it: a name sent and not read back yet shown already, a tab on its way out marked. */
export type StripShell = HomeShell & { closing?: boolean };

/** Edits the page made that the computer's listing may not say yet, by `tabKey`. */
export interface TabEdits {
  /** A name asked for: shown at once, gone when the hub refuses it or once the listing is read again after it. */
  names: Readonly<Record<string, string>>;
  /** Tabs asked to close, no answer yet. */
  closing: ReadonlySet<string>;
}

export const NO_EDITS: TabEdits = { names: {}, closing: new Set() };

export const tabKey = (mid: string, tabId: string) => `${mid}\n${tabId}`;

/** The strip on `mid`: names sent shown, tabs being closed marked, and the terminals closed here (`closed`, keys of
 *  lib/home-terminal.ts `terminalKey`) left out while a listing read before the close still has them. */
export function stripShells(shells: readonly HomeShell[], mid: string, edits: TabEdits, closed: ReadonlySet<string>): StripShell[] {
  const out: StripShell[] = [];
  for (const s of shells) {
    if (closed.has(`${mid}\n${s.id}`)) continue;
    const k = tabKey(mid, s.tabId);
    const name = edits.names[k];
    out.push({ ...s, ...(name !== undefined && { label: name }), ...(edits.closing.has(k) && { closing: true }) });
  }
  return out;
}

/** One line: runs of spaces, tabs and newlines made one space, and none at either end. */
const oneLine = (s: string) => s.split(/\s+/).filter(Boolean).join(" ");

/** A name for a tab as the computer keeps it (`tabs/rename`): one line, its runs of whitespace one space, 1–80
 *  characters. Shown at once, it is the name the next listing says. null: none to send (empty, or the name it has). */
export function nextTabName(typed: string | null | undefined, current: string): string | null {
  const name = oneLine(typed ?? "");
  if (!name || name === oneLine(current)) return null;
  return [...name].slice(0, TAB_NAME_MAX).join("").trimEnd();
}

/** The longest tab name the computer takes (server/internal/node/panes_actions.go `maxLabel`; the hub passes it on). */
export const TAB_NAME_MAX = 80;
