import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { chatLines } from "./turns";
import { splitBackgroundActivity } from "./quiet-activity";
import { backgroundFoldCategory, foldsMainChatBackground } from "./main-chat-fold";
import { hasOwnerRequestContext } from "./message-source";
import type { FeedItem } from "./feed";
import type { Item, MessageSource } from "./types";

// The hub's own ask-later texts, read at test time as views/chat/supervision-prompt.test.ts reads its goldens: an
// import would make the image's web stage need the server's test data (scripts/test/test_docker_context.py).
const hubGolden = (name: string) =>
  readFileSync(new URL(`../../../server/internal/assistant/testdata/prompts/${name}.golden`, import.meta.url), "utf8");
const cardAnswer = hubGolden("ask_later.answered");
const partialCardAnswer = hubGolden("ask_later.answered_in_part");
const closedCard = hubGolden("ask_later.closed");
const expiredCard = hubGolden("ask_later.expired");
const expiredAfterUserSpoke = hubGolden("ask_later.expired_after_user_wrote");

// Full-caliber background folding in the main conversation (lib/main-chat-fold.ts, #7711). Every fixture is fictional:
// synthetic provenance, synthetic words, no real machine or person's name.

const at = (seconds: number) => new Date(Date.parse("2026-11-01T10:00:00Z") + seconds * 1000).toISOString();
let id = 0;
const item = (seq: number, role: Item["role"], kind: Item["kind"], extra: Partial<Item> = {}): Item => ({
  id: `x${++id}#0`, seq, ts: at(seq), role, kind, ...extra,
});
const answer = (seq: number, text = "The fictional checks are complete.") => item(seq, "assistant", "text", { text });
const call = (seq: number, name: string, tool_input: Record<string, unknown> = {}) =>
  item(seq, "assistant", "tool_use", { tool_name: `mcp__persona__${name}`, tool_use_id: `call${seq}`, tool_input });
const result = (seq: number, use: Item, text = "{}", is_error = false) =>
  item(seq, "user", "tool_result", { tool_use_id: use.tool_use_id, text, is_error });
/** A relay's canonical envelope, exactly as server/internal/prompts/assistant/relay.md renders it. */
const relayEnvelope = (extraBlocks = "") =>
  `<persona-context kind="context" title="来自对话「Release desk」" url="">\n` +
  "这条消息不是用户本人发的，是 Persona 的另一段对话（side-1）用 conversation_send 发来的，第 1 跳（最多 3 跳）。\n" +
  "按里面说的做。要把结果告诉那段对话就用 conversation_send 发回 side-1；只是确认收到就不要回，免得两段对话来回发。\n" +
  "</persona-context>\n" + extraBlocks;

const relayed = (seq: number, text = "Check the fictional release notes.", ownerQuote = false): Item => {
  const quote = ownerQuote
    ? `<persona-context kind="owner-request" message_id="m-1">\nBelow are the owner's own words (November 1, 10:00).\nThis is their fictional request.\n</persona-context>\n`
    : "";
  return item(seq, "user", "text", {
    text: relayEnvelope(quote) + text,
    source: { kind: "conversation", conversation_id: "side-1", title: "Release desk" },
  });
};

const scheduled = (seq: number, kind: "patrol" | "followup" | "scheduled_task", push?: string): Item =>
  item(seq, "user", "text", {
    text: "Fictional scheduled prompt: read every inbox and summarize it.",
    ...(kind === "scheduled_task"
      ? { source: { kind, title: "codex heartbeat" } }
      : {
          injected: { kind: "followup", state: kind === "patrol" ? "daily" : "once", title: "Morning brief", line: "Scheduled task “Morning brief” started", detail: "Read every inbox and summarize it." },
          source: { kind, title: "Morning brief", ...(push ? { push } : {}) },
        }),
  });

const extensionEvent = (seq: number, state: "info" | "warning" | "critical"): Item =>
  item(seq, "user", "text", {
    text: "This is an event reported by an extension, not a message from the user.\nAn extension reported something.",
    injected: { kind: "extension_event", state, title: "fictional-ext", line: "fictional-ext reported something" },
  });

const taskNotice = (seq: number, state: "done" | "needs" | "failed" | "interrupted"): Item =>
  item(seq, "user", "text", {
    text: `🔔 任务「Fictional task」做完了\n这是 Persona 的任务通知\nA fictional task finished.`, // i18n-ignore: the hub's injected notice
    injected: { kind: "task_notice", state, title: "Fictional task", line: "Fictional task finished" },
  });

const supervision = (seq: number, level: "triage" | "user" = "triage"): Item =>
  item(seq, "user", "text", {
    text: `📋 督办：你派出去的任务有 1 个要你处理\n<persona-supervision level="${level}" />\n这是 Persona 的督办消息\nCheck the fictional task.`, // i18n-ignore: fixed protocol input
    source: { kind: "supervision" },
  });

