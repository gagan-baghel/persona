import { stripLeadingContextBlocks } from "./compatibility";
import { parseAPIError } from "./api-errors";
import { injectedOf } from "./injected";
import { hasOwnerRequestContext, sourceMetadataKind } from "./message-source";
import { readPersonaToolCall } from "./persona-tool-call";
import type { Item, MessageSource } from "./types";

// Full-caliber background folding in the main conversation (#7711's push grading): which rounds the owner need not see,
// and which must stay visible. Pure functions shared by lib/turns.ts and the inline background grouping, so both read
// one classification (docs/assistant/assistant.md "Background rounds"). `pushGrading` off keeps the older rules exactly.

/** What a folded background round is. */
export type BackgroundFoldCategory =
  | "supervision"
  | "conversation"
  | "patrol"
  | "scheduled_task"
  | "internal_review"
  | "settled_approval"
  | "extension"
  | "notice";

/** Live pending approval/decision/plan identifiers for keeping active cards fail-visible while letting settled rounds fold. */
export interface ActivePendingSignals {
  activeToolUseIds?: ReadonlySet<string>;
  activeInteractionIds?: ReadonlySet<string>;
  activePlanIds?: ReadonlySet<string>;
}

export interface MainChatFoldSwitches {
  isMain?: boolean;
  /** `AssistantInfo.main_background_folded` is not off (lib/background-fold.ts). */
  foldBackground?: boolean;
  /** The hub's push grading switch (`hello.push_grading` / `push_grading`). */
  pushGrading?: boolean;
}

/** Effective timeline mode for direction leader conversations (`"legacy"` restores pre-#33055 behavior). */
export type LeaderTimelineMode = "legacy" | "focused" | "full";

export interface LeaderTimelineModeInputs {
  /** Effective `core/conversation.leader-timeline` placement is explicitly enabled (`pinned`). */
  enabled: boolean;
  /** Conversation is a direction leader (and not the main conversation). */
  isDirectionLeader: boolean;
  /** Saved per-conversation view preference (`persona.leaderTimelineMode:<sessionKey>` === `"full"`). */
  preferredFullLog: boolean;
}

/** Derive one single timeline mode from placement opt-in, direction-leader identity, and per-conversation view choice. */
export function resolveLeaderTimelineMode({ enabled, isDirectionLeader, preferredFullLog }: LeaderTimelineModeInputs): LeaderTimelineMode {
  if (!enabled || !isDirectionLeader) return "legacy";
  return preferredFullLog ? "full" : "focused";
}

export interface LeaderChatFoldSwitches {
  mode?: LeaderTimelineMode;
  /** `AssistantInfo.main_background_folded` is not off (lib/background-fold.ts). */
  foldBackground?: boolean;
}

/** Full-caliber folding runs only in the main conversation with both switches on; anything else keeps the old rules. */
export function foldsMainChatBackground(s: MainChatFoldSwitches): boolean {
  return s.isMain === true && s.foldBackground === true && s.pushGrading === true;
}

/** Direction leader conversations fold routine automated rounds inline only in Focused view while background folding is on. */
export function foldsLeaderChatBackground(s: LeaderChatFoldSwitches): boolean {
  return s.mode === "focused" && s.foldBackground === true;
}

/** A receipt as JSON, tolerating a runtime's leading timestamp headers (`{` … `}` taken as written). */
export function receiptOf(result: Item | undefined): Record<string, unknown> | undefined {
  const text = result?.text ?? "", start = text.indexOf("{"), end = text.lastIndexOf("}");
  if (start < 0 || end <= start) return undefined;
  try {
    const value: unknown = JSON.parse(text.slice(start, end + 1));
    return value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
  } catch { return undefined; }
}

const INTERRUPT_MARKERS = new Set(["已中断", "Interrupted", "中断しました"]); // i18n-ignore: transcript markers
const RETRY_SUFFIX = "（正在重试）"; // i18n-ignore: transcript.APIRetrying

/** A terminal (not retrying) API error, an interruption or a refusal: the round must stay visible. */
function terminalNotice(it: Item): boolean {
  if (it.model_refusal) return true;
  const text = it.kind === "notice" && !it.task && !it.wake ? it.text?.trimEnd() ?? "" : "";
  return !!text && (INTERRUPT_MARKERS.has(text) || !text.endsWith(RETRY_SUFFIX) && parseAPIError(text) !== null);
}

