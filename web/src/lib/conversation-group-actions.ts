// Only the lazily loaded group heading, editor and save flow need these operations.
import { activityOf, backgroundWaiting } from "./format";
import type { FoldedCounts } from "./folded-counts";
import type { ConversationGroup, Session } from "./types";

/** The group a chat with these tags is in: the first group in list order whose tag it carries; "" for none. */
export function groupOf(tags: readonly string[] | undefined, groups: readonly Pick<ConversationGroup, "tag">[]): string {
  return groups.find((g) => tags?.includes(g.tag))?.tag ?? "";
}

/** A chat's tags after moving it into `group` ("" takes it out): every other group tag goes, the rest stay in order,
 *  and the group comes last unless it is there already (the hub's convtags.Moved). */
export function movedTags(tags: readonly string[] | undefined, groups: readonly Pick<ConversationGroup, "tag">[], group: string): string[] {
  const out = (tags ?? []).filter((t) => t === group || !groups.some((g) => g.tag === t));
  if (group && !out.includes(group)) out.push(group);
  return out;
}

/** Moves a group to `index` in the list (a drag), or by one step (the menu's Move up / Move down). */
export function moveGroupTo(groups: readonly ConversationGroup[], tag: string, index: number): ConversationGroup[] {
  const from = groups.findIndex((g) => g.tag === tag);
  if (from < 0 || index < 0 || index >= groups.length || index === from) return groups.slice();
  const next = groups.slice();
  next.splice(index, 0, ...next.splice(from, 1));
  return next;
}

/** Folded heading state tally for a group, matching the sidebar's priority order. */
export function tagGroupFoldedCounts(
  items: readonly Session[],
  counts: ReadonlyMap<string, { needs_you: number; running?: boolean }>,
  isUnread: (s: Session) => boolean,
): FoldedCounts {
  const result: FoldedCounts = { needs_you: 0, working: 0, bg_waiting: 0, unread: 0 };
  for (const s of items) {
    const st = activityOf(s);
    const dc = counts.get(s.session_id);
    if (st === "needs_you" || (dc?.needs_you ?? 0) > 0) result.needs_you++;
    else if (backgroundWaiting(s)) result.bg_waiting++;
    else if (st === "working" || dc?.running) result.working++;
    else if (isUnread(s)) result.unread++;
  }
  return result;
}
