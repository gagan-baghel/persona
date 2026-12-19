// Per-browser persisted fold state for dynamic pinned tag groups in the sidebar (`fold:tag-group:<encoded-tag>`).
// Uses the same storage, fold-all, and active-row reveal rules as useFolded without calling hooks in a dynamic loop.
import { useCallback, useContext, useEffect, useState } from "react";
import { tagGroupFoldKey, type ConversationTagGroup } from "./conversation-groups";
import { foldedNow } from "./fold";
import { FoldMissed } from "./fold-all";
import { onFoldAll } from "./sidebar-api";
import type { Session } from "./types";
import { FoldScope, loadFold, LocateGeneration, saveFold } from "./use-folded";

interface Fold {
  stored: string | null;
  active: boolean;
  opened: boolean;
  empty: boolean;
}

function isClosed(fold: Fold) {
  return !fold.opened && foldedNow(fold.stored, fold.empty);
}

function choose(tag: string, fold: Fold, folded: boolean): Fold {
  return { ...fold, stored: saveFold(tagGroupFoldKey(tag), folded), opened: false };
}

export function useTagGroupFolds<T extends Pick<Session, "session_id" | "tags">>(
  groups: readonly ConversationTagGroup<T>[],
  activeKey: string,
  explicitLocateGen?: number,
): { isFolded: (tag: string) => boolean; toggle: (tag: string) => void } {
  const within = useContext(FoldScope);
  const region = useContext(FoldMissed);
  const ctxLocateGen = useContext(LocateGeneration);
  const locateGen = explicitLocateGen ?? ctxLocateGen;
  const [folds, setFolds] = useState(() => new Map<string, Fold>());
  const [seen, setSeen] = useState(locateGen);
  if (locateGen !== seen) setSeen(locateGen);

  // Names come from users. A Map keeps every name distinct, including "constructor".
  // Reveal during render so the active row is present for the layout that locates it.
  const next = new Map<string, Fold>();
  let changed = false;
  for (const { tag, items } of groups) {
    if (next.has(tag)) continue;
    const prev = folds.get(tag);
    const active = items.some(c => activeKey === `j:${c.session_id}`);
    const empty = items.length === 0;
    const opened = !!prev?.opened || (active && (!prev?.active || locateGen !== seen));
    if (prev && prev.active === active && prev.opened === opened && prev.empty === empty) {
      next.set(tag, prev);
    } else {
      const stored = prev ? prev.stored : loadFold(tagGroupFoldKey(tag), within, region.since);
      next.set(tag, { stored, active, opened, empty });
      changed = true;
    }
  }
  if (changed || next.size !== folds.size) setFolds(next);

  useEffect(() => onFoldAll(folded => {
    setFolds(prev => {
      const updated = new Map(prev);
      for (const [tag, fold] of prev) updated.set(tag, choose(tag, fold, folded));
      return updated;
    });
  }, within), [within]);

  const isFolded = useCallback((tag: string) => {
    const fold = folds.get(tag);
    return !!fold && isClosed(fold);
  }, [folds]);

  const toggle = useCallback((tag: string) => {
    setFolds(prev => {
      const fold = prev.get(tag);
      return fold ? new Map(prev).set(tag, choose(tag, fold, !isClosed(fold))) : prev;
    });
  }, []);

  return { isFolded, toggle };
}
