// The last complete assistant response, restored while the hub reads it again on a full reload.
// It is a display snapshot, never an authority: refreshAssistant applies the fresh response through
// the same request ordering as before. The feed cache's scope partitions it by hub and credential.
import { availableConversation } from "./conversation-deleted";
import { feedCacheScope, fingerprint, scopedKey } from "./feed-cache";
import type { AssistantInfo, ConversationPin } from "./types";

const VERSION = 1;
const PREFIX = "assistant-view:";

export interface AssistantSnapshot {
  /** The actual manager, including the default whose request used no manager header. */
  manager: string;
  assistant: AssistantInfo;
}

const key = (page: string) => scopedKey(feedCacheScope(), `${PREFIX}${fingerprint(page)}`);
const object = (value: unknown): value is Record<string, unknown> => !!value && typeof value === "object" && !Array.isArray(value);
const strings = (value: unknown) => value === undefined || (Array.isArray(value) && value.every((item) => typeof item === "string"));

/** Validates and deduplicates wire `pinned_conversations` references (first occurrence wins). */
export function normalizeConversationPins(value: unknown): ConversationPin[] | undefined {
  if (value === undefined || value === null) return undefined;
  if (!Array.isArray(value)) return undefined;
  const seen = new Set<string>();
  const out: ConversationPin[] = [];
  for (const item of value) {
    if (!object(item) || typeof item.conversation_id !== "string" || typeof item.machine_id !== "string") continue;
    const conversation_id = item.conversation_id.trim();
    const machine_id = item.machine_id.trim();
    if (!conversation_id || seen.has(conversation_id)) continue;
    seen.add(conversation_id);
    out.push({ conversation_id, machine_id });
  }
  return out;
}

/** Strips roles that cannot coexist with pins (`main`, `background_supervisor`, and in legacy mode `leaders`). */
export function filterOrdinaryPins(
  pins: readonly ConversationPin[] | undefined,
  roles: Pick<AssistantInfo, "main" | "background_supervisor" | "leaders" | "conversation_pins_orthogonal">,
): ConversationPin[] | undefined {
  if (pins === undefined) return undefined;
  const excluded = new Set<string>();
  if (roles.main) excluded.add(roles.main);
  if (roles.background_supervisor) excluded.add(roles.background_supervisor);
  if (roles.conversation_pins_orthogonal !== true) {
    for (const id of roles.leaders ?? []) if (id) excluded.add(id);
  }
  const seen = new Set<string>();
  const out: ConversationPin[] = [];
  for (const pin of pins) {
    const id = pin.conversation_id?.trim();
    if (!id || excluded.has(id) || seen.has(id)) continue;
    seen.add(id);
    out.push({ conversation_id: id, machine_id: pin.machine_id?.trim() ?? "" });
  }
  return out;
}

const validPins = (value: unknown) =>
  value === undefined || (Array.isArray(value) && value.every((item) => object(item) && typeof item.conversation_id === "string" && typeof item.machine_id === "string"));

/** page is the explicit manager, or "" for the default whose roster identity may not be known yet. */
export function readAssistantSnapshot(page: string): AssistantSnapshot | null {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(key(page) ?? "") ?? "null");
    if (!object(value) || value.version !== VERSION || typeof value.manager !== "string" || !object(value.assistant)) return null;
    if (page && value.manager !== page) return null;
    const assistant = value.assistant;
    if (typeof assistant.machine_id !== "string" || (assistant.main !== undefined && typeof assistant.main !== "string")
      || !Array.isArray(assistant.conversations) || !strings(assistant.leaders) || !strings(assistant.conversation_order) || !strings(assistant.labs_seen)
      || !validPins(assistant.pinned_conversations)
      || (assistant.conversation_pins_supported !== undefined && typeof assistant.conversation_pins_supported !== "boolean")
      || (assistant.conversation_pins_orthogonal !== undefined && typeof assistant.conversation_pins_orthogonal !== "boolean")) return null;
    if (!assistant.conversations.every((row) => object(row) && typeof row.machine_id === "string" && typeof row.session_id === "string")) return null;
    const pinned_conversations = filterOrdinaryPins(
      normalizeConversationPins(assistant.pinned_conversations),
      assistant as unknown as Pick<AssistantInfo, "main" | "background_supervisor" | "leaders" | "conversation_pins_orthogonal">,
    );
    // Display snapshot only: never treat a cached capability flag as live write authorization on reload/rollback.
    return {
      manager: value.manager,
      assistant: {
        ...assistant,
        ...(pinned_conversations !== undefined ? { pinned_conversations } : {}),
        conversation_pins_supported: false,
        conversations: assistant.conversations.filter(availableConversation),
      } as unknown as AssistantInfo,
    };
  } catch {
    return null; // unavailable storage, malformed JSON, signed out, or another credential
  }
}

export function writeAssistantSnapshot(page: string, manager: string, assistant: AssistantInfo): void {
  try {
    const storageKey = key(page);
    if (storageKey) localStorage.setItem(storageKey, JSON.stringify({ version: VERSION, manager, assistant }));
  } catch {
    // Full or disabled storage only means the next reload waits for the hub, as before.
  }
}

export function clearAssistantSnapshot(page: string): void {
  try {
    const storageKey = key(page);
    if (storageKey) localStorage.removeItem(storageKey);
  } catch {
    // Storage can be unavailable while a roster change is being applied.
  }
}