const mine = (seq: number, text = "A real request") => item(seq, "user", "text", { text, client_msg_id: `c${seq}` });
const next = (seq: number) => mine(seq, "A separate real request");
const quietReceipt = (seq: number) => {
  const use = call(seq, "schedule_run_quiet", { summary: "nothing new" });
  return [use, result(seq + 1, use, '{"quiet":true,"summary":"nothing new"}')] as const;
};

const on = { background: true, main: true, pushGrading: true } as const;
const off = { background: true, main: true, pushGrading: false } as const;
/** The owner opted in to folding routine relay replies (`assistant.fold_routine_relay_replies`). */
const routine = { ...on, foldRoutineRelayReplies: true } as const;
const kinds = (lines: ReturnType<typeof chatLines>) => lines.map((l) => l.kind);
const category = (lines: ReturnType<typeof chatLines>) => {
  const first = lines[0];
  return first.kind === "supervision" ? first.foldCategory : undefined;
};

const roundOf = (items: Item[], source?: MessageSource) => {
  const results = new Map(items.filter((i) => i.kind === "tool_result" && i.tool_use_id).map((i) => [i.tool_use_id!, i]));
  return backgroundFoldCategory({ items, source, results });
};

const cardNotice = { kind: "notice", title: "Persona" };
const cardInput = (text: string, extra: Partial<Item> = {}) => item(1, "user", "text", { text, source: cardNotice, ...extra });

describe("owner card answer rounds", () => {
  const retryPreludes = [
    "The previous turn left this card unhandled. Take action in this turn. Check whether the user's choice was already carried out before proceeding, and tell the user the result.",
    "上一个回合没有处理这张卡片。请在本回合处理。先核对用户选定的操作是否已执行，再继续处理并告诉用户结果。", // i18n-ignore: transcript marker
    "前のターンでこのカードが処理されませんでした。このターンで対応してください。ユーザーが選んだ操作が実行済みか確認してから対応し、結果をユーザーに伝えてください。", // i18n-ignore: transcript marker
  ];

  it("recovers the server's historical card receipt with and without stored source context", () => {
    const metadata = `<persona-context kind="message-source">\n${JSON.stringify(cardNotice)}\n</persona-context>\n\n`;
    for (const text of [cardAnswer, partialCardAnswer, metadata + cardAnswer, ...retryPreludes.map((line) => `${line}\n\n${cardAnswer}`)]) {
      expect(roundOf([cardInput(text), answer(2)], cardNotice)).toBeUndefined();
    }
    expect(roundOf([cardInput(cardAnswer, { client_msg_id: `segment-once:relay-${"a".repeat(24)}-retry` }), answer(2)], cardNotice)).toBeUndefined();
  });

  it("requires the real receipt and rejects user text and system-only endings", () => {
    for (const text of [closedCard, expiredCard, expiredAfterUserSpoke, `> ${cardAnswer}`, `Quoted words\n\n${cardAnswer}`,
      `${cardAnswer}\nThis was pasted afterwards.`, cardAnswer.replace(" → ", ": "),
      `<persona-context kind="message-source">{"author":"user"}</persona-context>\n${cardAnswer}`]) {
      expect(roundOf([cardInput(text), answer(2)], cardNotice)).toBe("notice");
    }
    expect(roundOf([cardInput(cardAnswer, { client_msg_id: "user-message" })], cardNotice)).toBe("notice");
    const relayId = `relay-${"a".repeat(24)}`;
    const receipt = `<persona-context kind="message-source">{"kind":"notice","relay_id":"${relayId}"}</persona-context>\n${cardAnswer}`;
    expect(roundOf([cardInput(receipt, { client_msg_id: `segment-once:${relayId}` })], cardNotice)).toBeUndefined();
    expect(roundOf([cardInput(receipt, { client_msg_id: `segment-once:${relayId}-retry` })], cardNotice)).toBe("notice");
    expect(roundOf([cardInput(cardAnswer, { from: "side-chat" })], cardNotice)).toBe("notice");
    expect(roundOf([cardInput(cardAnswer)], { kind: "notice", title: "Other task" })).toBe("notice");
    expect(kinds(chatLines([mine(1, cardAnswer), answer(2)], on))).toEqual(["segment"]);
  });

  it.each([on, off])("shows the card and ongoing reply inline with push grading $pushGrading", (opts) => {
    for (const input of [cardInput(cardAnswer), cardInput("Owner replied", { source: { ...cardNotice, owner_subscribed: true } })]) {
      const working = chatLines([input, answer(2, "I have started.")], { ...opts, live: true });
      expect(working).toMatchObject([{ kind: "segment", live: true, seg: { answer: { text: "I have started." } } }]);
      const finish = call(2, "supervision_finish", { visibility: "silent" });
      const lines = chatLines([input, finish, result(3, finish, '{"visibility":"silent"}'), answer(4), supervision(5), answer(6)], opts);
      expect(lines[0]).toMatchObject({ kind: "segment", seg: { user: { source: cardNotice }, answer: { text: "The fictional checks are complete." } } });
      if (opts.pushGrading) expect(lines[1]).toMatchObject({ kind: "supervision", foldCategory: "supervision" });
    }
  });
});

