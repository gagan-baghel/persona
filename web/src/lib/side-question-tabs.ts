// Desktop side-question tabs. Closing a tab never deletes its server conversation or its composer draft.
import { useSyncExternalStore } from "react";
import { credentialOwner } from "./api";
import { addQuote, sendDraft, type DraftQuote } from "./drafts";
import { uuid } from "./format";
import { showSide } from "./side-panel";
import { sideParentOf } from "./side-chat";
import type { Session } from "./types";

export interface SideQuestionTab { id: string; draft?: true; source?: string }
const EMPTY: readonly SideQuestionTab[] = [];
const tabs = new Map<string, readonly SideQuestionTab[]>();
const drafts = new Map<string, readonly SideQuestionTab[]>();
const listeners = new Set<() => void>();
const keyOf = (mid: string, sid: string) => `${credentialOwner()}/${mid}/${sid}`;
const notify = () => listeners.forEach((l) => l());
export const sideDraftKey = (mid: string, sid: string, id: string) => `${mid}/${sid}/${id}`;

export function sideQuestionTabs(mid: string, sid: string): readonly SideQuestionTab[] {
  return tabs.get(keyOf(mid, sid)) ?? EMPTY;
}
export function sideQuestionDrafts(mid: string, sid: string): readonly SideQuestionTab[] {
  return drafts.get(keyOf(mid, sid)) ?? EMPTY;
}
export function useSideQuestionTabs(mid: string, sid: string) {
  return useSyncExternalStore((l) => { listeners.add(l); return () => { listeners.delete(l); }; },
    () => sideQuestionTabs(mid, sid), () => EMPTY);
}
export function rememberSideQuestion(mid: string, sid: string, id: string, draft?: true, source?: string) {
  const rows = sideQuestionTabs(mid, sid);
  if (rows.some((r) => r.id === id)) return;
  const entry = { id, draft, source };
  tabs.set(keyOf(mid, sid), [...rows, entry]);
  if (draft && !sideQuestionDrafts(mid, sid).some((r) => r.id === id)) drafts.set(keyOf(mid, sid), [...sideQuestionDrafts(mid, sid), entry]);
  notify();
}
export function closeSideQuestion(mid: string, sid: string, id: string): string | undefined {
  const rows = sideQuestionTabs(mid, sid).filter((r) => r.id !== id);
  tabs.set(keyOf(mid, sid), rows);
  notify();
  return rows.at(-1)?.id;
}
export function replaceSideQuestion(mid: string, sid: string, draft: string, session: string) {
  tabs.set(keyOf(mid, sid), sideQuestionTabs(mid, sid).map((r) => r.id === draft ? { id: session } : r));
  drafts.set(keyOf(mid, sid), sideQuestionDrafts(mid, sid).filter((r) => r.id !== draft));
  notify();
}
export function openSideQuestion(session: Session, quote?: DraftQuote, question?: string) {
  const parent = sideParentOf(session);
  const id = `draft:${uuid()}`;
  const key = sideDraftKey(session.machine_id, parent, id);
  if (question) sendDraft(key, { type: "replace", text: question });
  if (quote) addQuote(key, quote, false);
  rememberSideQuestion(session.machine_id, parent, id, true, session.session_id);
  showSide(session.machine_id, parent, id);
}
