import { api, sessionPath } from "./api";
import { insideFold, mergeItems } from "./turns";
import type { Item, ItemsPage } from "./types";

export interface ExpandedBackgroundFold {
  items: Item[];
  more: boolean;
  nextFrom?: number;
}

/** Fetch one range page of a server-side KindFold(scope="background") with fold_work=1&lazy_images=1. */
export async function fetchBackgroundFoldPage(opts: {
  mid: string;
  sid: string;
  fold: Item;
  cached?: ExpandedBackgroundFold;
  continueFrom?: number;
  clearFloor?: number;
  signal: AbortSignal;
  track: (p: Promise<ItemsPage>) => Promise<ItemsPage>;
}): Promise<ExpandedBackgroundFold> {
  const { mid, sid, fold, cached, continueFrom, clearFloor, signal, track } = opts;
  const from = continueFrom ?? fold.seq;
  const through = fold.fold!.through_seq;
  const include = clearFloor !== undefined && fold.seq <= clearFloor ? "&include_before_clear=1" : "";
  const p = await track(
    api<ItemsPage>(`${sessionPath(mid, sid)}/items?from_seq=${from}&through_seq=${through}&fold_work=1&lazy_images=1${include}`, { signal }),
  );
  const batch = p.items ?? [];
  const expandedItems = batch.filter((i) => insideFold(i, fold) && !(i.kind === "fold" && i.fold?.scope === "background"));
  const merged = cached ? mergeItems(cached.items, expandedItems) : expandedItems;
  const lastSeq = batch.length ? batch[batch.length - 1].seq : undefined;
  const nextFrom = p.more && lastSeq !== undefined && lastSeq >= from ? lastSeq + 1 : undefined;
  return { items: merged, more: Boolean(p.more && nextFrom !== undefined && nextFrom <= through), nextFrom };
}

/** Expand an inner scope="work" fold nested inside an already-expanded background fold. */
export async function fetchBackgroundInnerFold(opts: {
  mid: string;
  sid: string;
  innerFold: Item;
  clearFloor?: number;
  signal: AbortSignal;
  track: (p: Promise<ItemsPage>) => Promise<ItemsPage>;
  isCurrent: () => boolean;
}): Promise<{ items: Item[]; complete: boolean } | null> {
  const { mid, sid, innerFold, clearFloor, signal, track, isCurrent } = opts;
  const through = innerFold.fold!.through_seq;
  let from = innerFold.seq;
  const collected: Item[] = [];
  let complete = false;
  for (let n = 0; n < 20; n++) {
    const include = clearFloor !== undefined && innerFold.seq <= clearFloor ? "&include_before_clear=1" : "";
    const p = await track(
      api<ItemsPage>(`${sessionPath(mid, sid)}/items?from_seq=${from}&through_seq=${through}&lazy_images=1${include}`, { signal }),
    );
    if (!isCurrent()) return null;
    const batch = p.items ?? [];
    for (const row of batch) collected.push(row);
    if (!p.more || !batch.length) {
      complete = !p.more;
      break;
    }
    from = batch[batch.length - 1].seq + 1;
  }
  return { items: collected.filter((i) => insideFold(i, innerFold)), complete };
}
