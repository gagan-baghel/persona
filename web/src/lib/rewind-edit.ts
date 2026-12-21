// In-place message editing and rewind eligibility / execution (spec/fixtures/rewind-edit/eligibility.json, #18238).
// Loaded lazily off the first screen on user intent so FIRST_SCREEN_BUDGET adds zero bytes.
import { t } from "../i18n";
import { toast } from "../ui/atoms";
import { api, enc } from "./api";
import { FILE_RE, findContextBlocks } from "./compatibility";
import { contextXML } from "./context-xml";
import { sendDraft, splitQuotes } from "./drafts";
import { resolveDriver } from "./driver-descriptor";
import { activityOf } from "./format";
import { splitInlineTrailer } from "./inline-mentions";
import { injectedOf } from "./injected";
import type { ContextRef } from "./links";
import { itemHeaders } from "./manager-choice";
import { sourceOf } from "./message-source";
import { promptsOf, rewindDone, rewindSession, rewindTarget, type RewindReason, type RewindRestore, type RewindResult, type RewindTarget } from "./rewind";
import { takeCheckpointTurn } from "./rewind-checkpoints";
import { stateName } from "./state-labels";
import { isInterjectContext, parseUserText, replaceUserContextBlocks, tagAttrs, withoutViewErrors, type UserMessage } from "./turns";
import type { BranchPayload, DriverDescriptorWire, Item, Session, SessionCapabilities } from "./types";

export type RewindEditActionLabel = "edit" | "edit_as_new" | "none";

export type RewindEditBlockReason =
  | "archived"
  | "read_only"
  | "guest"
  | "non_user_item"
  | "unsupported"
  | "retired_segment"
  | "before_compact"
  | "offline"
  | "switching"
  | "needs_you"
  | "working"
  | "queued"
  | "image_only"
  | "images_unsupported";

export type RewindEditConfirmNotice = "agent_conversation" | "assistant_baseline";

export interface RewindEditSessionInput {
  session_id: string;
  assistant: boolean;
  assistant_kind?: string;
  agent?: string | null;
  source_kind?: string | null;
  is_subagent?: boolean;
  guest?: boolean;
  archived?: boolean;
  read_only?: boolean;
  state?: string;
  starting?: boolean;
  pending_interactions?: number;
  has_queued_messages?: boolean;
  has_pending_input?: boolean;
  switching?: boolean;
  local_sending?: boolean;
  capabilities?: SessionCapabilities | null;
  driver?: DriverDescriptorWire;
}

export interface RewindEditItemInput {
  id: string;
  role: string;
  kind: string;
  text?: string;
  has_images?: boolean;
  image_only?: boolean;
  queued?: boolean;
  wake?: boolean;
  from?: string;
  injected?: boolean;
  source_kind?: string;
  before_compact?: boolean;
  retired_segment?: boolean;
}

export interface RewindEditEligibilityInput {
  viewer_role: string;
  session: RewindEditSessionInput;
  item: RewindEditItemInput;
}

export interface RewindEditEligibility {
  show_edit_action: boolean;
  action_label: RewindEditActionLabel;
  can_edit_in_place: boolean;
  can_rewind: boolean;
  can_rewind_code: boolean;
  block_reason: RewindEditBlockReason | null;
  confirm_notice: RewindEditConfirmNotice | null;
}

const denied = (reason: RewindEditBlockReason): RewindEditEligibility => ({
  show_edit_action: false,
  action_label: "none",
  can_edit_in_place: false,
  can_rewind: false,
  can_rewind_code: false,
  block_reason: reason,
  confirm_notice: null,
});

const editAsNew = (reason: RewindEditBlockReason, imageOnly: boolean): RewindEditEligibility => ({
  show_edit_action: !imageOnly,
  action_label: imageOnly ? "none" : "edit_as_new",
  can_edit_in_place: false,
  can_rewind: false,
  can_rewind_code: false,
  block_reason: reason,
  confirm_notice: null,
});

