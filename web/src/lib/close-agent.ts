// "Close…" on an Agent (#7125, docs/web/web.md "Archived agents"): every place that closes an Agent opens the one
// dialog (views/chat/SessionDialogs.tsx CloseAgentDialog, mounted by views/CloseAgentHost.tsx): its row menu, the chat's
// ⋯, and "Close pane" on the pane it runs in (the Agents tree, the Terminal page, the command palette), so a busy agent
// is never closed without the warning. What the dialog does is lib/agent-archives.ts closeOffer.
import type { Session } from "./types";

const openers = new Set<(s: Session) => void>();

/** Opens "Close…" for session s (the app shell listens); the dialog reads the latest row of it as it goes. */
export function openCloseAgent(s: Session) {
  openers.forEach((l) => l(s));
}

export function onOpenCloseAgent(l: (s: Session) => void) {
  openers.add(l);
  return () => {
    openers.delete(l);
  };
}
