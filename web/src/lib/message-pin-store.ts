// The per-conversation message pins (#25420) every chat view reads at startup: the anchors kept in localStorage, the
// hook the sticky anchor bar reads them through, the sync with other tabs, and the jump handler each mounted chat view
// registers. Pinning, unpinning and the other writes are in lib/message-pins.ts, which only lazy chunks import, so
// they load with the message menus and the pinned-messages panel instead of on every first screen (src/chunk-groups.ts).
import { useSyncExternalStore } from "react";

export const MESSAGE_PINS_STORAGE_KEY = "persona.chat-message-pins.v1";
export const MAX_PINS_PER_CHAT = 3;
export const PIN_EXCERPT_MAX = 140;
export const PIN_TEXT_MAX = 16_000;

export type MessagePinRole = "assistant" | "user";

export interface MessagePin {
  /** Stable message/item identifier (`item.id` or `UserMessage.id`). */
  id: string;
  /** Optional `ChatLine.id` (`seg:...`) for direct NavRail turn matching. */
  lineId?: string;
  role: MessagePinRole;
  /** Single-line trimmed summary shown in the sticky anchor bar and NavRail preview. */
  excerpt: string;
  /** Bounded full text preserved for side-panel reading without extra network calls. */
  text: string;
  /** Optional original message timestamp. */
  ts?: string;
  /** Epoch milliseconds when this anchor was pinned. */
  pinnedAt: number;
}

export interface PinJumpTarget {
  id: string;
  lineId?: string;
}

export const EMPTY_MESSAGE_PINS: readonly MessagePin[] = Object.freeze([]);

export type PinMap = Map<string, readonly MessagePin[]>;

let cache: PinMap | null = null;
const listeners = new Set<() => void>();

export function notify() {
  for (const listener of listeners) listener();
}

export function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export function pinChatKey(mid: string, sid: string): string {
  return `${mid}/${sid}`;
}

/** Cut `text` to at most `max` UTF-16 units without splitting a surrogate pair. */
function cutUnits(text: string, max: number): string {
  if (text.length <= max) return text;
  const last = text.charCodeAt(max - 1);
  return text.slice(0, last >= 0xd800 && last <= 0xdbff ? max - 1 : max);
}

const HTML_COMMENT = /<!--[\s\S]*?-->/g;
const MARKDOWN_LINK = /\[([^\]]*)\]\([^)]*\)/g;

