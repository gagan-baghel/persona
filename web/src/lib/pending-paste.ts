// The command Put in terminal (docs/web/web.md "Put in terminal") carries to the Terminal page: set by the chat's button
// just before it opens `/shell/<machine>/<terminal id>`, taken by that page once it has control of the shell
// (views/terminal/pending-paste.ts). In memory only, one at a time: a command is never written to storage, a reload
// forgets it, and a newer one replaces it. One nobody took within PASTE_WAIT_MS is copied instead and said, wherever the
// user is by then, so a command is never lost without a word.
import { t } from "../i18n";
import { copyText, toast, writeClipboard } from "../ui/atoms";

export interface PendingPaste {
  mid: string;
  /** The terminal it goes into ("pane:<pane>"). */
  id: string;
  text: string;
  lines: number;
  /** The computer's name, for what is said. */
  computer: string;
  /** A tab this press opened (lib/put-in-terminal.ts pasteStep). */
  fresh: boolean;
}

/** How long a command waits to be typed before it is copied instead. */
export const PASTE_WAIT_MS = 15_000;

let pending: PendingPaste | null = null;
let deadline: ReturnType<typeof setTimeout> | undefined;
const listeners = new Set<() => void>();
const changed = () => listeners.forEach((l) => l());

/** Copies it and says why; where the browser refuses a copy no tap asked for, the toast's Copy does it. */
export function copyInstead(text: string, why: string): void {
  void writeClipboard(text).then((ok) =>
    ok
      ? toast(t("chat-putinterminal.copied_instead", { why }), "info")
      : toast(t("chat-putinterminal.copy_instead", { why }), "info", { label: t("ui-markdown.copy"), run: () => void copyText(text) }),
  );
}

export function setPendingPaste(p: PendingPaste): void {
  clearTimeout(deadline);
  pending = p;
  deadline = setTimeout(() => {
    if (takePendingPaste(p)) copyInstead(p.text, t("chat-putinterminal.why_timeout", { computer: p.computer }));
  }, PASTE_WAIT_MS);
  changed();
}

/** The command waiting for this terminal, if any (the same object until it changes). */
export function pendingPasteFor(mid: string | undefined, id: string | undefined): PendingPaste | null {
  return pending && pending.mid === mid && pending.id === id ? pending : null;
}

/** Takes it: true for the one caller that does (it is typed or copied once). */
export function takePendingPaste(p: PendingPaste): boolean {
  if (pending !== p) return false;
  pending = null;
  clearTimeout(deadline);
  changed();
  return true;
}

export function subscribePendingPaste(l: () => void): () => void {
  listeners.add(l);
  return () => {
    listeners.delete(l);
  };
}