/** A round holding a successful `schedule_run_quiet` (`{"quiet":true}`): the run ended with nothing to report. */
function quietScheduledRun(items: readonly Item[], results?: ReadonlyMap<string, Item>): boolean {
  return items.some((it) => it.kind === "tool_use" && readPersonaToolCall(it).bareName === "schedule_run_quiet" && it.tool_use_id
    && !results?.get(it.tool_use_id)?.is_error && receiptOf(results?.get(it.tool_use_id))?.quiet === true);
}

/** An explicit P1 notify_user without the owner's own words: background news either classifier may fold. */
export const backgroundNewsNotice = (input: Item["tool_input"]): boolean => input?.push_level === "P1" && !input?.owner_quote;

/** Whether an ask_user tool call is still actively waiting for the owner (not yet settled). */
export function isActiveAskUserCall(
  it: Item,
  result: Item | undefined,
  active?: ActivePendingSignals,
): boolean {
  if (!result) return true;
  if (it.tool_use_id && active?.activeToolUseIds?.has(it.tool_use_id)) return true;
  const ixId = receiptOf(result)?.interaction_id;
  return typeof ixId === "string" && Boolean(active?.activeInteractionIds?.has(ixId));
}

/** Single-pass scan for owner-visible signals vs settled approval/decision calls. */
function roundSignal(items: readonly Item[], results?: ReadonlyMap<string, Item>, active?: ActivePendingSignals): "owner" | "settled" | false {
  let settled = false;
  for (const it of items) {
    if (it.supervisionUser || it.supervision_user || it.fold?.supervision_user || terminalNotice(it)) return "owner";
    if (it.kind !== "tool_use") continue;
    const { bareName: name, input } = readPersonaToolCall(it);
    const result = it.tool_use_id ? results?.get(it.tool_use_id) : undefined;
    if (name === "urgent_call") return "owner";
    if (name === "ask_user") {
      if (isActiveAskUserCall(it, result, active)) return "owner";
      if (!result?.is_error) settled = true;
      continue;
    }
    if (result?.is_error) continue;
    if (name === "task_plan") {
      if (!result) return "owner";
      const rec = receiptOf(result);
      const planId = typeof rec?.plan_id === "string" ? rec.plan_id : typeof rec?.id === "string" ? rec.id : undefined;
      if (planId && active?.activePlanIds?.has(planId)) return "owner";
      settled = true;
      continue;
    }
    // An explicit P1 notice without the owner's own words is background news; anything else rings the owner.
    if (name === "notify_user") { if (backgroundNewsNotice(input)) continue; return "owner"; }
    if (name === "supervision_finish") {
      if (input?.visibility === "user" || receiptOf(result ?? it)?.visibility === "user") return "owner";
    } else if (name === "task_review") {
      if (input?.verdict === "needs_user") return "owner";
      if (input?.verdict === "accepted" && (input?.user_check === true || receiptOf(result ?? it)?.background !== true)) return "owner";
    } else if (name === "ask_escalate" && receiptOf(result ?? it)?.background !== true) {
      return "owner";
    }
  }
  return settled ? "settled" : false;
}

export interface BackgroundRound {
  /** The round's items in arrival order, its opening input first; its display provenance (lib/message-source.ts). */
  items: readonly Item[];
  source?: MessageSource;
  results?: ReadonlyMap<string, Item>;
  active?: ActivePendingSignals;
}

// The original ask_later receipt is the same in every locale. Only card_wake_retry's outer prelude is localized.
const CARD_ANSWER_HEADER = /^🔔 你 \d{2}-\d{2} \d{2}:\d{2} 用 ask_user 问过用户（wait: false，当时没有等回答）：$/u; // i18n-ignore: transcript marker
const CARD_ANSWER_MARKER = "用户在卡片上回答了："; // i18n-ignore: transcript marker
const CARD_ANSWER_NEXT = "照用户的回答接着做，做了什么、还要用户做什么，简短告诉用户。"; // i18n-ignore: transcript marker
const CARD_ANSWER_PARTIAL = "当时问了几个问题，上面没列出的用户没有答，需要的话再问（ask_user）。"; // i18n-ignore: transcript marker
const CARD_ANSWER_FOOTER = "（这是 Persona 的通知，不是用户在这里发的消息。）"; // i18n-ignore: transcript marker
const CARD_ANSWER_RETRY = new Set([
  "The previous turn left this card unhandled. Take action in this turn. Check whether the user's choice was already carried out before proceeding, and tell the user the result.",
  "上一个回合没有处理这张卡片。请在本回合处理。先核对用户选定的操作是否已执行，再继续处理并告诉用户结果。", // i18n-ignore: transcript marker
  "前のターンでこのカードが処理されませんでした。このターンで対応してください。ユーザーが選んだ操作が実行済みか確認してから対応し、結果をユーザーに伝えてください。", // i18n-ignore: transcript marker
]);
const CARD_ANSWER_RELAY_ID = /^segment-once:relay-[a-f0-9]{24}(?:-retry)?$/;

