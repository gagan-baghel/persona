// Put in terminal (docs/web/web.md "Put in terminal"; docs/integrations/terminal.md §19 "Web: Put in terminal"): a
// command in a chat reply goes into a shell of My terminals on one of your computers and is never run; the user presses
// Enter. These are its rules, pure so they are tested without a DOM: when the button is offered, what text goes in,
// which shell takes it, and when the Terminal page types it. No words here: the button (views/chat/PutInTerminal.tsx)
// and the page (views/terminal/pending-paste.ts) say them. Never on the first screen.
import { homeHost, homeSpace, isPlainShell, type HomeRecency } from "./home-terminal";
import type { PaneDTO, PanesResponse } from "./terminals";

// ── when it is offered ───────────────────────────────────

export interface OfferFacts {
  /** The hub opens shells in My terminals (`pane_home_space`). */
  hub: boolean;
  /** This device has full access (the hub refuses a watch's, an answer-only device's and an extension's request). */
  fullDevice: boolean;
  /** Settings › Agents › "Offer Put in terminal on commands in chats" (on unless turned off). */
  setting: boolean;
  /** How many online computers' listings have a host that keeps My terminals (`abilities.home_space`). */
  capable: number;
}

/** Shown only where it can work, and only while the switch is on (principle 2). */
export const offersPutInTerminal = (f: OfferFacts): boolean => f.hub && f.fullDevice && f.setting && f.capable > 0;

// ── the text ─────────────────────────────────────────────

/** The most a command may be, in UTF-8 bytes: a bigger block is no command to put in a shell. */
export const PUT_LIMIT = 16 * 1024;

/** Blocks that show a session (prompts, and the output under them) rather than bare commands. */
const SESSION_LANGUAGES = new Set(["console", "shell-session", "shellsession"]);
/** A user's prompt at the start of a line ("$ ", "% "; alone on a line too). */
const USER_PROMPT = /^[$%](?: |$)/;
/** Root's prompt ("# "), which is also how a comment starts. */
const ROOT_PROMPT = /^#(?: |$)/;
/** A command going on over the next line ("> " under a prompted line). */
const CONTINUATION = /^>(?: |$)/;

/** The lines that carry `prompt`, and the "> " lines right under them, without it; and whether any other line has text. */
function prompted(lines: readonly string[], prompt: RegExp): { commands: string[]; other: boolean } {
  const commands: string[] = [];
  let other = false;
  let open = false; // the line above is a command, which a "> " line continues
  for (const line of lines) {
    const command: boolean = (open && CONTINUATION.test(line)) || (prompt.test(line) && line.slice(2).trim() !== "");
    if (command) commands.push(line.slice(2));
    else if (line.trim()) other = true;
    open = command;
  }
  return { commands, other };
}

/**
 * A console block's commands without their prompts, as a session shows them. With a user's prompt ("$ ", "% ") on any
 * line, the prompted lines and their "> " continuations are the commands, and every other line goes: the output under a
 * command, a blank line, or a "# " comment (never a root prompt beside a user's). Root's "# " is taken for a prompt only
 * when every line with text has it (or continues one): a "# " line beside bare lines may as well be a comment over a
 * command written without a prompt, so that block is left as written, as is one with no prompt at all.
 */
export function withoutPrompts(text: string): string {
  const lines = text.split("\n");
  if (lines.some((l) => USER_PROMPT.test(l))) return prompted(lines, USER_PROMPT).commands.join("\n");
  const root = prompted(lines, ROOT_PROMPT);
  return root.commands.length && !root.other ? root.commands.join("\n") : text;
}

export type Prepared = { text: string; lines: number } | { refused: "empty" | "too_long" };

/** Blank lines before and after the command (with the newline that ends it), and spaces after its last line. */
const trimLines = (s: string) => s.replace(/^(?:[ \t]*\n)+/, "").replace(/\s+$/, "");

