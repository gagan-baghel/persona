// An opened outermost work summary keeps its header at the top of the chat while its steps scroll under it, and the
// header leaves with the summary's last step (#32808; work-head.css, WorkGroup.tsx). What makes it stick and says when
// it is stuck loads with the first summary opened (work-head-watch.ts); a jump needs only to know how much it covers.

/** The edge drawn under a stuck header (work-head.css `[data-work-group][data-stuck] > button`, or the row holding it
 *  and the plan's chip, `[data-work-head]`). */
export const EDGE = 7;

/** A group's header: its first child that is not the 1 px mark over it (WorkGroup.tsx). */
export const headOf = (group: Element) => group.querySelector<HTMLElement>(":scope > :not(span)");

/** How far down from the chat's top the stuck header of an opened summary holding `row` reaches (0 for none): a jump
 *  to a row inside an opened summary lands below that header, not under it. */
export function workHeadCover(row: Element): number {
  let cover = 0;
  for (let g = row.closest("[data-work-group]"); g; g = g.parentElement?.closest("[data-work-group]") ?? null) {
    const head = g.hasAttribute("data-pin") ? headOf(g) : null;
    if (head && !head.contains(row)) cover = head.offsetHeight + EDGE;
  }
  return cover;
}
