// Edit-only ordering operations (#12017). Keep these out of the module the startup sidebar reads for display.
import type { Session } from "./types";
import { byConversationOrder } from "./conversation-order";

/**
 * Merges reordered visible IDs back into `saved` while keeping hidden IDs anchored before any
 * saved visible ID (e.g. ordinary conversations temporarily hidden because they are pinned) in
 * their original slots, and preserving trailing IDs from wider clients at the end.
 */
function mergeVisibleOrder(visibleIds: readonly string[], saved: readonly string[] | undefined): string[] {
  if (!saved?.length) return [...visibleIds];
  const visibleSet = new Set(visibleIds);
  const uniqueSaved: string[] = [];
  const seenSaved = new Set<string>();
  for (const id of saved) {
    if (id && !seenSaved.has(id)) {
      seenSaved.add(id);
      uniqueSaved.push(id);
    }
  }
  let lastVisibleInSaved = -1;
  for (let i = uniqueSaved.length - 1; i >= 0; i--) {
    if (visibleSet.has(uniqueSaved[i])) {
      lastVisibleInSaved = i;
      break;
    }
  }
  if (lastVisibleInSaved < 0) {
    return [...visibleIds, ...uniqueSaved];
  }
  const out: string[] = [];
  let cursor = 0;
  for (let i = 0; i <= lastVisibleInSaved; i++) {
    const id = uniqueSaved[i];
    if (visibleSet.has(id)) {
      if (cursor < visibleIds.length) out.push(visibleIds[cursor++]);
    } else {
      out.push(id);
    }
  }
  while (cursor < visibleIds.length) out.push(visibleIds[cursor++]);
  for (let i = lastVisibleInSaved + 1; i < uniqueSaved.length; i++) {
    out.push(uniqueSaved[i]);
  }
  return out;
}

/** The complete id order after moving `from` onto `to`'s place. Preserves hidden pinned slots and trailing wider-client IDs. */
export function conversationOrderAfterMove<T extends Pick<Session, "session_id">>(rows: readonly T[], saved: readonly string[] | undefined, from: string, to: string): string[] {
  const ids = byConversationOrder(rows, saved).map((row) => row.session_id);
  const source = ids.indexOf(from), target = ids.indexOf(to);
  if (source >= 0 && target >= 0 && source !== target) ids.splice(target, 0, ...ids.splice(source, 1));
  return mergeVisibleOrder(ids, saved);
}

/** One accessible step, using the same full-list rule as a drag. */
export function conversationOrderAfterStep<T extends Pick<Session, "session_id">>(rows: readonly T[], saved: readonly string[] | undefined, id: string, by: -1 | 1): string[] {
  const ids = byConversationOrder(rows, saved).map((row) => row.session_id);
  const at = ids.indexOf(id), to = at + by;
  if (at < 0 || to < 0 || to >= ids.length) return mergeVisibleOrder(ids, saved);
  return conversationOrderAfterMove(rows, saved, id, ids[to]);
}
