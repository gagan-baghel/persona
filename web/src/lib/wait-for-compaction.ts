import { api, errorText } from "./api";
import { CONTEXT_STALLED_CODE, inlineMediaBudgetError, MEDIA_BUDGET_CODE, parseAPIError } from "./api-errors";
import { canResendFailedTurn, failedTurnHasCompletedWork, failedTurnToResend, resolveFailedTurnPayload, type CompactResendMode, type FailedTurnCandidate, type OutgoingPayload } from "./compact-resend";
import { COMPACTED_TEXT, compactBody, compactPath, isCompaction } from "./compaction";
import { openPickerCommand } from "./composer-commands";
import { startFreshSegmentRecovery } from "./conversation-switch";
import { activityOf, uuid } from "./format";
import { getSession, subscribe } from "./store";
import type { ChatLine } from "./turns";
import type { Compaction, Item, Session } from "./types";
import { t } from "../i18n";

function isBoundaryItem(it: Item): boolean {
  return isCompaction(it) || (it.kind === "notice" && !it.task && !it.wake && (it.text ?? "").trim() === COMPACTED_TEXT);
}

export interface TerminalCompactionSnapshot {
  /** Highest `seq` present before `/compact` was sent; older paged/replayed items have `seq <= afterSeq`. */
  afterSeq: number;
  /** Item IDs already present before `/compact` was sent. */
  knownIds: ReadonlySet<string>;
  /** `client_msg_id` of the `/compact` command sent by this recovery flow. */
  commandMsgId: string;
}

/** Captures the transcript watermark right before sending `/compact`. */
export function snapshotTerminalCompaction(items: readonly Item[], commandMsgId: string): TerminalCompactionSnapshot {
  let afterSeq = 0;
  const knownIds = new Set<string>();
  for (const it of items) {
    knownIds.add(it.id);
    if (it.seq > afterSeq) afterSeq = it.seq;
  }
  return { afterSeq, knownIds, commandMsgId };
}

function postCommandItems(items: readonly Item[], snapshot: TerminalCompactionSnapshot): Item[] {
  return items.filter((it) => !snapshot.knownIds.has(it.id) && it.seq > snapshot.afterSeq);
}

/** Whether a new compaction boundary was written strictly after the pre-command watermark (and command item, if present). */
export function hasPostCommandBoundary(items: readonly Item[], snapshot: TerminalCompactionSnapshot): boolean {
  const post = postCommandItems(items, snapshot);
  // Claude records `/compact` as a user item; Antigravity maps it to a system notice carrying the same client_msg_id.
  const cmdItem = post.find((it) => it.client_msg_id === snapshot.commandMsgId && (it.role === "user" || it.role === "system"));
  const minSeq = cmdItem ? cmdItem.seq : snapshot.afterSeq;
  return post.some((it) => isBoundaryItem(it) && (cmdItem ? it.seq >= minSeq : it.seq > snapshot.afterSeq));
}

/** Whether any API error or error notice appeared strictly after the pre-command watermark. */
export function hasPostCommandError(items: readonly Item[], snapshot: TerminalCompactionSnapshot): boolean {
  for (const it of postCommandItems(items, snapshot)) {
    if ((it.role === "assistant" && it.kind === "text") || it.kind === "notice") {
      if (it.is_error || parseAPIError(it.text)) return true;
    }
  }
  return false;
}

const DEFAULT_WAIT_MS = 5 * 60_000;
const TERMINAL_SETTLE_MS = 1_500;

function compactionSig(c: Compaction | undefined): string {
  return c ? `${c.started_at}|${c.state}|${c.finished_at ?? ""}` : "";
}

/**
 * Waits for an assistant conversation's `session.compaction` to settle to a new `"done"` or `"failed"` state.
 * Resolves to `"done"`, `"failed"`, or `"cancelled"` (aborted / timed out).
 */
export function waitForAssistantCompaction(
  mid: string,
  sid: string,
  before: Compaction | undefined,
  signal: AbortSignal,
  timeoutMs = DEFAULT_WAIT_MS,
): Promise<"done" | "failed" | "cancelled"> {
  if (signal.aborted) return Promise.resolve("cancelled");
  const prevSig = compactionSig(before);
  const prevStart = before?.started_at ?? "";
  const prevFinish = before?.finished_at ?? "";
  let sawRunning = false;

  const inspect = (): "done" | "failed" | null => {
    const c = getSession(mid, sid)?.compaction;
    if (!c) return null;
    if (c.state === "running") {
      sawRunning = true;
      return null;
    }
    const fresh = sawRunning || compactionSig(c) !== prevSig || c.started_at !== prevStart || (c.finished_at ?? "") !== prevFinish;
    if (!fresh) return null;
    if (c.state === "done") return "done";
    if (c.state === "failed") return "failed";
    return null;
  };

  const immediate = inspect();
  if (immediate) return Promise.resolve(immediate);

  return new Promise((resolve) => {
    let settled = false;
    let timer = 0;
    let unsub: (() => void) | undefined;

    const finish = (outcome: "done" | "failed" | "cancelled") => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      signal.removeEventListener("abort", onAbort);
      unsub?.();
      resolve(outcome);
    };
    const onAbort = () => finish("cancelled");
    const check = () => {
      const result = inspect();
      if (result) finish(result);
    };

    signal.addEventListener("abort", onAbort, { once: true });
    unsub = subscribe(check);
    timer = window.setTimeout(() => finish("cancelled"), timeoutMs);
    check();
  });
}