const transientBlocked = (reason: RewindEditBlockReason, imageOnly: boolean): RewindEditEligibility => ({
  show_edit_action: !imageOnly,
  action_label: imageOnly ? "none" : "edit",
  can_edit_in_place: false,
  can_rewind: false,
  can_rewind_code: false,
  block_reason: reason,
  confirm_notice: null,
});

/** Evaluates edit / rewind eligibility per spec/fixtures/rewind-edit/eligibility.json. */
export function evaluateRewindEdit(input: RewindEditEligibilityInput): RewindEditEligibility {
  const s = input.session;
  const it = input.item;
  const caps = s.capabilities ?? null;
  const imageOnly = Boolean(it.image_only);

  if (s.archived) return denied("archived");
  if (input.viewer_role !== "full" || s.read_only || (caps !== null && caps.send === false)) {
    return denied("read_only");
  }
  if (s.guest) return editAsNew("guest", imageOnly);

  const isUser =
    it.role === "user" &&
    !it.queued &&
    !it.wake &&
    (it.from ?? "") === "" &&
    !it.injected &&
    (it.source_kind ?? "") === "" &&
    (it.kind === "text" || imageOnly);
  if (!isUser) return denied("non_user_item");

  let rewindSupported = false;
  if (s.is_subagent || s.session_id.includes("@")) {
    rewindSupported = false;
  } else if (s.assistant) {
    rewindSupported = caps?.rewind === true;
  } else if (caps?.rewind !== undefined) {
    rewindSupported = Boolean(caps.rewind);
  } else {
    const resolved = resolveDriver({ agent: s.agent, source_kind: s.source_kind, driver: s.driver });
    if (resolved.fromDescriptor && resolved.descriptor?.behaviors?.rewind === true) {
      rewindSupported = !s.source_kind;
    } else {
      rewindSupported = !s.source_kind && (!s.agent || s.agent === "claude");
    }
  }
  if (!rewindSupported) return editAsNew("unsupported", imageOnly);

  if (it.retired_segment) return editAsNew("retired_segment", imageOnly);
  if (it.before_compact) return editAsNew("before_compact", imageOnly);

  // Idle Assistant conversations at rest are reported as state="offline" while headless processes are released (#22457).
  if (!s.assistant && (s.state === "offline" || s.starting)) return transientBlocked("offline", imageOnly);
  if (s.switching) return transientBlocked("switching", imageOnly);
  if (s.state === "needs_you" || (s.pending_interactions ?? 0) > 0) return transientBlocked("needs_you", imageOnly);
  if (s.state === "working" || s.local_sending || (s.assistant && s.starting)) return transientBlocked("working", imageOnly);
  if (s.has_queued_messages || s.has_pending_input) return transientBlocked("queued", imageOnly);

  let canCode = false;
  if (!s.assistant) {
    if (caps?.rewind_code !== undefined) {
      canCode = Boolean(caps.rewind_code);
    } else {
      canCode = caps === null || caps.rewind === undefined || !caps.rewind;
    }
  }

  const notice: RewindEditConfirmNotice = s.assistant ? "assistant_baseline" : "agent_conversation";

  const editInPlace = Boolean(caps?.edit_in_place);
  if (imageOnly) {
    return {
      show_edit_action: false,
      action_label: "none",
      can_edit_in_place: false,
      can_rewind: editInPlace,
      can_rewind_code: editInPlace ? canCode : false,
      block_reason: "image_only",
      confirm_notice: editInPlace ? notice : null,
    };
  }
  if (it.has_images && !editInPlace) {
    return {
      show_edit_action: true,
      action_label: "edit_as_new",
      can_edit_in_place: false,
      can_rewind: true,
      can_rewind_code: canCode,
      block_reason: "images_unsupported",
      confirm_notice: notice,
    };
  }
  return {
    show_edit_action: true,
    action_label: "edit",
    can_edit_in_place: true,
    can_rewind: true,
    can_rewind_code: canCode,
    block_reason: null,
    confirm_notice: notice,
  };
}

/** Whether a terminal Claude session still needs the post-rewind box settle delay + clear_draft (#4605). */
export function needsTerminalDraftSettle(session: Session | undefined, assistant?: boolean): boolean {
  if (assistant || session?.assistant || !session || session.source_kind) return false;
  const resolved = resolveDriver(session);
  return resolved.fromDescriptor ? resolved.knownFamily === "claude" : (!session.agent || session.agent === "claude");
}

