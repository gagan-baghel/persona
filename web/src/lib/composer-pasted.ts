import { useSyncExternalStore } from "react";
import { credentialOwner, onCredentialChange, subscribeCredentialOwner } from "./api";
import { conversationDeletionScope, conversationKeyDeleted, onConversationDeleted } from "./conversation-deleted";
import { uuid } from "./format";

export interface PastedBlock {
  id: string;
  text: string;
}

const drafts = new Map<string, { scope: string; blocks: PastedBlock[] }>();
const sending = new Set<{ key: string; owner: string; blocks: PastedBlock[] }>();
const listeners = new Set<() => void>();
const EMPTY: PastedBlock[] = [];
const scope = () => `${credentialOwner()}/${conversationDeletionScope()}`;
const emit = () => listeners.forEach((listener) => listener());
const subscribe = (listener: () => void) => {
  listeners.add(listener);
  return () => listeners.delete(listener);
};

export function getComposerPasted(key: string): PastedBlock[] {
  const owner = scope();
  const draft = drafts.get(key);
  return draft && draft.scope === owner && !conversationKeyDeleted(key) ? draft.blocks : EMPTY;
}

export function useComposerPasted(key: string | null): PastedBlock[] {
  return useSyncExternalStore(subscribe, () => key === null ? EMPTY : getComposerPasted(key), () => EMPTY);
}

function put(key: string, blocks: PastedBlock[]) {
  if (blocks.length) drafts.set(key, { scope: scope(), blocks });
  else drafts.delete(key);
  emit();
}

export function addComposerPasted(key: string, text: string): PastedBlock | null {
  if (!text || conversationKeyDeleted(key)) return null;
  const block = { id: uuid(), text };
  put(key, [...getComposerPasted(key), block]);
  return block;
}

export function removeComposerPasted(key: string, id: string): void {
  const live = getComposerPasted(key);
  const rest = live.filter((block) => block.id !== id);
  if (rest.length !== live.length) put(key, rest);
}

export function moveComposerPasted(from: string, to: string): void {
  const blocks = getComposerPasted(from);
  if (from === to || conversationKeyDeleted(to) || !blocks.length) return;
  drafts.delete(from);
  put(to, [...blocks, ...getComposerPasted(to)]);
}

/** Settle the sent snapshot even if the composer has switched conversations or closed. */
export function takeComposerPasted(key: string, sent: readonly PastedBlock[]): (restore: boolean) => void {
  const owner = scope();
  const live = getComposerPasted(key);
  const blocks = live.filter((block) => sent.includes(block));
  const send = { key, owner, blocks };
  if (blocks.length) {
    sending.add(send);
    put(key, live.filter((block) => !sent.includes(block)));
  }
  return (restore) => {
    if (sending.delete(send) && restore && scope() === send.owner && !conversationKeyDeleted(key)) {
      put(key, [...blocks, ...getComposerPasted(key)]);
    }
  };
}

onConversationDeleted((mid, sid) => {
  const key = `${mid}/${sid}`;
  let changed = drafts.delete(key);
  for (const send of sending) {
    if (send.key === key) changed = sending.delete(send);
  }
  if (changed) emit();
});

function clearOwner() {
  const changed = drafts.size || sending.size;
  drafts.clear();
  sending.clear();
  if (changed) emit();
}

if (typeof window === "undefined") onCredentialChange(clearOwner);
else subscribeCredentialOwner(clearOwner);