export interface TerminalCompactionWatcher {
  /** Call once `/compact` has been delivered so idle settlement may finish. */
  markDelivered: () => void;
  /** Cancel and clean up subscriptions immediately (e.g. if `/compact` failed to send). */
  cancel: () => void;
  /** Resolves to `"done"`, `"failed"`, or `"cancelled"`. */
  promise: Promise<"done" | "failed" | "cancelled">;
}

/**
 * Starts watching for a terminal Claude Code `/compact` BEFORE `/compact` is sent, avoiding a race if the terminal
 * transitions `idle -> working -> idle` while the send HTTP request is still in flight.
 *
 * Requires ALL of:
 * 1. The terminal transitioned through `"working"` after watching began (`sawWorking`).
 * 2. The terminal returned to idle (not offline / needs_you).
 * 3. A new compaction boundary appeared strictly after `snapshot.afterSeq` (and not in `snapshot.knownIds`).
 * 4. No post-command API error or error notice appeared (checked unconditionally, even if a boundary also appeared).
 */
export function watchTerminalCompaction(
  mid: string,
  sid: string,
  snapshot: TerminalCompactionSnapshot,
  getItems: () => readonly Item[],
  subscribeItems: (fn: () => void) => () => void,
  signal: AbortSignal,
  timeoutMs = DEFAULT_WAIT_MS,
  settleMs = TERMINAL_SETTLE_MS,
): TerminalCompactionWatcher {
  let settled = false;
  let delivered = false;
  let sawWorking = false;
  let timer = 0;
  let settleTimer = 0;
  let unsubStore: (() => void) | undefined;
  let unsubItems: (() => void) | undefined;
  let resolvePromise!: (outcome: "done" | "failed" | "cancelled") => void;

  const promise = new Promise<"done" | "failed" | "cancelled">((resolve) => {
    resolvePromise = resolve;
  });

  const finish = (outcome: "done" | "failed" | "cancelled") => {
    if (settled) return;
    settled = true;
    clearTimeout(timer);
    clearTimeout(settleTimer);
    signal.removeEventListener("abort", onAbort);
    unsubStore?.();
    unsubItems?.();
    resolvePromise(outcome);
  };
  const onAbort = () => finish("cancelled");

  const check = () => {
    if (settled) return;
    const items = getItems();
    // Unconditional failure check: an error after /compact always fails recovery, even if a boundary also appeared.
    if (hasPostCommandError(items, snapshot)) {
      finish("failed");
      return;
    }
    const sess = getSession(mid, sid);
    if (!sess) return;
    const st = activityOf(sess);
    if (st === "working") {
      sawWorking = true;
      clearTimeout(settleTimer);
      settleTimer = 0;
      return;
    }
    if (st === "offline" || st === "needs_you") {
      finish("failed");
      return;
    }
    // Never resolve done before /compact has been delivered and observed running (`sawWorking`).
    if (!delivered || !sawWorking) return;
    if (hasPostCommandBoundary(items, snapshot)) {
      finish("done");
      return;
    }
    if (!settleTimer) {
      settleTimer = window.setTimeout(() => {
        const latest = getItems();
        if (!hasPostCommandError(latest, snapshot) && hasPostCommandBoundary(latest, snapshot)) finish("done");
        else finish("failed");
      }, settleMs);
    }
  };

  if (signal.aborted) {
    finish("cancelled");
  } else {
    signal.addEventListener("abort", onAbort, { once: true });
    unsubStore = subscribe(check);
    unsubItems = subscribeItems(check);
    timer = window.setTimeout(() => finish("cancelled"), timeoutMs);
    check();
  }

  return {
    markDelivered: () => {
      delivered = true;
      check();
    },
    cancel: () => finish("cancelled"),
    promise,
  };
}

/** Convenience wrapper when `/compact` has already been delivered. */
export function waitForTerminalCompaction(
  mid: string,
  sid: string,
  snapshot: TerminalCompactionSnapshot,
  getItems: () => readonly Item[],
  subscribeItems: (fn: () => void) => () => void,
  signal: AbortSignal,
  timeoutMs = DEFAULT_WAIT_MS,
  settleMs = TERMINAL_SETTLE_MS,
): Promise<"done" | "failed" | "cancelled"> {
  const watcher = watchTerminalCompaction(mid, sid, snapshot, getItems, subscribeItems, signal, timeoutMs, settleMs);
  watcher.markDelivered();
  return watcher.promise;
}