describe("foldsMainChatBackground", () => {
  it("needs the main conversation and both switches on", () => {
    expect(foldsMainChatBackground({ isMain: true, foldBackground: true, pushGrading: true })).toBe(true);
    for (const s of [
      { isMain: false, foldBackground: true, pushGrading: true },
      { isMain: true, foldBackground: false, pushGrading: true },
      { isMain: true, foldBackground: true, pushGrading: false },
      { isMain: true, foldBackground: true },
      {},
    ]) expect(foldsMainChatBackground(s)).toBe(false);
  });
});

describe("hasOwnerRequestContext", () => {
  it("reads the canonical block only right after the relay envelope", () => {
    const quote = `<persona-context kind="owner-request" message_id="m-1">\nwords\n</persona-context>\n`;
    expect(hasOwnerRequestContext(relayEnvelope(quote) + "do it")).toBe(true);
    // A quote first, or one detached from the envelope by other text, is not the hub's own render.
    expect(hasOwnerRequestContext(quote + relayEnvelope("") + "do it")).toBe(false);
    // An ordinary paste of the block in plain words never qualifies.
    expect(hasOwnerRequestContext(`<persona-context kind="owner-request" message_id="m-1">\nmade up\n</persona-context>\ndo it`)).toBe(false);
    expect(hasOwnerRequestContext("just some words")).toBe(false);
    expect(hasOwnerRequestContext("")).toBe(false);
    // The attribute order is the template's own ("kind" then "message_id").
    expect(hasOwnerRequestContext(relayEnvelope(`<persona-context message_id="m-1" kind="owner-request">\nwords\n</persona-context>\n`))).toBe(false);
  });
});