/** Human-readable localized label for a rewind/edit block code (or already-localized string passthrough). */
export function rewindBlockReasonText(code: string): string {
  switch (code) {
    case "":
      return "";
    case "offline":
      return stateName("offline");
    case "needs_you":
      return stateName("needs_you");
    case "working":
      return stateName("working");
    case "switching":
      return t("chat-rewind-edit.block_switching");
    case "queued":
      return t("chat-rewind-edit.block_queued");
    case "before_compact":
      return t("chat-rewind-edit.block_before_compact");
    case "retired_segment":
      return t("chat-rewind-edit.block_retired_segment");
    case "unsupported":
      return t("rewind.unsupported");
    default:
      return code;
  }
}

const entryOf = (it: Pick<Item, "id">) => it.id.split("#")[0];

/** Builds a RewindTarget (with exact `targetItemId`), optionally allowing image-only targets when `edit_in_place` is enabled. */
export function rewindTargetForItem(
  items: readonly Item[],
  messageId: string,
  opts?: { allowImageOnly?: boolean },
): (RewindTarget & { targetItemId: string }) | null {
  const list = items as Item[];
  const legacy = rewindTarget(list, messageId);
  if (legacy) return { ...legacy, targetItemId: messageId };
  if (!opts?.allowImageOnly) return null;
  const all = promptsOf(list);
  const at = all.findIndex((p) => p.id === messageId);
  if (at < 0) return null;
  return { prompt: "", occurrence: 1, promptsAfter: all.length - 1 - at, targetItemId: messageId };
}

/** Counts turns after `messageId` (and how many are injected/background/non-user turns) for the inline notice. */
export function turnsAfterMessage(items: readonly Item[], messageId: string): { turnsAfter: number; backgroundTurnsAfter: number } {
  const targetEntry = messageId.split("#")[0];
  let seenTarget = false;
  let pastTarget = false;
  let turnsAfter = 0;
  let backgroundTurnsAfter = 0;
  let lastEntry = "";
  for (const it of items) {
    const entry = entryOf(it);
    if (!seenTarget) {
      if (it.id === messageId || entry === targetEntry) seenTarget = true;
      continue;
    }
    if (!pastTarget) {
      if (entry === targetEntry) continue;
      pastTarget = true;
    }
    if (it.role !== "user" || it.queued || !(it.kind === "text" || (it.kind === "image" && !it.tool_use_id))) continue;
    if (entry === lastEntry) continue;
    lastEntry = entry;
    const isBackground = Boolean(it.wake || it.from || injectedOf(it) || sourceOf(it, null));
    if (isBackground) backgroundTurnsAfter++;
    else turnsAfter++;
  }
  return { turnsAfter, backgroundTurnsAfter };
}

export interface EditableMessageTarget {
  id: string;
  /** Plain editable prose shown in the inline editor textarea. */
  editableText: string;
  /** Leading quotes shown as quote cards inside the inline editor. */
  quotes: string[];
  /** Whether the message carries binary image items. */
  hasImages: boolean;
  /** Item ID to pass as `reuse_images_from_item_id` when replacing text on an image-bearing message. */
  reuseImagesFromItemId?: string;
  /** Reconstructs the wire text preserving quotes, contexts, skills, files, and attached photos. */
  buildWireText: (nextText: string) => string;
}

const ATTACHED_IMAGES_RE = /<attached_images>[\s\S]*?<\/attached_images>/g;

type WireBlock = {
  start: number;
  end: number;
  kind: "context" | "skill-instructions" | "interject" | "file" | "images";
  raw: string;
};

