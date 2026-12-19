// Just me while a meeting records in this browser (docs/web/web.md "Meetings", Just me; the hub's side is
// docs/assistant/meeting-minutes.md "Just me"): the owner's private question goes to the main chat with the meeting as
// context (`POST /api/v1/recordings/{id}/just-me`), and its answer is read back from the main chat's items, as the
// phone does (MeetingThread.justMeAnswer): the assistant's texts after the message, up to the next user text. Only this
// page keeps the questions; the main chat keeps the exchange. A web meeting has no attending Persona, so the room's
// Ask (`…/ask`, `409 not_attending`) is not offered: the owner's decision.
import { api } from "../../../lib/api";
import type { Item } from "../../../lib/types";

/** One question asked here, and where it went. */
export interface JustMeAsk {
  /** The request's id (a retry after a definite failure takes a new one, as the phone does). */
  id: string;
  text: string;
  state: "sending" | "sent" | "failed";
  /** Where the hub sent it: the main chat, and the message's id there. */
  conversation?: { machine_id: string; session_id: string };
  clientMsgId?: string;
}

export interface JustMeDeps {
  post: (recording: string, body: Record<string, unknown>) => Promise<{ conversation?: { machine_id?: string; session_id?: string }; client_msg_id?: string }>;
  uuid: () => string;
}

const browserDeps: JustMeDeps = {
  post: (recording, body) => api(`/recordings/${recording}/just-me`, { method: "POST", json: body }),
  uuid: () => crypto.randomUUID(),
};

let deps: JustMeDeps = browserDeps;
let recordingId = "";
let asks: JustMeAsk[] = [];
const listeners = new Set<() => void>();
const notify = () => listeners.forEach((l) => l());

/** Tests: another way to send. */
export function setJustMeDeps(d: Partial<JustMeDeps> | null): void {
  deps = d ? { ...browserDeps, ...d } : browserDeps;
}

export function justMeAsks(): JustMeAsk[] {
  return asks;
}

/** The recording the questions belong to ("" before the first). */
export function justMeRecording(): string {
  return recordingId;
}

export function subscribeJustMe(l: () => void): () => void {
  listeners.add(l);
  return () => void listeners.delete(l);
}

function update(id: string, patch: Partial<JustMeAsk>) {
  asks = asks.map((a) => (a.id === id ? { ...a, ...patch } : a));
  notify();
}

async function send(recording: string, ask: JustMeAsk) {
  try {
    const r = await deps.post(recording, { id: ask.id, text: ask.text });
    if (recording !== recordingId) return;
    const mid = r.conversation?.machine_id ?? "";
    const sid = r.conversation?.session_id ?? "";
    update(ask.id, { state: "sent", conversation: mid && sid ? { machine_id: mid, session_id: sid } : undefined, clientMsgId: r.client_msg_id || `just-me-${ask.id}` });
  } catch {
    if (recording === recordingId) update(ask.id, { state: "failed" });
  }
}

/** Asks `text` privately about meeting `recording`. Settles once the hub took it or it failed. */
export function askJustMe(recording: string, text: string): Promise<void> {
  const words = text.trim();
  if (!words) return Promise.resolve();
  if (recording !== recordingId) {
    asks = [];
    recordingId = recording;
  }
  const ask: JustMeAsk = { id: deps.uuid(), text: words, state: "sending" };
  asks = [...asks, ask];
  notify();
  return send(recording, ask);
}

/** Asks a failed question again under a new id: the hub replays a definite failure for the old one. */
export function retryJustMe(id: string): Promise<void> {
  const old = asks.find((a) => a.id === id && a.state === "failed");
  if (!old) return Promise.resolve();
  const ask: JustMeAsk = { id: deps.uuid(), text: old.text, state: "sending" };
  asks = asks.map((a) => (a.id === id ? ask : a));
  notify();
  return send(recordingId, ask);
}

/** The answer to the message `clientMsgId` in a chat's items: the assistant's texts after it, up to the next user text
 *  of any kind (an injected one too); null while the message isn't among the items, text null before the first. */
export function justMeAnswer(items: Item[], clientMsgId: string): { text: string | null } | null {
  const wanted = clientMsgId.toLowerCase();
  const start = items.findIndex((i) => i.client_msg_id?.toLowerCase() === wanted);
  if (!wanted || start < 0) return null;
  const texts: string[] = [];
  for (const item of items.slice(start + 1)) {
    if (item.client_msg_id?.toLowerCase() === wanted) continue;
    if (item.role === "user" && item.kind === "text") break;
    if (item.role === "assistant" && item.kind === "text" && !item.narration && item.text?.trim()) texts.push(item.text.trim());
  }
  return { text: texts.length ? texts.join("\n\n") : null };
}