describe("backgroundFoldCategory", () => {
  it.each([undefined, "", "   "])("keeps a follow-up without a real title visible in leader Focused view: %j", (title) => {
    const input = item(1, "user", "text", {
      text: "Continue the existing request.",
      injected: { kind: "followup", state: "once", ...(title === undefined ? {} : { title }), line: "Follow-up" },
      source: { kind: "followup", ...(title === undefined ? {} : { title }) },
    });
    expect(backgroundFoldCategory({ items: [input, answer(2)], source: input.source }, { leaderFocused: true })).toBeUndefined();
    expect(kinds(chatLines([input, answer(2)], { background: true, leaderTimelineMode: "focused" }))).toEqual(["segment"]);
  });

  it.each(["limit_continue", "limit_fallback", "wake"])("keeps an own-work %s follow-up visible in leader Focused view", (state) => {
    const input = item(1, "user", "text", {
      text: "Continue the existing request.",
      injected: { kind: "followup", state, title: "Existing request", line: "Continue existing work" },
      source: { kind: "followup", title: "Existing request" },
    });
    expect(backgroundFoldCategory({ items: [input, answer(2)], source: input.source }, { leaderFocused: true })).toBeUndefined();
    expect(kinds(chatLines([input, answer(2)], { background: true, leaderTimelineMode: "focused" }))).toEqual(["segment"]);
  });

  it("still folds a titled scheduled follow-up that does not continue own work", () => {
    const input = scheduled(1, "followup");
    expect(backgroundFoldCategory({ items: [input, answer(2)], source: input.source }, { leaderFocused: true })).toBe("patrol");
  });

  it.each(["patrol", "followup"] as const)("keeps an owner-subscribed %s round visible", (kind) => {
    expect(roundOf([scheduled(1, kind, "asked"), answer(2)], { kind, push: "asked" })).toBe("patrol");
    expect(roundOf([scheduled(1, kind, "asked"), answer(2)], { kind, push: "asked", owner_subscribed: true })).toBeUndefined();
    // Explicit subscription also outranks a quiet-run receipt.
    const [use, receipt] = quietReceipt(2);
    expect(roundOf([scheduled(1, kind), use, receipt, answer(4)], { kind, owner_subscribed: true })).toBeUndefined();
  });

  it("keeps an owner-quoted relay visible without relying on the legacy text marker", () => {
    expect(roundOf([relayed(1), answer(2)], { kind: "conversation" })).toBe("conversation");
    expect(roundOf([relayed(1), answer(2)], { kind: "conversation", owner_quoted: true })).toBeUndefined();
  });

  it("preserves legacy heuristics when both owner booleans are false or absent", () => {
    for (const flags of [{}, { owner_subscribed: false, owner_quoted: false }]) {
      expect(roundOf([relayed(1), answer(2)], { kind: "conversation", ...flags })).toBe("conversation");
      // Historical records still use the canonical text fallback when the field is missing or false.
      expect(roundOf([relayed(1, "Check the release.", true), answer(2)], { kind: "conversation", ...flags })).toBeUndefined();
      expect(roundOf([scheduled(1, "patrol", "asked"), answer(2)], { kind: "patrol", push: "asked", ...flags })).toBe("patrol");
      expect(roundOf([scheduled(1, "patrol"), answer(2)], { kind: "patrol", ...flags })).toBeUndefined();
      expect(roundOf([scheduled(1, "scheduled_task"), answer(2)], { kind: "scheduled_task", ...flags })).toBe("scheduled_task");
      const [use, receipt] = quietReceipt(2);
      expect(roundOf([scheduled(1, "patrol"), use, receipt, answer(4)], { kind: "patrol", ...flags })).toBe("patrol");
    }
  });

  it("folds an unpromoted supervision round, running or done", () => {
    expect(roundOf([supervision(1), answer(2)], { kind: "supervision" })).toBe("supervision");
    const lines = chatLines([supervision(1), answer(2)], on);
    expect(category(lines)).toBe("supervision");
  });

  it("folds a relay's progress news but keeps one carrying the owner's quoted request", () => {
    expect(roundOf([relayed(1), answer(2)], { kind: "conversation" })).toBe("conversation");
    expect(roundOf([relayed(1, "Check the release.", true), answer(2)], { kind: "conversation" })).toBeUndefined();
  });

  it("folds an asked patrol or follow-up and any round that ended quietly, never an unmarked one", () => {
    expect(roundOf([scheduled(1, "patrol", "asked"), answer(2)], { kind: "patrol", title: "Morning brief", push: "asked" })).toBe("patrol");
    expect(roundOf([scheduled(1, "followup", "asked"), answer(2)], { kind: "followup", title: "Morning brief", push: "asked" })).toBe("patrol");
    // No push marker: it may be the owner's subscription reminder or morning brief, so it stays visible.
    expect(roundOf([scheduled(1, "patrol"), answer(2)], { kind: "patrol", title: "Morning brief" })).toBeUndefined();
    expect(roundOf([scheduled(1, "followup"), answer(2)], { kind: "followup", title: "Morning brief" })).toBeUndefined();
    // A quiet run's own success folds it whatever its push marker.
    const [use, receipt] = quietReceipt(2);
    expect(roundOf([scheduled(1, "patrol"), use, receipt, answer(4)], { kind: "patrol", title: "Morning brief" })).toBe("patrol");
  });

  it("uses the inner tool and arguments for full background folding", () => {
    const patrol = scheduled(1, "patrol");
    const quiet = call(2, "persona_tool_call", { name: "schedule_run_quiet", arguments: { summary: "Nothing new." } });
    expect(category(chatLines([patrol, quiet, result(3, quiet, '{"quiet":true}'), answer(4)], on))).toBe("patrol");
    expect(roundOf([patrol, quiet, result(3, quiet, '{"quiet":true}', true)], patrol.source)).toBeUndefined();

    const relay = relayed(1);
    const notify = call(2, "persona_call", { name: "notify_user", arguments: { push_level: "P1" } });
    expect(category(chatLines([relay, notify, result(3, notify)], on))).toBe("conversation");
    const quoted = { ...notify, tool_input: { name: "notify_user", arguments: { push_level: "P1", owner_quote: "Check this." } } };
    expect(kinds(chatLines([relay, quoted, result(3, quoted)], on))).toEqual(["segment"]);
  });

  it.each(["notice", "conversation", "patrol", "followup", "extension"])(
    "compacts a promoted %s input unless the owner asked to see that source",
    (kind) => {
      const source = { kind, title: "Release desk" };
      const input = item(1, "user", "text", { text: "Fictional model-facing details.", source });
      const review = call(2, "task_review", { verdict: "accepted" });
      const reply = answer(4);
      const [promoted] = chatLines([input, review, result(3, review), reply], on);
      expect(promoted).toMatchObject({ kind: "segment", seg: { user: { promotedRelay: true }, answer: reply } });

      const [ownerVisible] = chatLines([{ ...input, source: { ...source, owner_subscribed: true } }, review, result(3, review), reply], on);
      expect(ownerVisible.kind === "segment" && ownerVisible.seg.user?.promotedRelay).toBeUndefined();
    },
  );

  it("folds an external scheduled task, the extension's info events, and done task notices", () => {
    expect(roundOf([scheduled(1, "scheduled_task"), answer(2)], { kind: "scheduled_task", title: "codex heartbeat" })).toBe("scheduled_task");
    expect(roundOf([extensionEvent(1, "info"), answer(2)])).toBe("extension");
    expect(roundOf([extensionEvent(1, "warning"), answer(2)])).toBeUndefined();
    expect(roundOf([extensionEvent(1, "critical"), answer(2)])).toBeUndefined();
    expect(roundOf([taskNotice(1, "done"), answer(2)])).toBe("notice");
    for (const state of ["needs", "failed", "interrupted"] as const) {
      const input = { ...taskNotice(1, state), source: cardNotice };
      expect(roundOf([input, answer(2)], cardNotice)).toBeUndefined();
      expect(kinds(chatLines([input], on))).toEqual(["segment"]);
    }
  });

  it("keeps any round with an active owner signal visible (fail-visible) and auto-collapses settled approval/plan rounds", () => {
    const ask = call(2, "ask_user", { question: "Which one?" });
    // Waiting ask_user (no receipt yet, or active tool_use_id / interaction_id) stays fail-visible.
    expect(roundOf([relayed(1), ask], { kind: "conversation" })).toBeUndefined();
    const askReceipt = result(3, ask, '{"interaction_id":"ix-open-1"}');
    expect(backgroundFoldCategory({
      items: [relayed(1), ask, askReceipt],
      source: { kind: "conversation" },
      results: new Map([[ask.tool_use_id!, askReceipt]]),
      active: { activeInteractionIds: new Set(["ix-open-1"]) },
    })).toBeUndefined();
    expect(backgroundFoldCategory({
      items: [relayed(1), ask, askReceipt],
      source: { kind: "conversation" },
      results: new Map([[ask.tool_use_id!, askReceipt]]),
      active: { activeToolUseIds: new Set([ask.tool_use_id!]) },
    })).toBeUndefined();
    // Once the ask_user card settles (receipt arrived and not in active pending sets), it auto-collapses as settled_approval.
    expect(roundOf([relayed(1), ask, result(3, ask, '{"interaction_id":"ix-done-1"}')], { kind: "conversation" })).toBe("settled_approval");

    // Open task_plan stays fail-visible; once started/dismissed (not in activePlanIds), it auto-collapses as settled_approval.
    const plan = call(2, "task_plan", { tasks: [{ title: "Deploy" }] });
    const planReceipt = result(3, plan, '{"plan_id":"plan-open-1"}');
    expect(roundOf([relayed(1), plan], { kind: "conversation" })).toBeUndefined();
    expect(backgroundFoldCategory({
      items: [relayed(1), plan, planReceipt],
      source: { kind: "conversation" },
      results: new Map([[plan.tool_use_id!, planReceipt]]),
      active: { activePlanIds: new Set(["plan-open-1"]) },
    })).toBeUndefined();
    expect(roundOf([relayed(1), plan, planReceipt], { kind: "conversation" })).toBe("settled_approval");

    // urgent_call, needs_user review, user supervision_finish, refusal, interrupt, and terminal API errors stay fail-visible.
    expect(roundOf([relayed(1), call(2, "urgent_call", { title: "Disk full" })], { kind: "conversation" })).toBeUndefined();
    const review = call(2, "task_review", { verdict: "needs_user" });
    expect(roundOf([relayed(1), review, result(3, review, '{"background":true}')], { kind: "conversation" })).toBeUndefined();
    const silentFinish = call(2, "supervision_finish", { visibility: "silent" });
    const userFinish = result(3, silentFinish, '{"visibility":"user"}');
    expect(roundOf([supervision(1), silentFinish, userFinish, answer(4)], { kind: "supervision" })).toBeUndefined();
    // The model_refusal, interruption and terminal API error notices all keep the round on the main screen.
    const refusal = item(2, "system", "notice", { text: "refused", model_refusal: { kind: "refusal", reason: "safety" } as never });
    expect(roundOf([relayed(1), refusal], { kind: "conversation" })).toBeUndefined();
    const interrupted = item(2, "system", "notice", { text: "Interrupted" }); // i18n-ignore: transcript marker
    expect(roundOf([relayed(1), interrupted], { kind: "conversation" })).toBeUndefined();
    const apiError = item(2, "system", "notice", { text: "API Error: 503 Service Unavailable" });
    expect(roundOf([relayed(1), apiError], { kind: "conversation" })).toBeUndefined();
    // A retrying banner is not terminal: the round may still fold.
    const retrying = item(2, "system", "notice", { text: "API Error: 503 Service Unavailable（正在重试）" }); // i18n-ignore: transcript
    expect(roundOf([relayed(1), retrying], { kind: "conversation" })).toBe("conversation");
  });

  it("tells an internal ask_escalate climb from one that hands a card to the owner", () => {
    const climb = call(2, "ask_escalate", { todo_id: "t1", reason: "needs a rung up" });
    expect(roundOf([relayed(1), climb, result(3, climb, '{"background":true,"message":"2 card(s) went one level up"}')], { kind: "conversation" })).toBe("conversation");
    const owner = call(2, "ask_escalate", { todo_id: "t1", reason: "only the owner can decide", why_owner: "only_owner_knows" });
    expect(roundOf([relayed(1), owner, result(3, owner, "The user is asked now: 1 card(s) went to them.")], { kind: "conversation" })).toBeUndefined();
    // With no receipt yet the escalation is treated as the owner's.
    expect(roundOf([relayed(1), owner], { kind: "conversation" })).toBeUndefined();
  });

  it("keeps a notify_user round visible unless it is an explicit P1 without the owner's words", () => {
    const plain = call(2, "notify_user", { title: "PR merged", body: "Done" });
    expect(roundOf([relayed(1), plain, result(3, plain, "{}")], { kind: "conversation" })).toBeUndefined();
    const p1 = call(2, "notify_user", { title: "Status", body: "Progress news", push_level: "P1" });
    expect(roundOf([relayed(1), p1, result(3, p1, "{}")], { kind: "conversation" })).toBe("conversation");
    const quoted = call(2, "notify_user", { title: "Staging ready", body: "It is up", push_level: "P1", owner_quote: "tell me when staging is ready" });
    expect(roundOf([relayed(1), quoted, result(3, quoted, "{}")], { kind: "conversation" })).toBeUndefined();
  });

  it("reads item.supervision_user and the client-only supervisionUser as promotions", () => {
    const wire = { ...relayed(1), supervision_user: true };
    expect(roundOf([wire, answer(2)], { kind: "conversation" })).toBeUndefined();
    const camel = { ...relayed(1), supervisionUser: true };
    expect(roundOf([camel, answer(2)], { kind: "conversation" })).toBeUndefined();
    const folded = { ...relayed(1), fold: { items: 2, tools: 1, thoughts: 0, through_seq: 4, supervision_user: true } };
    expect(roundOf([folded, answer(2)], { kind: "conversation" })).toBeUndefined();
  });
});

