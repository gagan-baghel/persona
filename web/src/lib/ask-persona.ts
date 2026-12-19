// "Ask Persona" is an intent-only send path. Keep its manager/op-id orchestration out of the cold first screen.
import { api, credentialOwner } from "./api";
import { startConversation } from "./assistant-start";
import { pickedLauncher, pickedModel } from "./assistant-chat";
import { conversationPage } from "./conversation-page";
import { uuid } from "./format";
import { noteConversation, ownerHeaders, stampedHeaders } from "./manager-choice";
import { navigate } from "./router";
import { getState, refreshAssistant } from "./store";
import type { AssistantInfo } from "./types";
import { adoptConversation, noteSent, outboxKey, sendToSession, type OutboxImage } from "./outbox";

function sendToMain(mid: string, sid: string, text: string, owner: string | undefined, images?: OutboxImage[]): Promise<boolean> {
  navigate(conversationPage(sid, mid, owner));
  const key = outboxKey(mid, sid);
  return sendToSession(mid, sid, images?.length ? { text, images } : { text }, { launcher: pickedLauncher(key), model: pickedModel(key) });
}

export interface AskPersonaContext {
  credential: string;
  manager?: string;
  opId: string;
}

/** Opens the main conversation at once, or starts it with the prompt under the manager and op id captured at the click. */
export async function askPersona(text: string, context: AskPersonaContext): Promise<void> {
  const { credential, manager: chosen, opId } = context;
  if (credentialOwner() !== credential) throw new DOMException("aborted", "AbortError");
  let a = getState().assistant;
  if (!a?.main) {
    await refreshAssistant().catch(() => {});
    if (credentialOwner() !== credential) throw new DOMException("aborted", "AbortError");
    a = getState().assistant;
  }
  if (a?.main) {
    void sendToMain(a.machine_id, a.main, text, chosen);
    return;
  }
  const r = await startConversation({ prompt: text, main: true }, ownerHeaders(chosen), opId);
  if (credentialOwner() !== credential) throw new DOMException("aborted", "AbortError");
  noteConversation(r.session.session_id, chosen);
  noteSent(r.session.machine_id, r.session.session_id, { text });
  void refreshAssistant().catch(() => {});
  navigate(conversationPage(r.session.session_id, r.session.machine_id, chosen));
}

/** Ask one manager's main conversation, whatever assistant the page currently shows. */
export async function askPersonaOfWithContext(owner: string | undefined, text: string, context: AskPersonaContext, images?: OutboxImage[]): Promise<{ sent: Promise<boolean> }> {
  const { credential, opId } = context;
  if (credentialOwner() !== credential) throw new DOMException("aborted", "AbortError");
  const headers = stampedHeaders(owner) ?? ownerHeaders(owner);
  const a = await api<AssistantInfo>("/assistant", { headers });
  if (credentialOwner() !== credential) throw new DOMException("aborted", "AbortError");
  if (a.machine_id && a.main) {
    adoptConversation(owner, a.main, a.machine_id);
    return { sent: sendToMain(a.machine_id, a.main, text, owner, images) };
  }
  const withImages = images?.length ? { images } : {};
  const r = await startConversation({ prompt: text, main: true, ...withImages }, headers, opId);
  if (credentialOwner() !== credential) throw new DOMException("aborted", "AbortError");
  adoptConversation(owner, r.session.session_id, r.session.machine_id);
  noteSent(r.session.machine_id, r.session.session_id, { text, ...withImages });
  void refreshAssistant().catch(() => {});
  navigate(conversationPage(r.session.session_id, r.session.machine_id, owner));
  return { sent: Promise.resolve(true) };
}

/** Captures the click before any manager or credential can move, then asks that owner's main conversation. */
export function askPersonaOf(owner: string | undefined, text: string, images?: OutboxImage[]): Promise<{ sent: Promise<boolean> }> {
  return askPersonaOfWithContext(owner, text, { credential: credentialOwner(), opId: uuid() }, images);
}