/**
 * The text a shell code block puts in a terminal. Line ends become LF; ESC and every other C0 control but tab and newline
 * go (with DEL and the C1 controls), so nothing in it reaches the terminal as a key or an escape sequence (or ends a
 * bracketed paste early); the blank lines around it and the newline that ends it go, so nothing pressed Enter; a
 * console block keeps only its commands, without their prompts (withoutPrompts); a command of one line has its tabs as
 * spaces. Refused when nothing is left, or past PUT_LIMIT.
 */
export function terminalText(raw: string, lang: string): Prepared {
  // eslint-disable-next-line no-control-regex -- the controls are what goes
  let text = trimLines(raw.replace(/\r\n?/g, "\n").replace(/[\u0000-\u0008\u000b-\u001f\u007f-\u009f]/g, ""));
  if (SESSION_LANGUAGES.has(lang.toLowerCase())) text = trimLines(withoutPrompts(text));
  if (!text) return { refused: "empty" };
  const lines = text.split("\n").length;
  // one line is typed as keys, not as a bracketed paste (lib/terminal.ts pasteBytes), and a tab there is the shell's
  // completion, which could change the command before it is seen: it goes in as a space
  if (lines === 1) text = text.replace(/\t/g, " ");
  if (new TextEncoder().encode(text).length > PUT_LIMIT) return { refused: "too_long" };
  return { text, lines };
}

// ── shells ───────────────────────────────────────────────

/** The program a listing names in front of a pane, as a bare lower-case name ("-zsh", "/bin/zsh" → "zsh"). */
export function programOf(foreground: string | undefined): string {
  return (foreground ?? "").trim().replace(/^-/, "").split("/").pop()!.toLowerCase();
}

/** Shells at their prompt: a command typed there waits for Enter. */
const SHELLS = new Set(["zsh", "bash", "fish", "sh"]);
/** Shells whose line editor takes a paste of several lines as one edit by default (bracketed paste), so none of them
 *  runs as it arrives: zsh 5.1+ and fish 2.3+. bash before 5.1 (a Mac's /bin/bash is 3.2) and sh do not. */
const LINES_SHELLS = new Set(["zsh", "fish"]);

export const atShellPrompt = (foreground: string | undefined): boolean => SHELLS.has(programOf(foreground));
export const takesLines = (foreground: string | undefined): boolean => LINES_SHELLS.has(programOf(foreground));

/** A plain shell of the computer's home space, by its terminal id (none: not listed there, or an Agent's). */
export function homePane(resp: PanesResponse | undefined, id: string): PaneDTO | undefined {
  const found = homeSpace(resp);
  return found?.host.panes?.find((p) => p.workspace_id === found.space.id && p.terminal === id && isPlainShell(p));
}

/** Whether a new tab of My terminals would take several lines, from the shells its other tabs show at their prompt (a
 *  new tab starts the same login shell): undefined while none says, false when every one is a shell that does not. */
export function newTabTakesLines(resp: PanesResponse | undefined): boolean | undefined {
  const found = homeSpace(resp);
  const shells = (found?.host.panes ?? []).filter((p) => p.workspace_id === found?.space.id && isPlainShell(p) && atShellPrompt(p.foreground));
  return shells.length ? shells.some((p) => takesLines(p.foreground)) : undefined;
}

// ── which shell takes it ─────────────────────────────────

export type PutTarget =
  /** The shell used last on that computer, at its prompt: the command goes there. */
  | { kind: "shell"; mid: string; id: string }
  /** A new tab of My terminals there (`POST …/panes {home: true, reuse: false, cwd}`), in the Agent's folder from its chat. */
  | { kind: "tab"; mid: string; cwd?: string }
  /** Nothing is put in a terminal; Copy is offered instead, with why: the Agent's computer is offline or cannot keep
   *  My terminals, or the command has several lines and the shell there might run each as it arrives. */
  | { kind: "copy"; why: "offline" | "unable" | "lines"; mid: string }
  /** No computer was used here yet and several can: the Terminal page's own picker chooses, nothing is asked here. */
  | { kind: "choose" };