function collectWireBlocks(text: string): WireBlock[] {
  const ctxSpans = findContextBlocks(text);
  const blocks: WireBlock[] = ctxSpans.map((b) => {
    const attrs = tagAttrs(b.attrs);
    const kind = attrs.kind === "skill-instructions"
      ? "skill-instructions"
      : isInterjectContext(attrs)
        ? "interject"
        : "context";
    return { start: b.start, end: b.end, kind, raw: text.slice(b.start, b.end) };
  });
  const insideContext = (start: number, end: number) => ctxSpans.some((c) => start < c.end && end > c.start);
  for (const [re, kind] of [
    [FILE_RE, "file"],
    [ATTACHED_IMAGES_RE, "images"],
  ] as const) {
    const rx = new RegExp(re.source, re.flags);
    for (let m = rx.exec(text); m; m = rx.exec(text)) {
      const start = m.index;
      const end = start + m[0].length;
      if (!insideContext(start, end)) blocks.push({ start, end, kind, raw: m[0] });
    }
  }
  return blocks.sort((a, b) => a.start - b.start);
}

function joinWireBlocks(blocks: readonly WireBlock[], source: string): string {
  let out = "";
  for (let i = 0; i < blocks.length; i++) {
    if (i > 0) {
      const gap = source.slice(blocks[i - 1].end, blocks[i].start);
      out += /^\s+$/.test(gap) ? gap : "\n\n";
    }
    out += blocks[i].raw;
  }
  return out;
}

function splitWireWrappers(raw: string): {
  source: string;
  allBlocks: WireBlock[];
  leading: WireBlock[];
  prose: string;
  trailing: WireBlock[];
} {
  const source = splitInlineTrailer(replaceUserContextBlocks(withoutViewErrors(raw))).text;
  const allBlocks = collectWireBlocks(source);
  let start = 0;
  let end = source.length;
  const leading: WireBlock[] = [];
  const trailing: WireBlock[] = [];

  const skipWS = (i: number, limit: number) => {
    while (i < limit && /\s/.test(source[i])) i++;
    return i;
  };
  const rtrimWS = (i: number, floor: number) => {
    while (i > floor && /\s/.test(source[i - 1])) i--;
    return i;
  };

  let lo = 0;
  let hi = allBlocks.length - 1;
  while (lo <= hi) {
    const nextStart = skipWS(start, end);
    if (allBlocks[lo].start === nextStart) {
      if (allBlocks[lo].kind !== "interject") leading.push(allBlocks[lo]);
      start = allBlocks[lo].end;
      lo++;
      continue;
    }
    break;
  }
  const proseStart = skipWS(start, end);
  while (hi >= lo) {
    const prevEnd = rtrimWS(end, proseStart);
    if (allBlocks[hi].end === prevEnd && allBlocks[hi].start >= proseStart) {
      if (allBlocks[hi].kind !== "interject") trailing.unshift(allBlocks[hi]);
      end = allBlocks[hi].start;
      hi--;
      continue;
    }
    break;
  }
  const proseEnd = rtrimWS(end, proseStart);
  return { source, allBlocks, leading, prose: source.slice(proseStart, proseEnd), trailing };
}

