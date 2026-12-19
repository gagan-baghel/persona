// Messages typed while the agent works and not yet taken (Session.queued): "Pull back to edit" pulls them all back out of
// Claude and re-queues the others, in order (POST …/queue {keep}, node editQueue; iOS QueueStrip / editQueued).
import { quotePath } from "./attachments";
import { parseQuotes, splitQuotes, type DraftQuote } from "./drafts";
import type { QueuedParts } from "./queue-parse";

export { parseQueued, type QueuedContext, type QueuedParts } from "./queue-parse";

/** The order to re-queue in when message `index` moves `by` places (−1 up, +1 down; #6088): every message, that one moved.
 *  Null when it cannot move that way. */
export function moved(count: number, index: number, by: number): number[] | null {
  return by === 0 ? null : movedTo(count, index, index + by);
}

/** The order to re-queue in when message `from` is put at place `to` (the queue's drag handle, dragged or ↑ ↓ Home End;
 *  #5327): every message, that one moved, the others in their order. Null when it stays or either place is outside. */
export function movedTo(count: number, from: number, to: number): number[] | null {
  if (from === to || from < 0 || from >= count || to < 0 || to >= count) return null;
  const order = Array.from({ length: count }, (_, i) => i);
  order.splice(from, 1);
  order.splice(to, 0, from);
  return order;
}

/** The indexes to re-queue when message `index` is taken out: every other one, in their order. */
export function keepAllBut(count: number, index: number): number[] {
  return Array.from({ length: count }, (_, i) => i).filter((i) => i !== index);
}

/** A queued message's words read as its sent bubble reads them (#27291): the leading quote and comment blocks
 *  (`splitQuotes` / `parseQuotes`, lib/drafts.ts) apart from what was typed after them. No quotes, `rest` the words
 *  as they are, when the words do not start with a `> ` block. */
export function queuedQuotes(text: string): { quotes: DraftQuote[]; rest: string } {
  const split = splitQuotes(text);
  return split ? { quotes: parseQuotes(split.quotes), rest: split.rest } : { quotes: [], rest: text };
}

/** What a pulled-back message puts in the box: its words, then the path of each file that did not go back to its tile
 *  (lib/composer-files.ts restoreFiles). */
export function queuedDraft(p: Pick<QueuedParts, "text" | "files">): string {
  return [p.text, ...p.files.map((f) => quotePath(f.path))].filter(Boolean).join(" ");
}

/** How many of each kind of attachment a queued message carries, for its row's marks (only the kinds it has);
 *  `photosBeside` as in parseQueued. */
export function queuedMarks(p: QueuedParts, photosBeside = 0): { kind: "photo" | "video" | "file" | "context"; count: number }[] {
  const videos = p.files.filter((f) => f.kind === "video").length;
  const marks = [
    { kind: "photo" as const, count: p.photos.length + photosBeside },
    { kind: "video" as const, count: videos },
    { kind: "file" as const, count: p.files.length - videos },
    { kind: "context" as const, count: p.contexts.length },
  ];
  return marks.filter((m) => m.count > 0);
}