export interface CompactAndResendParams {
  mid: string;
  sid: string;
  draftKey: string;
  bannerErrorId: string;
  bannerCompactKind: string | null;
  mode: CompactResendMode;
  session: Session;
  hubSupportsAssistantSegments: boolean;
  tailKey?: string;
  signal: AbortSignal;
  lines: readonly ChatLine[];
  candidate?: FailedTurnCandidate | null;
  internalCompactIds: Set<string>;
  deliveredPayloads: ReadonlyMap<string, OutgoingPayload>;
  getItems: () => readonly Item[];
  subscribeItems: (fn: () => void) => () => void;
  deliver: (payload: OutgoingPayload, id: string) => Promise<boolean>;
  sendMessageNow: (payload: OutgoingPayload) => Promise<boolean>;
  backToComposer: () => void;
  setErrorRetried: (next: string | undefined | ((cur: string | undefined) => string | undefined)) => void;
  notify: (message: string, kind: "ok" | "error") => void;
}

/** Runs the lazy "Compact and send again" recovery workflow so ChatView's first-screen chunk stays lean. */
export async function runCompactAndResend(params: CompactAndResendParams): Promise<void> {
  const {
    mid, sid, draftKey, bannerErrorId, bannerCompactKind, mode, session, hubSupportsAssistantSegments,
    tailKey: key, signal, lines, internalCompactIds, deliveredPayloads, getItems, subscribeItems,
    deliver, sendMessageNow, backToComposer, setErrorRetried, notify,
  } = params;
  const candidate = params.candidate !== undefined
    ? params.candidate
    : failedTurnToResend(lines, bannerErrorId, { internalCompactIds, captured: deliveredPayloads });
  const isFreshSegmentMode = mode === "assistant-fresh-segment";
  const hasCompletedWork = failedTurnHasCompletedWork(lines, bannerErrorId, session);
  if (!isFreshSegmentMode && !canResendFailedTurn(candidate)) return;
  try {
    // Capture/recover full original payload (raw text + contexts/files + image bytes) BEFORE compaction/rotation starts.
    // When the failed turn already completed tool calls, do NOT resend the prompt so completed actions are never repeated.
    let resendPayload: OutgoingPayload | null = null;
    // A timeout leaves delivery unknown even if no tool output was exported.
    if (bannerCompactKind !== CONTEXT_STALLED_CODE && !hasCompletedWork && canResendFailedTurn(candidate)) {
      const resolved = await resolveFailedTurnPayload(candidate, mid, sid, undefined, signal);
      if (signal.aborted) return;
      if (!resolved.ok) {
        if (!isFreshSegmentMode) {
          notify(t("chat-lines.compact_resend_unrecoverable"), "error");
          return;
        }
      } else {
        resendPayload = resolved.payload;
      }
    }
    if (isFreshSegmentMode) {
      await startFreshSegmentRecovery(session, signal);
      if (signal.aborted) return;
      if (hasCompletedWork || !resendPayload) {
        if (key) setErrorRetried(key);
        backToComposer();
        notify(t("chat-lines.clean_context_ready"), "ok");
        return;
      }
    } else if (mode === "assistant") {
      const before = getSession(mid, sid)?.compaction;
      await api(compactPath(sid), { method: "POST", json: compactBody(mid) });
      window.dispatchEvent(new CustomEvent("persona:compact-requested", { detail: { mid, sid } }));
      const outcome = await waitForAssistantCompaction(mid, sid, before, signal);
      if (signal.aborted) return;
      if (outcome !== "done") {
        const cur = getSession(mid, sid);
        const compactHitMediaBudget =
          inlineMediaBudgetError(cur?.compaction?.error) ||
          inlineMediaBudgetError(cur?.turn_error) ||
          cur?.turn_error_code === MEDIA_BUDGET_CODE;
        if (!compactHitMediaBudget || !hubSupportsAssistantSegments) return;
        await startFreshSegmentRecovery(cur ?? session, signal);
        if (signal.aborted) return;
        if (hasCompletedWork || !resendPayload) {
          if (key) setErrorRetried(key);
          backToComposer();
          notify(t("chat-lines.clean_context_ready"), "ok");
          return;
        }
      }
    } else {
      const compactId = uuid();
      internalCompactIds.add(compactId);
      const snapshot = snapshotTerminalCompaction(getItems(), compactId);
      const watcher = watchTerminalCompaction(mid, sid, snapshot, getItems, subscribeItems, signal);
      const sent = await deliver({ text: "/compact", images: [] }, compactId);
      if (!sent || signal.aborted) {
        watcher.cancel();
        return;
      }
      watcher.markDelivered();
      const outcome = await watcher.promise;
      if (signal.aborted || outcome !== "done") return;
    }
    if (!resendPayload) return;
    // Local composer picker commands (/model, /permissions) open their picker without marking errorRetried or posting.
    if (openPickerCommand(draftKey, resendPayload.text, resendPayload.images.length)) {
      backToComposer();
      return;
    }
    if (key) setErrorRetried(key);
    backToComposer();
    const went = await sendMessageNow(resendPayload);
    if (!went && key) setErrorRetried((cur) => (cur === key ? undefined : cur));
  } catch (error) {
    if (!signal.aborted) notify(t("assistant-assistantchat.compact_start_failed", { error: errorText(error) }), "error");
  }
}
