// The pending voice-call request that lib/voice-request.ts asks for and takes, and the two reads the chat slots
// (core/ChatSlots.tsx) make on every first screen: whether a request waits for this conversation, and a subscription to
// new ones. Asking for and taking a request stay in lib/voice-request.ts, which only lazy pages and the voice module load.
import type { OutboundVoiceRequest } from "./voice-request";

export interface PendingVoiceRequest {
  mid: string;
  sid: string;
  until: number;
  outbound?: OutboundVoiceRequest;
  deadlineTimer?: ReturnType<typeof setTimeout>;
  settle?: (outcome: "ready" | "fallback") => void;
}

let pending: PendingVoiceRequest | null = null;
const listeners = new Set<() => void>();

/** The request waiting now, if any. */
export function pendingVoiceRequest(): PendingVoiceRequest | null {
  return pending;
}

/** Replaces (or, with null, clears) the waiting request; tells the listeners only when `notify` is set. */
export function setPendingVoiceRequest(next: PendingVoiceRequest | null, notify = false): void {
  pending = next;
  if (notify) listeners.forEach((l) => l());
}

/** Lets a page load the handler for an explicit request without consuming it. */
export function hasVoiceRequest(mid: string, sid: string): boolean {
  return pending?.mid === mid && pending.sid === sid && Date.now() <= pending.until;
}

/** Tells l of each new request; returns the stop. */
export function onVoiceRequest(l: () => void): () => void {
  listeners.add(l);
  return () => void listeners.delete(l);
}
