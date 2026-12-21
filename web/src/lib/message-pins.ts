// Per-conversation reading anchor pins persisted in localStorage (#25420).
// Completely orthogonal to global Star (`starred-rows`): zero backend requests, zero model calls,
// and zero dependency on Labs flags. Keeps at most MAX_PINS_PER_CHAT anchors per `${mid}/${sid}` chat.
// The store, its hook, the sync with other tabs and the jump registry are in lib/message-pin-store.ts, which the first
// screen loads; this file keeps the writes and the reads only the message menus and the pinned-messages panel use.
import { useSyncExternalStore } from "react";
import {
  boundText,
  EMPTY_MESSAGE_PINS,
  ensureCache,
  getMessagePins,
  makePinExcerpt,
  MAX_PINS_PER_CHAT,
  MESSAGE_PINS_STORAGE_KEY,
  notify,
  pinChatKey,
  pinJumperListeners,
  pinJumpers,
  subscribe,
  type MessagePin,
  type MessagePinRole,
  type PinJumpTarget,
  type PinMap,
} from "./message-pin-store";

export {
  EMPTY_MESSAGE_PINS,
  getMessagePins,
  makePinExcerpt,
  MAX_PINS_PER_CHAT,
  MESSAGE_PINS_STORAGE_KEY,
  PIN_EXCERPT_MAX,
  PIN_TEXT_MAX,
  pinChatKey,
  registerPinJumper,
  resetMessagePinsForTests,
  useMessagePins,
  type MessagePin,
  type MessagePinRole,
  type PinJumpTarget,
} from "./message-pin-store";

const MAX_STORED_CHATS = 100;

export interface MessagePinSource {
  mid: string;
  sid: string;
  id: string;
  lineId?: string;
  role: MessagePinRole;
  ts?: string;
}

export type PinMessageResult =
  | { ok: true; pin: MessagePin; replaced: boolean }
  | { ok: false; reason: "limit"; max: number }
  | { ok: false; reason: "empty" };

export type TogglePinResult =
  | { action: "pinned"; pin: MessagePin }
  | { action: "unpinned"; pin: MessagePin }
  | { action: "limit"; max: number }
  | { action: "empty" };

function trimChats(map: PinMap, keepKey?: string): void {
  if (map.size <= MAX_STORED_CHATS) return;
  const ranked = [...map.entries()].map(([key, pins]) => ({
    key,
    latest: pins.reduce((acc, p) => Math.max(acc, p.pinnedAt), 0),
  }));
  ranked.sort((a, b) => a.latest - b.latest);
  const excess = map.size - MAX_STORED_CHATS;
  let removed = 0;
  for (const entry of ranked) {
    if (removed >= excess) break;
    if (entry.key === keepKey) continue;
    map.delete(entry.key);
    removed++;
  }
}

function serializeMap(map: PinMap): string {
  const out: Record<string, readonly MessagePin[]> = {};
  for (const [key, pins] of map) {
    if (pins.length > 0) out[key] = pins;
  }
  return JSON.stringify(out);
}

function persist(map: PinMap, keepKey?: string): void {
  if (typeof localStorage === "undefined") return;
  trimChats(map, keepKey);
  if (map.size === 0) {
    try {
      localStorage.removeItem(MESSAGE_PINS_STORAGE_KEY);
    } catch {
      // Storage unavailable (private mode or blocked): keep in-memory state.
    }
    return;
  }
  try {
    localStorage.setItem(MESSAGE_PINS_STORAGE_KEY, serializeMap(map));
  } catch {
    // Quota protection: drop oldest chats and retry once, keeping the active chat intact.
    const ranked = [...map.entries()]
      .filter(([key]) => key !== keepKey)
      .map(([key, pins]) => ({ key, latest: pins.reduce((acc, p) => Math.max(acc, p.pinnedAt), 0) }))
      .sort((a, b) => a.latest - b.latest);
    const dropCount = Math.max(1, Math.ceil(ranked.length / 2));
    for (let i = 0; i < dropCount && i < ranked.length; i++) map.delete(ranked[i]!.key);
    try {
      localStorage.setItem(MESSAGE_PINS_STORAGE_KEY, serializeMap(map));
    } catch {
      // Still full or blocked: stay functional in memory without throwing.
    }
  }
}

export function isMessagePinned(mid: string | undefined, sid: string | undefined, id: string | undefined): boolean {
  if (!mid || !sid || !id) return false;
  return getMessagePins(mid, sid).some((pin) => pin.id === id);
}

