// The command Put in terminal brought to the Terminal page (lib/pending-paste.ts; docs/web/web.md "Put in terminal"):
// typed into the shell on screen without Enter once the page has control of it (`typeText(text, false)`), and said in a
// toast that names the tab and the computer. Copied to the clipboard instead, and said so, when another device holds the
// shell or this page only watches it, a program other than a shell is in front, a command of several lines meets a shell
// that might run each one as it arrives (lib/put-in-terminal.ts pasteStep), or the page will not show that shell (it was
// closed meanwhile, its computer is offline or cannot be read); lib/pending-paste.ts copies one still waiting after
// PASTE_WAIT_MS. Kept out of ShellPage.tsx, which calls it with its address, what it shows for it, and the feed
// PaneTerminal hands it.
import { useEffect, useSyncExternalStore } from "react";
import { t } from "../../i18n";
import { homeShells, type Resolution } from "../../lib/home-terminal";
import { copyInstead, pendingPasteFor, subscribePendingPaste, takePendingPaste, type PendingPaste } from "../../lib/pending-paste";
import { pasteStep, type PasteStep } from "../../lib/put-in-terminal";
import type { PanesResponse } from "../../lib/terminals";
import { toast } from "../../ui/atoms";
import type { TerminalFeed } from "../session/terminal/feed";

const still = () => () => {};

/** Why the command was copied instead of typed, in a sentence. */
function why(step: Exclude<PasteStep, "paste" | "wait">, tab: string): string {
  switch (step.copy) {
    case "busy":
      return t("chat-putinterminal.why_busy", { tab });
    case "watching":
      return t("chat-putinterminal.why_watching", { tab });
    case "program":
      return t("chat-putinterminal.why_program", { tab, program: step.program ?? "" });
    case "lines":
      return t("chat-putinterminal.why_lines", { tab });
  }
}

/**
 * Why the page will not show the shell the command waits for: it was closed meanwhile (the page shows another, or offers a
 * new one), its computer is offline, or the page cannot reach it (its listing failed, an older Persona there, an older
 * hub). Undefined while the page is still on its way to it, or shows it.
 */
export function missedBecause(r: Resolution | null, p: PendingPaste): "gone" | "offline" | "unreachable" | undefined {
  if (!r || r.kind === "loading" || r.kind === "reading") return undefined;
  if (r.kind === "show") return !r.replace && r.mid === p.mid && r.id === p.id ? undefined : "gone";
  if (r.kind === "closed") return "gone";
  return r.kind === "offline" ? "offline" : "unreachable";
}

function missedWords(missed: "gone" | "offline" | "unreachable", computer: string): string {
  switch (missed) {
    case "gone":
      return t("chat-putinterminal.why_gone", { computer });
    case "offline":
      return t("chat-putinterminal.why_offline", { computer });
    case "unreachable":
      return t("chat-putinterminal.why_unreachable", { computer });
  }
}

export function usePendingPaste({ route, resolution, feed, data, touch }: {
  /** The page's address: the terminal a command may be waiting for. */
  route: { mid?: string; id?: string };
  /** What the page shows for it (lib/home-terminal.ts resolveHome; null before the store has loaded). */
  resolution: Resolution | null;
  /** The feed of the shell on screen, once PaneTerminal has one. */
  feed: TerminalFeed | null;
  /** The address's computer's listing (the program in front of each shell). */
  data: PanesResponse | undefined;
  /** A finger is the pointer: the key bar's ⏎ runs it. */
  touch: boolean;
}): void {
  const pending = useSyncExternalStore(subscribePendingPaste, () => pendingPasteFor(route.mid, route.id));
  const missed = pending ? missedBecause(resolution, pending) : undefined;
  const ours = pending && !missed && feed && feed.mid === pending.mid && feed.sid === pending.id ? feed : null;
  const view = useSyncExternalStore(ours?.subscribe ?? still, () => ours?.snapshot() ?? null);

  useEffect(() => {
    if (!pending) return;
    if (missed) {
      if (takePendingPaste(pending)) copyInstead(pending.text, missedWords(missed, pending.computer));
      return;
    }
    if (!ours || !view) return;
    const pane = data?.hosts.flatMap((h) => h.panes ?? []).find((p) => p.terminal === pending.id);
    // an Agent started in that tab meanwhile is in front of its shell
    const front = pane?.agent || pane?.foreground;
    const step = pasteStep({
      typing: view.typing, wants: view.wants, control: view.control, listed: Boolean(pane), foreground: front, lines: pending.lines, fresh: pending.fresh,
    });
    if (step === "wait" || !takePendingPaste(pending)) return;
    const tab = homeShells(data).find((s) => s.id === pending.id)?.label || t("sidebar.nav_shell");
    if (step === "paste") {
      ours.typeText(pending.text, false);
      const computer = pending.computer;
      toast(touch ? t("chat-putinterminal.pasted_touch", { tab, computer }) : t("chat-putinterminal.pasted", { tab, computer }), "ok");
    } else {
      copyInstead(pending.text, why(step, tab));
    }
  }, [pending, missed, ours, view, data, touch]);
}