describe("chatLines full-caliber folding", () => {
  const cases: [string, () => Item[]][] = [
    ["supervision", () => [supervision(1), answer(2)]],
    ["conversation", () => [relayed(1), answer(2)]],
    ["patrol", () => [scheduled(1, "patrol", "asked"), answer(2)]],
    ["scheduled_task", () => [scheduled(1, "scheduled_task"), answer(2)]],
    ["extension", () => [extensionEvent(1, "info"), answer(2)]],
    ["notice", () => [taskNotice(1, "done"), answer(2)]],
  ];

  it("folds every category when pushGrading is on, and the drawer keeps one line each", () => {
    for (const [name, build] of cases) {
      const lines = chatLines([...build(), next(9)], routine);
      expect(kinds(lines), name).toEqual(["supervision", "segment"]);
      expect(category(lines), name).toBe(name === "patrol" ? "patrol" : name === "notice" ? "notice" : name);
      const feed: FeedItem[] = [{ id: "f", kind: "task", conversation: "main", at: at(1.5) }];
      const split = splitBackgroundActivity(lines, feed);
      expect(split.activity, name).toHaveLength(1);
      expect(split.activity[0].feed, name).toEqual(feed);
      expect(split.timeline.map((l) => l.kind), name).toEqual(["segment"]);
    }
  });

  it("keeps true owner flags visible through chatLines with pushGrading on or off", () => {
    const rounds: (() => Item)[] = [
      () => ({ ...scheduled(1, "patrol", "asked"), source: { kind: "patrol", title: "Morning brief", push: "asked", owner_subscribed: true } }),
      () => ({ ...scheduled(1, "followup", "asked"), source: { kind: "followup", title: "Morning brief", push: "asked", owner_subscribed: true } }),
      () => ({ ...relayed(1), source: { kind: "conversation", conversation_id: "side-1", owner_quoted: true } }),
    ];
    for (const opts of [on, off]) for (const build of rounds) {
      const lines = chatLines([build(), answer(2), next(9)], opts);
      expect(kinds(lines)).toEqual(["segment", "segment"]);
    }
  });

  it("with pushGrading off keeps the older rules: only sourced relays fold (and only when opted in), never the new categories", () => {
    // The older rules never fold a scheduled task, an extension event or a done task notice.
    for (const name of ["patrol", "scheduled_task", "extension", "notice"]) {
      const build = cases.find(([n]) => n === name)![1];
      const lines = chatLines([...build(), next(9)], { ...off, foldRoutineRelayReplies: true });
      expect(lines.some((l) => l.kind === "supervision"), `${name} stays visible`).toBe(false);
    }
    // The older rules fold a sourced supervision round already; a relay needs `foldRoutineRelayReplies` on.
    expect(kinds(chatLines([supervision(1), answer(2), next(9)], off))).toEqual(["supervision", "segment"]);
    expect(kinds(chatLines([relayed(1), answer(2), next(9)], off))).toEqual(["segment", "segment"]);
    expect(kinds(chatLines([relayed(1), answer(2), next(9)], { ...off, foldRoutineRelayReplies: true }))).toEqual(["supervision", "segment"]);
  });

  it("with main_background_folded off folds nothing", () => {
    const folded = chatLines([relayed(1), answer(2), next(9)], { background: false, main: true, pushGrading: true });
    expect(kinds(folded)).toEqual(["segment", "segment"]);
  });

  it("keeps an unmarked legacy patrol and a notify_user round on the main screen even with pushGrading on", () => {
    const legacy = chatLines([scheduled(1, "patrol"), answer(2), next(9)], on);
    expect(kinds(legacy).includes("supervision")).toBe(false);
    const notify = call(2, "notify_user", { title: "Done", body: "The release is out" });
    const notifyLines = chatLines([relayed(1), notify, result(3, notify, "{}"), answer(4), next(9)], on);
    expect(kinds(notifyLines).includes("supervision")).toBe(false);
  });

  it("aligns notify_user through chatLines: plain and quoted P1 stay, an explicit P1 without the owner's words folds", () => {
    const round = (input: Record<string, unknown>) => {
      const notify = call(2, "notify_user", input);
      return chatLines([relayed(1), notify, result(3, notify, "{}"), answer(4), next(9)], on);
    };
    // A plain notice rings the owner: the round stays on the main screen through chatLines.
    expect(kinds(round({ title: "Done", body: "The release is out" })).includes("supervision")).toBe(false);
    // An explicit P1 that still carries the owner's own quoted words rings the owner too.
    expect(kinds(round({ title: "Staging", body: "It is up", push_level: "P1", owner_quote: "tell me when staging is ready" })).includes("supervision")).toBe(false);
    // An explicit P1 without the owner's words is background news: the round folds (the branch is live, not dead).
    const lines = round({ title: "Status", body: "Progress news", push_level: "P1" });
    expect(kinds(lines)).toEqual(["supervision", "segment"]);
    expect(category(lines)).toBe("conversation");
  });

  it("never folds the round holding the reply the session needs attended (latestReplyNeedsAttention)", () => {
    // A relayed round whose answer is the latest text, with the session blocked or errored but no pending card.
    const items = [relayed(1), answer(2), next(9)];
    const folded = chatLines(items, routine);
    expect(kinds(folded)).toEqual(["supervision", "segment"]);
    const kept = chatLines(items, { ...routine, latestReplyNeedsAttention: true });
    expect(kinds(kept)).toEqual(["segment", "segment"]);
    expect(kept.some((l) => l.kind === "supervision" && l.foldCategory !== undefined)).toBe(false);
    // Without full folding the same flag still guards the older relay path.
    expect(kinds(chatLines([relayed(1), answer(2), next(9)], { ...off, foldRoutineRelayReplies: true, latestReplyNeedsAttention: true }))).toEqual(["segment", "segment"]);
  });

  it("leaves an unknown provenance kind (a meeting, a side conversation) on its own visible round", () => {
    const meeting = item(1, "user", "text", { text: "Fictional meeting notes", source: { kind: "meeting", title: "Weekly" } });
    const lines = chatLines([meeting, answer(2)], on);
    expect(lines.some((l) => l.kind === "supervision" && l.foldCategory !== undefined)).toBe(false);
  });
});