export interface TargetInput {
  /** The chat: the assistant's, or an Agent's on `mid` working in `cwd`. */
  chat: { assistant: boolean; mid: string; cwd?: string };
  /** The computers on offer (the assistant's, and the Agent's). */
  computers: readonly { id: string; online: boolean }[];
  listings: Readonly<Record<string, PanesResponse | undefined>>;
  /** What this browser used on the Terminal page (lib/home-terminal.ts readRecency). */
  recency: HomeRecency;
  /** The command's lines (terminalText). */
  lines: number;
}

/**
 * Where the command goes. An Agent's chat: a new tab of My terminals on the Agent's computer, starting in its folder (a
 * shell already there could be anywhere; this one is where the Agent worked). The assistant's chat: the shell this browser
 * used last, on the most recently used computer that keeps My terminals, while it sits at a shell's prompt; else a new tab
 * there; with no computer used yet, a new tab on the only one that can, and with several the Terminal page's picker. A
 * command of several lines goes only into zsh or fish (takesLines); a new tab's shell is told by its neighbours.
 */
export function putTarget(i: TargetInput): PutTarget {
  const online = (mid: string) => Boolean(i.computers.find((c) => c.id === mid)?.online);
  const capable = (mid: string) => online(mid) && Boolean(homeHost(i.listings[mid]));
  const several = i.lines > 1;
  const tab = (mid: string, cwd?: string): PutTarget =>
    several && newTabTakesLines(i.listings[mid]) === false ? { kind: "copy", why: "lines", mid } : { kind: "tab", mid, ...(cwd && { cwd }) };
  if (!i.chat.assistant) {
    const mid = i.chat.mid;
    if (!online(mid)) return { kind: "copy", why: "offline", mid };
    return capable(mid) ? tab(mid, i.chat.cwd) : { kind: "copy", why: "unable", mid };
  }
  const used = i.recency.order.find(capable);
  if (used) {
    const last = i.recency.pane[used];
    const pane = last ? homePane(i.listings[used], last) : undefined;
    if (!pane || !atShellPrompt(pane.foreground)) return tab(used);
    return several && !takesLines(pane.foreground) ? { kind: "copy", why: "lines", mid: used } : { kind: "shell", mid: used, id: pane.terminal };
  }
  const all = i.computers.filter((c) => capable(c.id));
  return all.length === 1 ? tab(all[0].id) : { kind: "choose" };
}

// ── when the Terminal page types it ──────────────────────

export interface PasteFacts {
  /** The terminal's feed (views/session/terminal/feed.ts FeedView): keys go in, whether the page asked to drive it, and
   *  what the hub answered. */
  typing: boolean;
  wants: boolean;
  control: "off" | "starting" | "active" | "busy" | "declined" | "fitted";
  /** The computer's listing names the terminal; `foreground` is the program in front of it there ("" when the host could
   *  not say). */
  listed: boolean;
  foreground?: string;
  lines: number;
  /** The terminal is a tab this press opened, whose shell has had no time to run anything else. */
  fresh: boolean;
}

export type PasteStep =
  | "wait"
  | "paste"
  /** Copied instead: another device drives it, this page only watches, a program other than a shell is in front, or the
   *  command has several lines and the shell might run each as it arrives. */
  | { copy: "busy" | "watching" | "program" | "lines"; program?: string };

/**
 * What the Terminal page does with the command waiting for the shell on screen, as its feed and listing say now. It types
 * only into a shell at its prompt, and several lines only into zsh or fish. A host that cannot say what is in front is
 * trusted for one line in a tab this press just opened (it starts a shell), never for a shell that was there before. It
 * waits while the hub is still answering or the listing has not named the shell yet; the command is copied instead once
 * PASTE_WAIT_MS pass (lib/pending-paste.ts).
 */
export function pasteStep(f: PasteFacts): PasteStep {
  if (f.control === "busy") return { copy: "busy" };
  if (f.control === "declined" || !f.wants) return { copy: "watching" };
  if (!f.listed) return "wait";
  const program = programOf(f.foreground);
  if (program && !SHELLS.has(program)) return { copy: "program", program };
  if (!program && (!f.fresh || f.lines > 1)) return "wait"; // a later read may name it
  if (f.lines > 1 && !LINES_SHELLS.has(program)) return { copy: "lines" };
  return f.typing ? "paste" : "wait";
}
