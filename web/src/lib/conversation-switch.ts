// Explicit logical-conversation switching. Preparing never sends a model input;
// a retry keeps the exact operation/epoch after an uncertain response.
import { t } from "../i18n";
import { sessionAgent } from "./agent-kind";
import { api } from "./api";
import { assistantEngineId, assistantSwitchNeeded } from "./assistant-execution";
import { uuid } from "./format";
import { MANAGER_HEADER } from "./manager-choice";
import { executionMachineId } from "./mesh";
import type { Launcher, ModelPick, Session } from "./types";

import { ASSISTANT_SEGMENTS_FEATURE } from "./compaction";
export { ASSISTANT_SEGMENTS_FEATURE };
export interface ConversationSwitchRequest {
  operation_id: string;
  expected_epoch: number;
  source_machine_id: string;
  machine_id?: string;
  /** The four dimensions' runtime and channel; the hub accepts them next to the launcher (logicalSwitchRequest). */
  runtime?: string;
  channel?: string;
  launcher?: string;
  model?: string;
  effort?: string;
  permission_mode?: string;
  /** Rotate to a fresh clean physical segment with a text-only handoff while keeping the current execution. */
  fresh_segment?: boolean;
}
export interface ConversationSwitchOperationStatus {
  operation_id: string;
  phase: string;
  expected_epoch: number;
  error?: string;
}
export const conversationAPIPath = (session: Pick<Session, "session_id">) => `/assistant/conversations/${encodeURIComponent(session.session_id)}`;
export type FreshSessionBoundary = { ordinal: number; after_seq: number; started_at?: string; kind: "auto" | "summary" | "reference" | "none" };
export interface ConversationSwitchState {
  reference_carry?: boolean;
  fresh_sessions?: FreshSessionBoundary[];
  enabled: boolean;
  epoch: number;
  supervision_required?: boolean;
  direction_clear?: boolean;
  switch?: { phase: string } | null;
  agy_fallback_handoff_pending?: boolean;
  last_auto_fresh_segment?: number;
  /** Inclusive end of the preceding section in the logical transcript. */
  last_auto_fresh_segment_after_seq?: number;
}
export const conversationSwitchState = (session: Pick<Session, "machine_id" | "session_id">, signal?: AbortSignal, manager?: string, agyFallbackStatus?: boolean): Promise<ConversationSwitchState> => api(
  `${conversationAPIPath(session)}/segments?machine_id=${encodeURIComponent(session.machine_id)}${agyFallbackStatus ? "&agy_fallback_status=1" : ""}`,
  { signal, dedupe: signal ? false : undefined, headers: manager ? { [MANAGER_HEADER]: manager } : undefined },
);
/** How long the state read for one conversation, manager and history answers the readers that only show it. */
export const SHARED_STATE_MS = 2_000;
const sharedStates = new Map<string, { at: number; answer: Promise<ConversationSwitchState> }>();
/** The state for a reader that only shows it (useDirectionClear, AutoFreshSegmentNotice's first read): readers asking
 *  for the same conversation, manager and history within SHARED_STATE_MS share one read. A chat opening asked once per
 *  reader and again as its history and manager came in, one read after the other. A switch, its waits and a reader's
 *  read after an event still read fresh (conversationSwitchState). `signal` only lets this reader go. */
export function sharedConversationSwitchState(session: Pick<Session, "machine_id" | "session_id">, history: string | undefined, signal: AbortSignal, manager?: string): Promise<ConversationSwitchState> {
  const key = JSON.stringify([session.machine_id, session.session_id, manager ?? "", history ?? ""]);
  const now = Date.now();
  for (const [k, kept] of sharedStates) if (now - kept.at > SHARED_STATE_MS) sharedStates.delete(k);
  let shared = sharedStates.get(key);
  if (!shared) {
    const answer = conversationSwitchState(session, undefined, manager);
    const entry = { at: now, answer };
    shared = entry;
    sharedStates.set(key, entry);
    answer.catch(() => { if (sharedStates.get(key) === entry) sharedStates.delete(key); });
  }
  const { answer } = shared;
  return new Promise((resolve, reject) => {
    const leave = () => reject(signal.reason);
    if (signal.aborted) return leave();
    signal.addEventListener("abort", leave, { once: true });
    answer.then(resolve, reject).finally(() => signal.removeEventListener("abort", leave));
  });
}

/** useDirectionClear's read: shared with the other readers until the chat's own clear (`cleared` above 0) asks again. */
export const directionClearState = (session: Pick<Session, "machine_id" | "session_id">, signal: AbortSignal, history: string | undefined, cleared: number) =>
  cleared ? conversationSwitchState(session, signal) : sharedConversationSwitchState(session, history, signal);

/** Forgets every shared state read (tests). */
export function forgetSharedConversationStates() { sharedStates.clear(); }

