// A conversation row's line under its title, drawn one way in every list that names conversations: the sidebar, All
// Persona chats beside it, the All chats page and ⌘K (#38161). A draft left in a conversation's box reads the same in
// each of them, "Draft: " and the words (#5568), instead of one list saying so and the next showing its last message.
import type { ReactNode } from "react";
import { useLeftDraft } from "../lib/drafts";
import { draftLine } from "../lib/row-line";
import { cx } from "./atoms";

export type RowLineText = { lead?: string; text: string; tone?: "needs" | "reply" };

/** What waits unsent in a conversation's box, as its row's line (lib/row-line.ts draftLine). Undefined while its box is
 *  on screen (you are in it) and when nothing waits. */
export function useDraftLine(s: { machine_id: string; session_id: string }) {
  return draftLine(useLeftDraft(`${s.machine_id}/${s.session_id}`));
}

/** The line itself (lib/row-line.ts rowLine, or a draft): the colored lead, then the words, cut to one line. A list
 *  whose second line is sized its own way passes that line's class (`className`); the lead and the words stay these. */
export function RowLine({ line, draft, className = "truncate text-submeta leading-4 text-ink-3" }: { line: RowLineText; draft: boolean; className?: string }) {
  return (
    <span data-row-line data-draft={draft ? "" : undefined} className={className}>
      {line.lead && <span className={cx("font-medium", line.tone === "reply" ? "text-green" : "text-status-needs-ink")}>{line.lead}</span>}
      {line.text}
    </span>
  );
}

/** A list whose rows show something else under the title (the last message, where it runs): the draft in its place
 *  while one waits, as the sidebar puts it in place of what a conversation asks or did; else `children`. */
export function DraftLineOr({ s, className, children }: { s: { machine_id: string; session_id: string }; className: string; children: ReactNode }) {
  const draft = useDraftLine(s);
  return draft ? <RowLine line={draft} draft className={className} /> : children;
}