export function pinMessage(source: MessagePinSource, text: string, now = Date.now()): PinMessageResult {
  const id = source.id.trim();
  const bounded = boundText(text);
  const excerpt = makePinExcerpt(bounded);
  if (!source.mid || !source.sid || !id || !excerpt) return { ok: false, reason: "empty" };

  const map = ensureCache();
  const key = pinChatKey(source.mid, source.sid);
  const current = map.get(key) ?? EMPTY_MESSAGE_PINS;
  const existingIndex = current.findIndex((pin) => pin.id === id);

  if (existingIndex === -1 && current.length >= MAX_PINS_PER_CHAT) {
    return { ok: false, reason: "limit", max: MAX_PINS_PER_CHAT };
  }

  const nextPin: MessagePin = Object.freeze({
    id,
    role: source.role,
    excerpt,
    text: bounded,
    pinnedAt: existingIndex >= 0 ? current[existingIndex]!.pinnedAt : now,
    ...(source.lineId ? { lineId: source.lineId } : existingIndex >= 0 && current[existingIndex]!.lineId ? { lineId: current[existingIndex]!.lineId } : {}),
    ...(source.ts ? { ts: source.ts } : existingIndex >= 0 && current[existingIndex]!.ts ? { ts: current[existingIndex]!.ts } : {}),
  });

  const nextList = existingIndex >= 0
    ? current.map((pin, index) => (index === existingIndex ? nextPin : pin))
    : [...current, nextPin];

  map.set(key, Object.freeze(nextList));
  persist(map, key);
  notify();
  return { ok: true, pin: nextPin, replaced: existingIndex >= 0 };
}

/** Refresh a pinned message's stored text once full paged text loads (no-op if no longer pinned). */
export function updatePinnedMessageText(mid: string, sid: string, id: string, fullText: string): void {
  if (!mid || !sid || !id) return;
  const map = ensureCache();
  const key = pinChatKey(mid, sid);
  const current = map.get(key);
  if (!current) return;
  const index = current.findIndex((pin) => pin.id === id);
  if (index === -1) return;
  const bounded = boundText(fullText);
  const excerpt = makePinExcerpt(bounded);
  if (!excerpt) return;
  const prev = current[index]!;
  if (prev.text === bounded && prev.excerpt === excerpt) return;
  const updated: MessagePin = Object.freeze({ ...prev, text: bounded, excerpt });
  map.set(key, Object.freeze(current.map((pin, i) => (i === index ? updated : pin))));
  persist(map, key);
  notify();
}

export function unpinMessage(mid: string, sid: string, id: string): MessagePin | null {
  if (!mid || !sid || !id) return null;
  const map = ensureCache();
  const key = pinChatKey(mid, sid);
  const current = map.get(key);
  if (!current) return null;
  const removed = current.find((pin) => pin.id === id) ?? null;
  if (!removed) return null;
  const nextList = current.filter((pin) => pin.id !== id);
  if (nextList.length === 0) map.delete(key);
  else map.set(key, Object.freeze(nextList));
  persist(map, key);
  notify();
  return removed;
}

export function toggleMessagePin(source: MessagePinSource, text: string, now = Date.now()): TogglePinResult {
  const existing = unpinMessage(source.mid, source.sid, source.id);
  if (existing) return { action: "unpinned", pin: existing };
  const result = pinMessage(source, text, now);
  if (!result.ok) {
    return result.reason === "limit"
      ? { action: "limit", max: result.max }
      : { action: "empty" };
  }
  return { action: "pinned", pin: result.pin };
}

export function useIsMessagePinned(mid: string | undefined, sid: string | undefined, id: string | undefined): boolean {
  return useSyncExternalStore(
    subscribe,
    () => isMessagePinned(mid, sid, id),
    () => false,
  );
}

/** Jump the active conversation view back to a pinned/referenced message; returns false if no chat view is mounted. */
export function jumpToConversationMessage(mid: string, sid: string, target: PinJumpTarget): boolean {
  if (!mid || !sid || !target.id) return false;
  const list = pinJumpers.get(pinChatKey(mid, sid));
  const jump = list?.[list.length - 1];
  if (!jump) return false;
  void jump(target);
  return true;
}

export function useHasPinJumper(mid: string, sid: string): boolean {
  return useSyncExternalStore(
    (listener) => {
      pinJumperListeners.add(listener);
      return () => {
        pinJumperListeners.delete(listener);
      };
    },
    () => Boolean(mid && sid && pinJumpers.get(pinChatKey(mid, sid))?.length),
    () => false,
  );
}