function cardAnswerBullets(text: string): string[] {
  if (!text.startsWith("- ")) return [];
  const bullets = text.slice(2).split("\n- ");
  return bullets.every((entry) => !/\n(?! {6})/.test(entry)) ? bullets : [];
}

/** The complete manager-authored receipt can recover owner provenance from old Persona notices. */
function hasHistoricalCardAnswer(input: Item): boolean {
  const raw = input.text ?? "";
  const clientId = input.client_msg_id;
  if (input.from || clientId && !CARD_ANSWER_RELAY_ID.test(clientId)) return false;
  const metadata = sourceMetadataKind(raw);
  if (metadata.found && metadata.kind !== "notice" || clientId && metadata.relayId && clientId !== `segment-once:${metadata.relayId}`) return false;
  const sections = stripLeadingContextBlocks(raw).trim().split("\n\n");
  if (CARD_ANSWER_RETRY.has(sections[0])) sections.shift();
  if (sections.length !== 4) return false;
  const [questions, answers, next, footer] = sections;
  const headerEnd = questions.indexOf("\n");
  if (headerEnd < 0 || !CARD_ANSWER_HEADER.test(questions.slice(0, headerEnd))
      || !cardAnswerBullets(questions.slice(headerEnd + 1)).length || footer !== CARD_ANSWER_FOOTER
      || next !== CARD_ANSWER_NEXT && next !== CARD_ANSWER_NEXT + CARD_ANSWER_PARTIAL
      || !answers.startsWith(CARD_ANSWER_MARKER + "\n")) return false;
  const choices = cardAnswerBullets(answers.slice(CARD_ANSWER_MARKER.length + 1));
  return choices.length > 0 && choices.every((choice) => choice.includes(" → "));
}

/** Owner provenance keeps the entire round inline, including while the assistant is still replying. */
export function ownerVisibleBackgroundRound({ items, source }: BackgroundRound): boolean {
  if (!source) return false;
  if (source.owner_subscribed === true || source.owner_quoted === true) return true;
  const input = items.find((it) => it.role === "user" && it.kind === "text");
  if (source.kind === "conversation") return !!input && hasOwnerRequestContext(input.text ?? "");
  return source.kind === "notice" && source.title === "Persona" && !!input && hasHistoricalCardAnswer(input);
}

/** The category this round folds under; undefined (fail-visible) keeps it: an unknown source, an owner signal, an
 *  unmarked legacy reminder, or a notice that is not done. */
export function backgroundFoldCategory(round: BackgroundRound, opts?: { leaderFocused?: boolean }): BackgroundFoldCategory | undefined {
  const { items, source, results, active } = round;
  if (!items.length || ownerVisibleBackgroundRound(round)) return undefined;
  const sig = roundSignal(items, results, active);
  if (sig === "owner") return undefined;
  const input = items.find((it) => it.role === "user" && it.kind === "text"), injected = input ? injectedOf(input) : null;
  let cat: BackgroundFoldCategory | undefined;
  if (source?.kind === "supervision" || !source && injected?.state === "supervise") cat = "supervision";
  else if (source?.kind === "conversation") cat = "conversation";
  else if (source?.kind === "patrol" || source?.kind === "followup") {
    if (injected?.state !== "limit_continue" && injected?.state !== "limit_fallback" && injected?.state !== "wake"
      && !(opts?.leaderFocused && source.kind === "followup" && !source.title?.trim())
      && (opts?.leaderFocused || source.push === "asked" || quietScheduledRun(items, results))) {
      cat = "patrol";
    }
  } else if (source?.kind === "scheduled_task") cat = "scheduled_task";
  else if (injected?.kind === "extension_event") cat = injected.state === "info" ? "extension" : undefined;
  else if (injected?.kind === "task_notice") cat = injected.state === "done" ? "notice" : undefined;
  else if (source?.kind === "notice") cat = "notice";
  return cat && sig === "settled" ? "settled_approval" : cat;
}
