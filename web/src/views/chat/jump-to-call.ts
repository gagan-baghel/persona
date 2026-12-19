// Jumping to a tool call loads its fold and waits for the row to settle on demand.
import type { Item } from "../../lib/types";
import { openFoldRange } from "./expanded";
import { openToCall } from "./jump";

/** Finds the call and opens what it is in. A long chat's first page folds runs of work (fold_work): a call not among
 *  the steps drawn may be in one of `folds`, which are fetched newest first (`expand`, then `settle` for the exchanges
 *  to redraw) until it shows up. False: it is not in the loaded history. */
export async function seekCall(scope: string, call: string, folds: Item[], expand: (f: Item) => Promise<boolean | void>, settle: () => Promise<void>): Promise<boolean> {
  if (openToCall(scope, call)) return true;
  for (const f of folds.filter((i) => i.kind === "fold" && i.fold).reverse()) {
    openFoldRange(scope, f.seq, f.fold!.through_seq); // its steps land in open groups
    try {
      await expand(f);
    } catch {
      return false;
    }
    await settle();
    if (openToCall(scope, call)) return true;
  }
  return false;
}

export async function landOnCall({ call, scope, items, expand, current, scroller, start, land }: {
  call: string;
  scope: string;
  items: Item[];
  expand: (item: Item) => Promise<boolean | void>;
  current: () => boolean;
  scroller: () => HTMLElement | null;
  start: () => void;
  land: (row: HTMLElement, topOffset: number) => void;
}): Promise<boolean> {
  const frame = () => new Promise<void>((r) => requestAnimationFrame(() => r()));
  if (!current() || !(await seekCall(scope, call, items, expand, frame)) || !current()) return false;
  start();
  // Wait for the newly opened groups to settle in the chat's own scroller.
  let row: HTMLElement | null = null;
  let last = NaN;
  for (let still = 0, n = 0; n < 40 && still < 3; n++) {
    await frame();
    if (!current()) return false;
    row = scroller()?.querySelector<HTMLElement>(`[data-tool-use="${CSS.escape(call)}"]`) ?? null;
    const top = row?.getBoundingClientRect().top ?? NaN;
    still = row && Math.abs(top - last) < 0.5 ? still + 1 : 0;
    last = top;
  }
  const sc = scroller();
  if (!row || !sc) return false;
  land(row, -(sc.clientHeight - row.getBoundingClientRect().height) / 2);
  row.animate?.([{ backgroundColor: "var(--accent-tint)" }, { backgroundColor: "transparent" }], { duration: 1800, easing: "ease-out" });
  return true;
}