/** Prepares a UserMessage for in-place editing, preserving leading quotes and structured metadata wrappers. */
export function prepareEditableMessage(msg: {
  id: string;
  text: string;
  editText?: string;
  inlineTrailer?: string;
  contexts?: UserMessage["contexts"];
  rawInput?: Item[];
  hasImages?: boolean;
  canReuseImages?: boolean;
}): EditableMessageTarget {
  const split = splitQuotes(msg.text);
  const editableText = split ? split.rest : msg.text;
  const quotes = split ? split.quotes : [];
  const rawCombined = msg.rawInput
    ?.filter((it) => it.role === "user" && it.kind === "text" && it.text)
    .map((it) => it.text!)
    .join("\n");

  const buildWireText = (nextText: string): string => {
    const quotePrefix = quotes.length
      ? `${quotes.map((q) => q.split("\n").map((line) => `> ${line}`).join("\n")).join("\n\n")}\n\n`
      : "";
    const base = rawCombined || msg.editText || msg.text;
    const wrappers = splitWireWrappers(base);

    // Inline reference byte offsets become stale when prose is edited; serialize contexts explicitly as XML blocks
    // while keeping any skill-instructions, attached files, and attached photos from the original wire text.
    if (msg.inlineTrailer && msg.contexts?.length) {
      const skillBlocks = wrappers.allBlocks.filter((b) => b.kind === "skill-instructions");
      const attachmentBlocks = wrappers.allBlocks.filter((b) => b.kind === "file" || b.kind === "images");
      const ctxPrefix = msg.contexts
        .map((c) => contextXML({ ...c, kind: c.kind as ContextRef["kind"], title: c.title ?? "", url: c.url ?? "" }))
        .join("\n");
      const parts = [
        skillBlocks.length ? joinWireBlocks(skillBlocks, wrappers.source) : "",
        ctxPrefix,
        `${quotePrefix}${nextText}`,
        attachmentBlocks.length ? joinWireBlocks(attachmentBlocks, wrappers.source) : "",
      ].filter(Boolean);
      return parts.join("\n\n");
    }

    let nextProse = `${quotePrefix}${nextText}`;
    if (editableText) {
      if (quotePrefix && wrappers.prose.startsWith(quotePrefix)) {
        const body = wrappers.prose.slice(quotePrefix.length);
        if (body.includes(editableText)) {
          const at = body.lastIndexOf(editableText);
          nextProse = `${quotePrefix}${body.slice(0, at)}${nextText}${body.slice(at + editableText.length)}`;
        }
      } else if (wrappers.prose.includes(editableText)) {
        const at = wrappers.prose.lastIndexOf(editableText);
        nextProse = `${wrappers.prose.slice(0, at)}${nextText}${wrappers.prose.slice(at + editableText.length)}`;
      }
    }

    const parts = [
      wrappers.leading.length ? joinWireBlocks(wrappers.leading, wrappers.source) : "",
      nextProse,
      wrappers.trailing.length ? joinWireBlocks(wrappers.trailing, wrappers.source) : "",
    ].filter(Boolean);
    return parts.join("\n\n");
  };

  return {
    id: msg.id,
    editableText,
    quotes,
    hasImages: Boolean(msg.hasImages),
    reuseImagesFromItemId: msg.hasImages && msg.canReuseImages ? msg.id : undefined,
    buildWireText,
  };
}

/** Finds the latest user message eligible for quick ↑ / Esc Esc in-place editing (never skips over an uneditable last input). */
export function lastEditableInPlaceMessage(
  items: readonly Item[],
  session: Session | undefined,
  opts?: { assistant?: boolean; localSending?: boolean },
): EditableMessageTarget | null {
  if (!session) return null;
  const list = items as Item[];
  const last = promptsOf(list).at(-1);
  if (!last) return null;
  const blocks = list.filter((it) => entryOf(it) === entryOf(last));
  if (!blocks.length) return null;
  const hasImages = blocks.some((it) => it.kind === "image" && !it.tool_use_id);
  const textBlocks = blocks.filter((it) => it.kind === "text");
  const hasText = Boolean(last.raw.trim());
  const imageOnly = hasImages && !hasText;
  if (blocks.some((it) => it.full_size)) return null;
  const injected = blocks.some((it) => Boolean(injectedOf(it)));
  const sourceKind = blocks.map((it) => sourceOf(it, null)?.kind ?? "").find(Boolean) ?? "";
  const from = blocks.map((it) => it.from ?? "").find(Boolean) ?? "";
  const wake = blocks.some((it) => Boolean(it.wake));
  const beforeCompact = blocks.some((it) => Boolean(it.before_compact));
  const retiredSegment = blocks.some((it) => Boolean(it.retired_segment));
  const queued = blocks.some((it) => Boolean(it.queued));

  const decision = evaluateRewindEdit({
    viewer_role: "full",
    session: {
      session_id: session.session_id,
      assistant: Boolean(opts?.assistant ?? session.assistant),
      agent: session.agent,
      source_kind: session.source_kind ?? null,
      is_subagent: session.is_subagent,
      guest: session.guest,
      archived: session.archived,
      read_only: Boolean(session.read_only_reason),
      state: activityOf(session),
      starting: session.starting,
      pending_interactions: session.pending_interactions,
      has_queued_messages:
        (session.queued?.length ?? 0) > (session.queued_relayed ?? 0) ||
        Boolean(session.undelivered?.some((m) => m.state === "waiting")),
      has_pending_input: session.pending_input,
      switching: session.switching,
      local_sending: Boolean(opts?.localSending || session.compaction?.state === "running"),
      capabilities: session.capabilities ?? null,
      driver: session.driver,
    },
    item: {
      id: last.id,
      role: "user",
      kind: imageOnly ? "image" : "text",
      text: last.raw,
      has_images: hasImages,
      image_only: imageOnly,
      queued,
      wake,
      from,
      injected,
      source_kind: sourceKind,
      before_compact: beforeCompact,
      retired_segment: retiredSegment,
    },
  });
  if (!decision.can_edit_in_place) return null;

  const parsed = parseUserText(textBlocks.map((it) => it.text ?? "").join("\n"));
  return prepareEditableMessage({
    id: last.id,
    text: parsed.text,
    inlineTrailer: parsed.inlineTrailer,
    contexts: parsed.contexts,
    rawInput: blocks,
    hasImages,
    canReuseImages: Boolean(session.capabilities?.edit_in_place),
  });
}