export async function prepareConversationSwitch(session: Session, pick: ModelPick, targetMachineId?: string): Promise<ConversationSwitchRequest> {
  const state = await conversationSwitchState(session);
  if (!state.enabled || !Number.isSafeInteger(state.epoch) || state.epoch < 1) throw new Error(t("chat-modelpanel.switch_unavailable"));
  const destinationMachine = targetMachineId?.trim() || executionMachineId(session);
  // Built field by field: the hub decodes this body strictly (DisallowUnknownFields), so a pick that grows a field
  // must never leak it into the request and turn the switch into a 400.
  const request: ConversationSwitchRequest = {
    operation_id: uuid(), expected_epoch: state.epoch,
    source_machine_id: session.machine_id, machine_id: destinationMachine, launcher: pick.launcher,
  };
  if (pick.runtime) request.runtime = pick.runtime;
  if (pick.channel) request.channel = pick.channel;
  if (pick.model) request.model = pick.model;
  if (pick.effort) request.effort = pick.effort;
  if (session.permission_mode) request.permission_mode = session.permission_mode;
  return request;
}
export async function submitConversationSwitch(session: Session, request: ConversationSwitchRequest, signal?: AbortSignal): Promise<void> {
  await api(`${conversationAPIPath(session)}/switch`, { method: "POST", json: request, signal });
}

const FRESH_SEGMENT_POLL_MS = 250;
const FRESH_SEGMENT_TIMEOUT_MS = 60_000;

function sleepAbortable(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) {
      reject(new DOMException("Aborted", "AbortError"));
      return;
    }
    const timer = setTimeout(() => {
      signal?.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    const onAbort = () => {
      clearTimeout(timer);
      reject(new DOMException("Aborted", "AbortError"));
    };
    signal?.addEventListener("abort", onAbort, { once: true });
  });
}

/** Polls a logical switch operation until the fresh physical segment is active or the switch is rejected. */
export async function waitForConversationSwitch(
  session: Pick<Session, "machine_id" | "session_id">,
  operationId: string,
  signal?: AbortSignal,
  opts?: { pollMs?: number; timeoutMs?: number; manager?: string },
): Promise<void> {
  const pollMs = opts?.pollMs ?? FRESH_SEGMENT_POLL_MS;
  const deadline = Date.now() + (opts?.timeoutMs ?? FRESH_SEGMENT_TIMEOUT_MS);
  const path = `${conversationAPIPath(session)}/switch/${encodeURIComponent(operationId)}?machine_id=${encodeURIComponent(session.machine_id)}`;
  while (Date.now() < deadline) {
    if (signal?.aborted) throw new DOMException("Aborted", "AbortError");
    const status = await api<ConversationSwitchOperationStatus>(path, { signal, dedupe: false, headers: opts?.manager ? { [MANAGER_HEADER]: opts.manager } : undefined });
    if (status.phase === "active" || status.phase === "accepted") return;
    if (status.phase === "rejected") {
      throw new Error(status.error || t("chat-modelpanel.switch_unavailable"));
    }
    await sleepAbortable(pollMs, signal);
  }
  throw new Error(t("chat-modelpanel.switch_unavailable"));
}

/** Rotates an assistant conversation to a fresh clean physical segment with a text-only handoff without mutating the old transcript. */
export async function startFreshSegmentRecovery(session: Session, signal?: AbortSignal): Promise<void> {
  const state = await conversationSwitchState(session, signal);
  if (!state.enabled || !Number.isSafeInteger(state.epoch) || state.epoch < 1) {
    throw new Error(t("chat-modelpanel.switch_unavailable"));
  }
  const request: ConversationSwitchRequest = {
    operation_id: uuid(),
    expected_epoch: state.epoch,
    source_machine_id: session.machine_id,
    fresh_segment: true,
  };
  await submitConversationSwitch(session, request, signal);
  await waitForConversationSwitch(session, request.operation_id, signal);
}

/** Explicit-switch check for both concrete launchers and spec/passthrough picks where `pick.launcher` is empty. */
export function assistantSpecSwitchNeeded(
  session: Session,
  pick: Pick<ModelPick, "launcher" | "runtime" | "channel">,
  target?: Launcher,
  engine?: string,
): boolean {
  if (target) {
    return assistantSwitchNeeded(session, target, engine || target.agent_type || target.agent || pick.runtime || "claude");
  }
  const targetEngine = engine || pick.runtime || "";
  if (targetEngine && assistantEngineId(sessionAgent(session).agent || "claude") !== assistantEngineId(targetEngine)) {
    return true;
  }
  if (session.launcher?.startsWith("persona_ext_")) return true;
  if (session.source_kind === "runtime" && (pick.runtime || pick.channel)) {
    if (session.source_instance_id === "agy" && assistantEngineId(targetEngine) === "agy" &&
        !session.launcher?.startsWith("agy@") && !pick.channel?.startsWith("shell:agy@")) return false;
    return Boolean(pick.channel && pick.channel !== session.source_instance_id);
  }
  return false;
}

export { assistantEngineId, assistantSwitchNeeded } from "./assistant-execution";
