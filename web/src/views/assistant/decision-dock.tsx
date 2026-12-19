import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { decisionKey, decisionPosition, type DecisionCard } from "../../lib/decision-pager";
import { editorVersion, type EditorChange, type EditorDraft, type QuestionDraft } from "../chat/decision-card";

function findCardIndex(cards: readonly DecisionCard[], id: string): number {
  const exact = cards.findIndex(({ interaction }) => interaction.id === id);
  return exact >= 0 ? exact : cards.findIndex(({ interaction }) => interaction.mirror_of === id);
}

export function useDecisionPager(cards: readonly DecisionCard[], focus?: string, onFocus?: () => void) {
  const keys = useMemo(() => cards.map(({ interaction }) => decisionKey(interaction)), [cards]);
  const targetId = focus?.split("\0")[0];
  const [selection, setSelection] = useState<{ key?: string; index: number }>(() => {
    const index = targetId ? findCardIndex(cards, targetId) : -1;
    return index >= 0 ? { key: decisionKey(cards[index].interaction), index } : { index: 0 };
  });
  const [fold, setFold] = useState<{ key: string; reason: "manual" | "scroll"; known: ReadonlySet<string> }>();
  const drafts = useRef(new Map<string, QuestionDraft>()).current;
  const [editors, setEditors] = useState(() => new Map<string, EditorDraft>());
  const versions = useMemo(() => new Map(cards.map(({ interaction }, i) => [keys[i], editorVersion(interaction)])), [cards, keys]);
  const handledFocus = useRef(new Set<string>());
  const markHandled = (value: string | undefined) => {
    if (!value) return;
    const seen = handledFocus.current;
    if (seen.has(value)) return;
    if (seen.size >= 64) {
      const oldest = seen.values().next().value;
      if (oldest !== undefined) seen.delete(oldest);
    }
    seen.add(value);
  };
  const at = decisionPosition(keys, selection.key, selection.index);
  const rememberedIndex = Math.max(at, 0);
  const key = keys[at];
  const collapsedAt = fold ? keys.indexOf(fold.key) : -1;
  const collapsed = collapsedAt >= 0 ? fold?.reason : undefined;
  const open = useCallback(() => setFold(undefined), []);
  const collapseForScroll = useCallback(() => {
    if (key !== undefined) setFold((current) => current ?? { key, reason: "scroll", known: new Set(keys) });
  }, [key, keys]);
  useEffect(() => {
    setEditors((current) => {
      const valid = new Map([...current].filter(([id, draft]) => versions.get(id) === draft.version));
      return valid.size === current.size ? current : valid;
    });
  }, [versions]);
  const edit: EditorChange = (next, expected) => {
    if (!key || (next && versions.get(key) !== next.version)) return;
    setEditors((current) => {
      const before = current.get(key);
      if ((expected && before !== expected) || before === next) return current;
      const updated = new Map(current);
      if (next) updated.set(key, next);
      else updated.delete(key);
      return updated;
    });
  };

  useEffect(() => {
    if (selection.key !== key || selection.index !== rememberedIndex) setSelection({ key, index: rememberedIndex });
    if (collapsedAt < 0 && fold) open();
    for (const draft of drafts.keys()) if (!keys.includes(draft)) drafts.delete(draft);
  }, [collapsedAt, drafts, fold, key, keys, open, rememberedIndex, selection.index, selection.key]);

  useEffect(() => {
    if (!focus || !targetId || handledFocus.current.has(focus)) return;
    const index = findCardIndex(cards, targetId);
    if (index < 0) return;
    markHandled(focus);
    setSelection((prev) => (prev.key === keys[index] && prev.index === index ? prev : { key: keys[index], index }));
    open();
    onFocus?.();
  }, [cards, focus, keys, onFocus, open, targetId]);

  function go(index: number) {
    markHandled(focus);
    if (keys[index] !== undefined) setSelection({ key: keys[index], index });
  }

  function reveal(id: string) {
    const index = findCardIndex(cards, id);
    if (index < 0) return false;
    markHandled(focus);
    setSelection({ key: keys[index], index });
    open();
    return true;
  }

  return {
    at, key, card: cards[at], count: keys.length, collapsed, drafts, editor: editors.get(key), edit, go, reveal, open, collapseForScroll,
    arrived: collapsed && fold ? keys.filter((id) => !fold.known.has(id)).length : 0,
    collapse: () => {
      markHandled(focus);
      if (key !== undefined) setFold({ key, reason: "manual", known: new Set(keys) });
    },
  };
}

export type Pager = ReturnType<typeof useDecisionPager>;
