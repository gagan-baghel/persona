// The assistant's cards in a conversation: each card's draft (the fields typed into, the page stack) and the submit
// (docs/assistant/assistant-views.md "Persistent submission"). The cards themselves, their events and the store are in
// lib/assistant-view-store.ts, which the first screen loads and this file re-exports; only the cards' bodies (lazy
// chunks) call what is here.
import { ApiError, api, credentialOwner } from "./api";
import { uuid } from "./format";
import type { ViewAction, ViewActionInput, ViewChangedError } from "./extension-wire";
import { actionsPath, applyAction, applyView, cardsEpoch, conversationCards, draftKey, set, st, type CardDraft, type CardKey, type Sending } from "./assistant-view-store";

export {
  actionsPath,
  applyAction,
  applyBlock,
  applySnapshot,
  applyView,
  clearConversationCardSnapshot,
  conversationCards,
  draftKey,
  getCards,
  resetCards,
  setHub,
  useCards,
  type CardDraft,
  type CardKey,
  type CardsState,
  type ConversationCards,
  type Sending,
} from "./assistant-view-store";

// ── drafts ──

export function getDraft(conversation: string, key: CardKey): CardDraft | undefined {
  return st.drafts[draftKey(conversation, key)];
}

export function updateDraft(conversation: string, key: CardKey, f: (d: CardDraft) => CardDraft) {
  const k = draftKey(conversation, key);
  set({ ...st, drafts: { ...st.drafts, [k]: f(st.drafts[k] ?? { values: {}, stack: [] }) } });
}

// ── submitting ──

/** What POST …/views/{key}/actions takes: the generated ViewActionInput, with expected_version always sent (the schema
 *  only requires it with confirm; the web names the version it showed on every submit). */
export type ViewActionRequest = ViewActionInput & { expected_version: number };

/** A version the hub takes: a safe positive integer (ViewActionInput.expected_version's minimum 1). */
export const isCardVersion = (v: unknown): v is number => typeof v === "number" && Number.isSafeInteger(v) && v >= 1;

export type SubmitOutcome = "sent" | "answered_elsewhere" | "changed" | "failed" | "busy";

/**
 * Submits a reply action at the version the user saw. The same request again ("Retry" after a failure) keeps its
 * client_msg_id, so the hub answers with the record it has instead of a second message.
 */
export async function submitAction(conversation: string, key: CardKey, req: Omit<Sending, "clientMsgId" | "inFlight">): Promise<SubmitOutcome> {
  credentialOwner();
  const epoch = cardsEpoch;
  const d = getDraft(conversation, key);
  if (d?.sending?.inFlight) return "busy";
  if (conversationCards(conversation).actions[key]) return "answered_elsewhere";
  // never sent without the version shown: a card with none is not one the hub would take an answer for
  if (!isCardVersion(req.expectedVersion)) {
    updateDraft(conversation, key, (x) => ({ ...x, error: "invalid card version" }));
    return "failed";
  }
  const same = d?.sending && sameRequest(d.sending, req);
  const sending: Sending = { ...req, clientMsgId: same ? d!.sending!.clientMsgId : uuid(), inFlight: true };
  updateDraft(conversation, key, (x) => ({ ...x, sending, error: undefined, elsewhere: false }));
  const json: ViewActionRequest = {
    action: req.action,
    ...(req.page ? { page: req.page } : {}),
    ...(Object.keys(req.values).length ? { values: req.values } : {}),
    client_msg_id: sending.clientMsgId,
    expected_version: req.expectedVersion,
    ...(req.confirmed ? { confirmed: true } : {}),
  };
  try {
    const res = await api<{ action?: ViewAction }>(actionsPath(conversation, key), { method: "POST", json });
    if (epoch !== cardsEpoch) return "failed";
    if (res.action) applyAction(conversation, res.action);
    updateDraft(conversation, key, (x) => ({ ...x, sending: undefined, changed: false }));
    return "sent";
  } catch (e) {
    if (epoch !== cardsEpoch) return "failed";
    return failed(conversation, key, e);
  }
}

function sameRequest(a: Omit<Sending, "clientMsgId" | "inFlight">, b: Omit<Sending, "clientMsgId" | "inFlight">) {
  return a.action === b.action && a.page === b.page && a.expectedVersion === b.expectedVersion && a.confirmed === b.confirmed && JSON.stringify(sorted(a.values)) === JSON.stringify(sorted(b.values));
}

const sorted = (v: Record<string, string>) => Object.fromEntries(Object.entries(v).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)));

function failed(conversation: string, key: CardKey, e: unknown): SubmitOutcome {
  if (e instanceof ApiError && e.status === 409 && e.code === "already_answered") {
    applyAction(conversation, e.body.action as ViewAction | undefined);
    updateDraft(conversation, key, (x) => ({ ...x, sending: undefined, elsewhere: true }));
    return "answered_elsewhere";
  }
  if (e instanceof ApiError && e.status === 409 && e.code === "view_changed") {
    const body = e.body as Partial<ViewChangedError>;
    // the newer live card, when the hub sent it (a text block's is its key at version 1: nothing to redraw)
    const latest = body.view;
    if (latest && latest.id === key && isCardVersion(latest.version)) applyView(conversation, latest);
    // the draft stays; the next submit asks again at the version shown then, with a new client_msg_id
    updateDraft(conversation, key, (x) => ({ ...x, sending: undefined, changed: true }));
    return "changed";
  }
  const message = e instanceof Error ? e.message : String(e);
  // a request the hub turned down for what it says (400, 403, 404) is not one to retry as it is
  const retry = !(e instanceof ApiError) || e.status >= 500 || e.status === 0;
  updateDraft(conversation, key, (x) => ({ ...x, error: message, sending: retry && x.sending ? { ...x.sending, inFlight: false } : undefined }));
  return "failed";
}