/** Build a clean, single-line plain excerpt from message text or Markdown. */
export function makePinExcerpt(raw: string, max = PIN_EXCERPT_MAX): string {
  const cleaned = raw
    .replace(HTML_COMMENT, "")
    .replace(MARKDOWN_LINK, "$1")
    .replace(/^#{1,6}\s+/gm, "")
    .replace(/^>\s?/gm, "")
    .replace(/^[-+*]\s+/gm, "")
    .replace(/[*`]/g, "")
    .replace(/\s+/g, " ")
    .trim();
  if (!cleaned) return "";
  if (cleaned.length <= max) return cleaned;
  return `${cutUnits(cleaned, Math.max(1, max - 1)).trimEnd()}…`;
}

export function boundText(raw: string): string {
  const trimmed = raw.trim();
  if (trimmed.length <= PIN_TEXT_MAX) return trimmed;
  return cutUnits(trimmed, PIN_TEXT_MAX);
}

function parsePin(entry: unknown): MessagePin | null {
  if (!entry || typeof entry !== "object") return null;
  const obj = entry as Record<string, unknown>;
  if (typeof obj.id !== "string" || !obj.id.trim()) return null;
  if (obj.role !== "assistant" && obj.role !== "user") return null;
  const rawText = typeof obj.text === "string" ? boundText(obj.text) : "";
  const rawExcerpt = typeof obj.excerpt === "string" ? obj.excerpt.trim() : "";
  const excerpt = rawExcerpt ? cutUnits(rawExcerpt, PIN_EXCERPT_MAX) : makePinExcerpt(rawText);
  if (!excerpt && !rawText) return null;
  const pinnedAt = typeof obj.pinnedAt === "number" && Number.isFinite(obj.pinnedAt) ? obj.pinnedAt : 0;
  const pin: MessagePin = {
    id: obj.id,
    role: obj.role,
    excerpt: excerpt || cutUnits(rawText, PIN_EXCERPT_MAX),
    text: rawText || excerpt,
    pinnedAt,
  };
  if (typeof obj.lineId === "string" && obj.lineId.trim()) pin.lineId = obj.lineId;
  if (typeof obj.ts === "string" && obj.ts.trim()) pin.ts = obj.ts;
  return Object.freeze(pin);
}

function readFromStorage(): PinMap {
  const map: PinMap = new Map();
  if (typeof localStorage === "undefined") return map;
  let raw: string | null = null;
  try {
    raw = localStorage.getItem(MESSAGE_PINS_STORAGE_KEY);
  } catch {
    return map;
  }
  if (!raw) return map;
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return map;
  }
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return map;
  for (const [chatKey, value] of Object.entries(parsed as Record<string, unknown>)) {
    if (!chatKey || !Array.isArray(value)) continue;
    const seen = new Set<string>();
    const list: MessagePin[] = [];
    for (const item of value) {
      const pin = parsePin(item);
      if (!pin || seen.has(pin.id)) continue;
      seen.add(pin.id);
      list.push(pin);
      if (list.length >= MAX_PINS_PER_CHAT) break;
    }
    if (list.length > 0) map.set(chatKey, Object.freeze(list));
  }
  return map;
}

export function ensureCache(): PinMap {
  if (!cache) cache = readFromStorage();
  return cache;
}

export function getMessagePins(mid: string, sid: string): readonly MessagePin[] {
  if (!mid || !sid) return EMPTY_MESSAGE_PINS;
  return ensureCache().get(pinChatKey(mid, sid)) ?? EMPTY_MESSAGE_PINS;
}

export function useMessagePins(mid: string, sid: string): readonly MessagePin[] {
  return useSyncExternalStore(
    subscribe,
    () => getMessagePins(mid, sid),
    () => EMPTY_MESSAGE_PINS,
  );
}

/** Sync across tabs when another tab updates or clears message pins. */
if (typeof window !== "undefined") {
  window.addEventListener("storage", (e) => {
    if (e.key === null || e.key === MESSAGE_PINS_STORAGE_KEY) {
      cache = readFromStorage();
      notify();
    }
  });
}

type PinJumper = (target: PinJumpTarget) => void | Promise<unknown>;
export const pinJumpers = new Map<string, PinJumper[]>();
export const pinJumperListeners = new Set<() => void>();

function notifyPinJumpers(): void {
  for (const listener of pinJumperListeners) listener();
}

/** Register the mounted chat view's scroll-and-highlight handler so the side panel can locate the original message. */
export function registerPinJumper(mid: string, sid: string, jump: PinJumper): () => void {
  if (!mid || !sid) return () => {};
  const key = pinChatKey(mid, sid);
  pinJumpers.set(key, [...(pinJumpers.get(key) ?? []), jump]);
  notifyPinJumpers();
  return () => {
    const rest = (pinJumpers.get(key) ?? []).filter((fn) => fn !== jump);
    if (rest.length > 0) pinJumpers.set(key, rest);
    else pinJumpers.delete(key);
    notifyPinJumpers();
  };
}

/** Test-only helper to reset both in-memory cache and localStorage state. */
export function resetMessagePinsForTests(): void {
  cache = new Map();
  pinJumpers.clear();
  if (typeof localStorage !== "undefined") {
    try {
      localStorage.removeItem(MESSAGE_PINS_STORAGE_KEY);
    } catch {
      // ignore
    }
  }
  notify();
  notifyPinJumpers();
}