describe("quiet-activity with full-caliber rounds", () => {
  it("moves each folded round's task/routed/answered feed into background activity", () => {
    const items = [relayed(1), answer(2), scheduled(8, "scheduled_task"), answer(9), next(15)];
    const lines = chatLines(items, routine);
    const feed: FeedItem[] = [
      { id: "before", kind: "task", conversation: "main", at: at(0) },
      { id: "relay-task", kind: "task", conversation: "main", at: at(1.5) },
      { id: "relay-routed", kind: "routed", conversation: "main", at: at(1.6) },
      { id: "sched-answered", kind: "answered", conversation: "main", at: at(8.5) },
      { id: "plan", kind: "plan", conversation: "main", at: at(1.5) },
      { id: "after", kind: "task", conversation: "main", at: at(16) },
    ];
    const split = splitBackgroundActivity(lines, feed);
    expect(split.activity).toHaveLength(2);
    expect(split.activity.flatMap((entry) => entry.feed.map((f) => f.id))).toEqual(["relay-task", "relay-routed", "sched-answered"]);
    expect(split.timelineFeed.map((f) => f.id)).toEqual(["before", "plan", "after"]);
    expect(split.activity.map((entry) => entry.line.foldCategory)).toEqual(["conversation", "scheduled_task"]);
  });
});

