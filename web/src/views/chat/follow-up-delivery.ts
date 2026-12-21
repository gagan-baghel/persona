import { canonicalLauncher, sessionActualLauncher } from "../../lib/assistant-models";
import { explicitLauncherModel } from "../../lib/compatibility";
import { activityOf } from "../../lib/format";
import type { Session } from "../../lib/types";

export type FollowUpDeliveryMode = "send" | "immediate" | "queue";
export type FollowUpOverride = "immediate" | "queue";

interface TurnOptions {
  launcher?: string;
  model?: string;
  effort?: string;
  permissionMode?: string;
}

export interface FollowUpDeliveryOptions {
  assistant: boolean;
  interject: boolean;
  backgroundEnded: boolean;
  heldBackground: boolean;
  cardWaits: boolean;
  next?: TurnOptions;
  claudeVersion?: string;
}

export interface FollowUpSendPlan {
  /** Whether the outgoing message should optimistically render in the queue strip. */
  queueing: boolean;
  /** Explicit `steer` wire field for POST /sessions/{mid}/{sid}/messages (`undefined` omits it). */
  steer?: boolean;
}

function hasNativeQueue(row: Session): boolean {
  return (row.queued?.length ?? 0) > (row.queued_relayed ?? 0);
}

/** The writing capabilities and legacy native queues the hub exposes on Agent rows. */
export function agentQueuesFollowUp(row: Session): boolean {
  return hasNativeQueue(row) || Boolean(row.capabilities?.queue_edit || row.capabilities?.queue_send_now) ||
    row.space_kind === "codex_app" || row.agent === "agy" ||
    (row.source_kind !== "runtime" && (!row.agent || row.agent === "claude"));
}

function changesTurnOptions(row: Session, next?: TurnOptions): boolean {
  if (!next) return false;
  const launcher = sessionActualLauncher(row);
  const model = explicitLauncherModel(next.model);
  return Boolean(
    (next.launcher && launcher && canonicalLauncher(next.launcher) !== canonicalLauncher(launcher)) ||
    (model && model !== row.model && model !== row.requested_model) ||
    (next.effort && next.effort !== row.effort) ||
    (next.permissionMode && row.permission_mode && next.permissionMode !== row.permission_mode),
  );
}

/** Older hubs can flag an idle row as needs_you solely for expired receipts. Those inputs have left the queue. */
function onlyExpiredReceipts(row: Session): boolean {
  return (row.status === "idle" || row.status === "done") &&
    !row.starting && row.state !== "working" && !row.background_working && !row.background_waiting &&
    !row.pending_interactions && row.view?.reason?.kind !== "cards" && !row.attention_reason &&
    !row.pending_switch && !row.switching && !row.bypass_pending && !row.pending_input && !row.queued?.length &&
    Boolean(row.undelivered?.length && row.undelivered.every((m) => m.state === "failed" && m.reason === "receipt_expired"));
}

/**
 * Strict safety guard: returns true while a busy session is waiting on user attention,
 * compaction, launcher/permission switch, or held background tasks, where follow-ups MUST
 * stay queued and NEVER send `steer: true`.
 */
export function isFollowUpSafetyGuarded(row: Session | undefined, {
  heldBackground, cardWaits,
}: Pick<FollowUpDeliveryOptions, "heldBackground" | "cardWaits">): boolean {
  if (!row) return false;
  const state = activityOf(row);
  if (row.compaction?.state === "running" || (cardWaits && state !== "offline")) return true;
  if (state === "needs_you") return !(!heldBackground && onlyExpiredReceipts(row));
  if (state === "working" && heldBackground) return true;
  return Boolean(row.pending_interactions || row.pending_switch || row.bypass_pending);
}

/**
 * Whether a busy follow-up in this session may steer/interrupt the active turn (either from
 * the unified Steer preference or a single-message Cmd/Ctrl+Enter override).
 */
export function canSteerFollowUp(row: Session | undefined, {
  assistant, backgroundEnded, heldBackground, cardWaits, next,
}: Omit<FollowUpDeliveryOptions, "interject" | "claudeVersion">): boolean {
  if (!row) return false;
  if (isFollowUpSafetyGuarded(row, { heldBackground, cardWaits })) return false;
  if (activityOf(row) !== "working" || backgroundEnded) return false;
  if (hasNativeQueue(row)) return false;
  if (assistant && (row.guest || row.origin === "inbox" || changesTurnOptions(row, next))) return false;
  return true;
}

/** Pre-send UI prediction from the visible row and settings. The receipt owns races and runtime-only fallbacks. */
export function followUpDeliveryMode(row: Session | undefined, opts: FollowUpDeliveryOptions): FollowUpDeliveryMode {
  if (!row) return "send";
  const { assistant, interject, backgroundEnded, heldBackground, cardWaits } = opts;
  const state = activityOf(row);
  if (row.compaction?.state === "running" || (cardWaits && state !== "offline")) return "queue";
  if (state === "needs_you") return !heldBackground && onlyExpiredReceipts(row) ? "send" : "queue";
  if (state !== "working") return "send";
  if (heldBackground) return "queue";
  if (backgroundEnded) return "send";
  if (row.pending_interactions || row.pending_switch || row.bypass_pending) return "queue";

  if (interject && canSteerFollowUp(row, opts)) return "immediate";

  if (!assistant) {
    if (agentQueuesFollowUp(row)) return "queue";
    return row.agent === "codex" ? "immediate" : "send";
  }
  return "queue";
}

/**
 * Resolves optimistic queueing state and the single `steer` wire field for POST .../messages.
 * Never sets `steer: true` when safety guards or turn constraints disallow steering.
 */
export function followUpSendPlan(row: Session | undefined, opts: FollowUpDeliveryOptions & {
  override?: FollowUpOverride;
  sendNow?: boolean;
  controlOrEdit?: boolean;
}): FollowUpSendPlan {
  if (opts.controlOrEdit) return { queueing: false };
  const mode = followUpDeliveryMode(row, opts);
  const steerable = canSteerFollowUp(row, opts);

  if (!steerable) {
    return { queueing: mode === "queue" && !opts.sendNow };
  }
  if (opts.override === "immediate") {
    return { queueing: false, steer: true };
  }
  if (opts.override === "queue") {
    return { queueing: true, steer: false };
  }
  if (opts.interject && mode === "immediate") {
    return { queueing: false, steer: true };
  }
  return { queueing: mode === "queue" && !opts.sendNow };
}