/** Pure "Rewind to here" execution (Menu action): rewinds conversation (or code+conversation) and shows feedback. */
export async function runRewindTo(opts: {
  mid: string;
  sid: string;
  draftKey: string;
  items: readonly Item[];
  messageId: string;
  text: string;
  restore: RewindRestore;
  declared: boolean;
  assistant: boolean;
  allowImageOnly: boolean;
  expectedHistory?: string;
}): Promise<RewindResult> {
  const target = rewindTargetForItem(opts.items, opts.messageId, { allowImageOnly: opts.allowImageOnly });
  if (!target) throw new Error(t("rewind.no_text"));
  const checkpointTurn = takeCheckpointTurn(opts.draftKey);
  const res = await rewindSession(opts.mid, opts.sid, target, opts.restore, {
    targetItemId: target.targetItemId,
    expectedHistory: opts.expectedHistory,
    reason: "rewind",
    ...(opts.restore === "code_and_conversation" ? { checkpointTurn } : {}),
  });
  const done = rewindDone(res, opts.restore);
  toast(done.text, done.tone);
  // The restored prompt goes back into the composer on both paths; the checkpoint path keeps the files it restored
  // on disk and leaves the safety ref with the node.
  if (res.input_cleared && opts.text.trim()) sendDraft(opts.draftKey, { type: "replace", text: opts.text });
  else if (!opts.declared && !opts.assistant && !res.input_cleared) toast(t("rewind.input_kept"), "info");
  return res;
}

/** Executes Phase 1 of an in-place edit (conversation-only rewind with `reason: "edit"`). */
export async function runInPlaceEditRewind(opts: {
  mid: string;
  sid: string;
  items: readonly Item[];
  messageId: string;
  expectedHistory?: string;
}): Promise<{ result: RewindResult; target: RewindTarget & { targetItemId: string } }> {
  const target = rewindTargetForItem(opts.items, opts.messageId, { allowImageOnly: true });
  if (!target) throw new Error(t("rewind.no_text"));
  const result = await rewindSession(opts.mid, opts.sid, target, "conversation", {
    targetItemId: target.targetItemId,
    expectedHistory: opts.expectedHistory,
    reason: "edit" satisfies RewindReason,
  });
  return { result, target };
}

/** Shows a calm toast explaining why in-place editing is currently blocked (kept off the first screen). */
export function notifyEditBlocked(block: string): void {
  toast(t("chat-rewind-edit.blocked_toast", { reason: rewindBlockReasonText(block) }), "info");
}

/** Lazily fetches a read-only historical branch snapshot on user tap ("‹ 1/2 ›" or tail disclosure). */
export function fetchBranch(
  mid: string,
  sid: string,
  branchId: string,
  opts?: { manager?: string; signal?: AbortSignal },
): Promise<BranchPayload> {
  return api<BranchPayload>(
    `/assistant/conversations/${enc(mid)}/${enc(sid)}/branches/${enc(branchId)}?fold_work=1&lazy_images=1`,
    { signal: opts?.signal, headers: itemHeaders(opts?.manager) },
  );
}
