// A fold kept per browser (`fold:<key>` is "1" or "0"): the sidebar's sections and the "Terminal" page's tree share it.
import { createContext, useContext, useEffect, useState } from "react";
import { browserStorage } from "./compatibility";
import { foldedNow } from "./fold";
import { foldDecided, FoldMissed, missedFoldAll } from "./fold-all";
import { onFoldAll } from "./sidebar-api";

// follow: until the user folds or opens it, the section takes its default as it is now, not as it was on the first
// render ("Unassigned" is folded only once the todos above it have loaded, #2249); other sections keep their first default.
// holds: the section has the open conversation's row (#2283); it opens when it comes to hold it, without storing that.
// Pass a row key to reopen for a different row after the user has folded the section by hand.
// all: "Collapse / expand all" moves it too; off for the blocks that hold the groups (Pages, Agents, #2524), so folding every
// group still leaves their titles to read.
// scope: the block the group is in, so the block's own "Collapse all" / "Expand all" moves only its groups (#3027); taken from the
// FoldScope around it unless given (a block's own groups, above its provider).
// A group mounting where it was not drawn a moment ago (under a folded group, in a long group's part coming into view)
// takes the "Collapse / expand all" it missed meanwhile (lib/fold-all.ts, #7440).
export const FoldScope = createContext<string | undefined>(undefined);
/** Monotonic generation bumped on explicit "locate current conversation in sidebar" requests.
 *  Folded groups whose `holds` is truthy reopen for that request without altering sibling groups or stored folds. */
export const LocateGeneration = createContext(0);

/** Return the stored choice even when the browser cannot persist it. */
export function saveFold(key: string, folded: boolean) {
  const value = folded ? "1" : "0";
  try { browserStorage()?.setItem(`fold:${key}`, value); } catch { /* storage blocked or full */ }
  foldDecided(key);
  return value;
}

export function loadFold(key: string, scope: string | undefined, since: number | null): string | null {
  const missed = missedFoldAll(key, scope, since);
  if (missed !== undefined) return saveFold(key, missed);
  try { return browserStorage()?.getItem(`fold:${key}`) ?? null; } catch { return null; }
}

export function useFolded(key: string, initial = false, { follow = false, holds = false, all = true, scope, locateGen: explicitLocateGen }: { follow?: boolean; holds?: boolean | string; all?: boolean; scope?: string; locateGen?: number } = {}): [boolean, () => void] {
  const around = useContext(FoldScope);
  const within = scope ?? around;
  const region = useContext(FoldMissed);
  const ctxLocateGen = useContext(LocateGeneration);
  const locateGen = explicitLocateGen ?? ctxLocateGen;
  const read = (k: string) => loadFold(k, within, all ? region.since : null);
  const [stored, setStored] = useState(() => read(key));
  const [first, setFirst] = useState(initial);
  const [opened, setOpened] = useState(Boolean(holds));
  const [held, setHeld] = useState(holds);
  const [seen, setSeen] = useState(key);
  const [seenLocate, setSeenLocate] = useState(locateGen);
  if (seen !== key) {
    // a mounted row given another key (a re-grouping, a renamed space) starts over from that key's fold, as on mount
    setSeen(key);
    setStored(read(key));
    setFirst(initial);
    setOpened(Boolean(holds));
    setHeld(holds);
    setSeenLocate(locateGen);
  } else if (held !== holds) {
    // adjusted while rendering, so the row is laid out (and scrolled to) in the same frame
    setHeld(holds);
    setSeenLocate(locateGen);
    if (holds) setOpened(true);
  } else if (seenLocate !== locateGen) {
    setSeenLocate(locateGen);
    if (holds) setOpened(true);
  }
  const folded = !opened && foldedNow(stored, follow ? initial : first);
  // "Collapse / expand all" (the keyboard shortcut, lib/sidebar-api.ts)
  useEffect(() => all ? onFoldAll((folded) => {
    setStored(saveFold(key, folded));
    setOpened(false);
  }, within) : undefined, [key, all, within]);
  return [
    folded,
    () => {
      setStored(saveFold(key, !folded));
      setOpened(false);
    },
  ];
}
