// Walk this conversation's sent messages with ↑ / ↓, or search all conversations with Ctrl+R (#2434).
import { useEffect, useLayoutEffect, useRef, useState, type RefObject } from "react";
import { hasFinePointer } from "../../lib/viewport";
import { canRecall, opensSearch, readHistory, recallStep, recordSent } from "../../lib/send-history";
import type { InlineDocument } from "../../lib/inline-mentions";
import type { InlineMentionInputHandle } from "./InlineMentionInput";

interface Recall {
  key: string;
  doc: InlineDocument;
  text: string;
  previous: string;
  position: number;
  count: number;
}

export function useSendHistory({ draftKey, draft, doc, editorText, replaceDraft, setCaret, input, disabled }: {
  draftKey: string;
  draft: string;
  doc: InlineDocument;
  editorText: string;
  replaceDraft: (text: string) => InlineDocument;
  setCaret: (at: number) => void;
  input: RefObject<InlineMentionInputHandle | null>;
  disabled?: boolean;
}) {
  const [searching, setSearching] = useState(false);
  // Only this document instance is a recall. Editing back to the same words is still a draft.
  const shown = useRef<Recall | null>(null);
  const selectionFor = useRef<InlineDocument | null>(null);
  const dismissedWithEscape = useRef(false);
  const recall = shown.current?.key === draftKey && shown.current.doc === doc ? shown.current : null;

  useEffect(() => {
    setSearching(false);
    dismissedWithEscape.current = false;
  }, [draftKey]);

  useLayoutEffect(() => {
    if (selectionFor.current !== doc) return;
    selectionFor.current = null;
    const end = editorText.length;
    input.current?.focus({ preventScroll: true });
    input.current?.setSelectionRange(end, end);
    setCaret(end);
  }, [doc, editorText, input, setCaret]);

  const place = (text: string) => {
    const next = replaceDraft(text);
    selectionFor.current = next;
    return next;
  };
  const show = (text: string, position: number, count: number) => {
    shown.current = { key: draftKey, doc: place(text), text, previous: recall?.previous ?? draft, position, count };
  };
  const clear = () => {
    if (!recall) return;
    shown.current = null;
    place(recall.previous);
  };

  return {
    searching,
    recall,
    clear,
    previousDraft: (value: InlineDocument) => shown.current?.doc === value ? shown.current.previous : undefined,
    dismissOnEscape: (e: React.KeyboardEvent<HTMLElement>) => {
      if (e.key !== "Escape") return false;
      if (!e.repeat) dismissedWithEscape.current = false;
      if (!recall && !dismissedWithEscape.current) return false;
      // Holding the key used to dismiss a recall must not interrupt the running turn.
      dismissedWithEscape.current = true;
      e.preventDefault();
      e.stopPropagation();
      clear();
      return true;
    },
    onKeyDown: (e: React.KeyboardEvent<HTMLElement>) => {
      if (disabled || !hasFinePointer()) return false;
      if (opensSearch(e)) {
        e.preventDefault();
        setSearching(true);
        return true;
      }
      if ((e.key !== "ArrowUp" && e.key !== "ArrowDown") || e.shiftKey || e.ctrlKey || e.altKey || e.metaKey) return false;
      const dir = e.key === "ArrowUp" ? "up" : "down";
      const [start, end] = input.current?.selection() ?? [0, 0];
      if (start !== end || !canRecall({
        draft,
        shown: recall?.count ? draft : null,
        dir,
        firstLine: !editorText.slice(0, start).includes("\n"),
        lastLine: !editorText.slice(end).includes("\n"),
      })) return false;
      const list = readHistory(draftKey);
      const at = recall ? list.findLastIndex((entry) => entry.text === recall.text) : -1;
      if (!list.length || (at < 0 && dir === "down")) return false;
      const next = recallStep(list.length, at, dir);
      e.preventDefault();
      if (next < 0) clear();
      else show(list[next].text, list.length - next, list.length);
      return true;
    },
    record: (text: string) => recordSent(draftKey, text),
    pick: (text: string) => {
      setSearching(false);
      show(text, 0, 0);
    },
    closeSearch: () => {
      setSearching(false);
      requestAnimationFrame(() => input.current?.focus({ preventScroll: true }));
    },
  };
}