describe("a finished relay round's substantive reply with push grading on", () => {
  const delivery = "The fictional release is out: build 42 passed every check and the notes are published.";

  it("stays on the main screen by default, compact relay input above the reply bubble", () => {
    const lines = chatLines([relayed(1), answer(2, delivery), next(9)], on);
    expect(kinds(lines)).toEqual(["segment", "segment"]);
    expect(lines[0]).toMatchObject({ kind: "segment", seg: { user: { promotedRelay: true }, answer: { text: delivery } } });
    expect(lines.some((l) => l.kind === "supervision")).toBe(false);
    // The same with tool work before the reply.
    const look = call(2, "todo_get", { id: "t-1" });
    expect(kinds(chatLines([relayed(1), look, result(3, look, "{}"), answer(4, delivery), next(9)], on))).toEqual(["segment", "segment"]);
  });

  it("folds once the owner opted in to folding routine relay replies", () => {
    const lines = chatLines([relayed(1), answer(2, delivery), next(9)], routine);
    expect(kinds(lines)).toEqual(["supervision", "segment"]);
    expect(category(lines)).toBe("conversation");
  });

  it("keeps running live tail round visible while folding settled narration, tool-only, or empty routine relay work", () => {
    // Running live tail round stays fail-visible until it finishes.
    expect(kinds(chatLines([relayed(1), answer(2, "Working on it.")], { ...on, live: true }))).toEqual(["segment"]);
    const look = call(2, "todo_get", { id: "t-1" });
    expect(category(chatLines([relayed(1), look, result(3, look, "{}"), next(9)], on))).toBe("conversation");
    const narration = item(2, "assistant", "text", { text: "Checking the task first.", narration: true });
    expect(category(chatLines([relayed(1), narration, look, result(3, look, "{}"), next(9)], on))).toBe("conversation");
    expect(category(chatLines([relayed(1), next(9)], on))).toBe("conversation");
  });

  it("collapses a settled ask_user background round through chatLines while keeping an active one visible", () => {
    const ask = call(2, "ask_user", { question: "Approve deploy?" });
    const receipt = result(3, ask, '{"interaction_id":"ix-99"}');
    const items = [supervision(1), ask, receipt, answer(4, "Deploy approved and completed."), next(9)];
    // Active interaction: stays open (fail-visible).
    const activeLines = chatLines(items, { ...on, activePending: { activeInteractionIds: new Set(["ix-99"]) } });
    expect(kinds(activeLines)).toEqual(["segment", "segment"]);
    // Settled interaction: collapses as settled_approval into the background fold summary.
    const settledLines = chatLines(items, on);
    expect(kinds(settledLines)).toEqual(["supervision", "segment"]);
    expect(category(settledLines)).toBe("settled_approval");
  });

  it("keeps a round that settled silent or graded itself background news folded", () => {
    const finish = call(2, "supervision_finish", { visibility: "silent" });
    expect(category(chatLines([relayed(1), finish, result(3, finish, '{"visibility":"silent"}'), answer(4, delivery), next(9)], on))).toBe("conversation");
    const news = call(2, "notify_user", { title: "Status", body: "Progress news", push_level: "P1" });
    expect(category(chatLines([relayed(1), news, result(3, news, "{}"), answer(4, delivery), next(9)], on))).toBe("conversation");
    // A failed P1 notice graded nothing: the reply stays readable.
    expect(kinds(chatLines([relayed(1), news, result(3, news, "boom", true), answer(4, delivery), next(9)], on))).toEqual(["segment", "segment"]);
  });

  it("changes no other category: supervision, asked patrol, scheduled task, extension info and done notices still fold", () => {
    for (const build of [
      () => [supervision(1), answer(2, delivery)],
      () => [scheduled(1, "patrol", "asked"), answer(2, delivery)],
      () => [scheduled(1, "scheduled_task"), answer(2, delivery)],
      () => [extensionEvent(1, "info"), answer(2, delivery)],
      () => [taskNotice(1, "done"), answer(2, delivery)],
    ]) expect(kinds(chatLines([...build(), next(9)], on))).toEqual(["supervision", "segment"]);
  });
});
