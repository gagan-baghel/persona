/** Where Hand to AI last sent an item from each source (#2121; docs/assistant/inbox.md "Item actions";
 *  spec/fixtures/inbox/handoff_memory.json, which the apps read too): the repository, else the chat, else the sender
 *  (the item's `mutes`). The next item from that source starts on that target, marked Last time; nothing is sent until
 *  the user sends. Kept in this browser for this hub (localStorage is per origin): ids only, the 200 most recent sources,
 *  never synced, forgotten on sign-out. Non-default managers keep their own source keys. */
import type { InboxMuteOption } from "./inbox";
import { handOffStorage, HANDOFF_MEMORY_KEY } from "./handoff-memory-storage";

export { forgetHandOffs, HANDOFF_MEMORY_KEY } from "./handoff-memory-storage";
export const HANDOFF_MEMORY_LIMIT = 200;
/** Most specific first: an item from a repository goes by the repository, not by who wrote it. */
const TAGS = ["repo", "chat", "sender"];

/** "main", "new", "agent:<machine>/<session>" or "conversation:<machine>/<session>". */
export type StoredTarget = string;

interface Entry {
  source: string;
  target: StoredTarget;
}

/** What to preselect: the target, whether it is the remembered one (Last time), and whether a remembered target was gone
 *  so the main chat stands in (said once). */
export interface ResolvedHandOff {
  target: StoredTarget;
  lastTime: boolean;
  gone: boolean;
}

/** The item's source key ("github|repo:example/weather"); null when it has none of the three (a Lark doc, …). */
export function handOffSourceKey(source: string, mutes?: InboxMuteOption[] | null, manager?: string): string | null {
  for (const tag of TAGS) {
    const m = mutes?.find((o) => o.tag === tag && o.value);
    if (m) return `${manager ? `${manager}\u0000` : ""}${source}|${tag}:${m.value}`;
  }
  return null;
}

export function agentTarget(machineId: string, sessionId: string): StoredTarget {
  return `agent:${machineId}/${sessionId}`;
}

export function conversationTarget(machineId: string, sessionId: string): StoredTarget {
  return `conversation:${machineId}/${sessionId}`;
}

function storedPath(stored: string | null | undefined, prefix: string): string | undefined {
  if (!stored?.startsWith(prefix)) return undefined;
  const path = stored.slice(prefix.length);
  const slash = path.indexOf("/");
  return slash > 0 && slash < path.length - 1 ? path : undefined;
}

export const storedAgentPath = (stored: string | null | undefined) => storedPath(stored, "agent:");
export const storedConversationPath = (stored: string | null | undefined) => storedPath(stored, "conversation:");

/** The remembered target while it is still there. A remembered session no longer listed resolves to the main chat
 *  (`gone`); nothing remembered, or a value that doesn't read, is null: the dialog's own default. */
export function resolveHandOff(stored: string | null | undefined, isAgentListed: (path: string) => boolean, isConversationListed = (_path: string) => false): ResolvedHandOff | null {
  if (stored === "main" || stored === "new") return { target: stored, lastTime: true, gone: false };
  if (!stored) return null;
  const agent = storedAgentPath(stored);
  const path = agent ?? storedConversationPath(stored);
  if (!path) return null;
  if (!(agent ? isAgentListed(path) : isConversationListed(path))) return { target: "main", lastTime: false, gone: true };
  return { target: stored, lastTime: true, gone: false };
}

function entries(store: Storage | null): Entry[] {
  if (!store) return [];
  try {
    const list = JSON.parse(store.getItem(HANDOFF_MEMORY_KEY) ?? "[]");
    return Array.isArray(list) ? list.filter((e): e is Entry => typeof e?.source === "string" && typeof e?.target === "string") : [];
  } catch {
    return [];
  }
}

/** Latest first, one per source. */
export function handOffEntries(store?: Storage): Entry[] {
  return entries(store ?? handOffStorage());
}

export function recallHandOff(key: string, store?: Storage): StoredTarget | null {
  return entries(store ?? handOffStorage()).find((e) => e.source === key)?.target ?? null;
}

export function rememberHandOff(key: string, target: StoredTarget, store?: Storage) {
  const s = store ?? handOffStorage();
  if (!s) return;
  const list = [{ source: key, target }, ...entries(s).filter((e) => e.source !== key)].slice(0, HANDOFF_MEMORY_LIMIT);
  try {
    s.setItem(HANDOFF_MEMORY_KEY, JSON.stringify(list));
  } catch {
    // a full or blocked storage only loses the memory
  }
}
