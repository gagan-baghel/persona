import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { assignAwaitingSteps, interactionAwaitsCall, resolveAwaitingCall, resultIsApprovalDenied } from "./approval-wait";
import prefixesRaw from "./approval-denial-prefixes.json?raw";
import type { Interaction, Item } from "./types";

const DENIAL_CATALOG = JSON.parse(prefixesRaw) as Record<"en" | "zh-Hans" | "ja", readonly string[]>;
const REAL_PREFIX_CASES: ReadonlyArray<[string, string]> = (["en", "zh-Hans", "ja"] as const).flatMap((lang) =>
  DENIAL_CATALOG[lang].map((prefix, i) => [`${lang} #${i + 1}`, prefix] as [string, string]));


const card = (over: Partial<Interaction> = {}): Interaction => ({
  id: "ix1", machine_id: "m1", session_id: "s1", kind: "permission", tool_name: "Bash",
  tool_use_id: "toolu_1", ...over,
});

describe("interactionAwaitsCall", () => {
  it("matches the runtime tool_use id in the same session and machine", () => {
    const ref = { machineId: "m1", sessionId: "s1", toolUseId: "toolu_1", hasResult: false };
    expect(interactionAwaitsCall(card(), ref)).toBe(true);
    expect(interactionAwaitsCall(card(), { ...ref, toolUseId: "toolu_other" })).toBe(false);
    expect(interactionAwaitsCall(card(), { ...ref, machineId: "m2" })).toBe(false);
    expect(interactionAwaitsCall(card(), { ...ref, sessionId: "s2" })).toBe(false);
  });

  it("ignores non-permission cards", () => {
    expect(interactionAwaitsCall(card({ kind: "question" }), { sessionId: "s1", toolUseId: "toolu_1", hasResult: false })).toBe(false);
  });

  it("compares ids only when both sides have one; an old card without id falls back to command even when the step has an id", () => {
    const ix = card({ tool_use_id: undefined, tool_input: { command: "rm /tmp/x" } });
    const ref = { sessionId: "s1", toolUseId: "toolu_step", command: "rm /tmp/x", hasResult: false };
    expect(interactionAwaitsCall(ix, ref)).toBe(true);
  });

  it("does not command-match a completed call (a finished duplicate is not this card)", () => {
    const ix = card({ tool_use_id: undefined, tool_input: { command: "rm /tmp/x" } });
    const ref = { sessionId: "s1", command: "rm /tmp/x", hasResult: true };
    expect(interactionAwaitsCall(ix, ref)).toBe(false);
  });

  it("treats a result as finished even when the id matches (result wins over card liveness)", () => {
    const ref = { sessionId: "s1", toolUseId: "toolu_1", hasResult: true };
    expect(interactionAwaitsCall(card(), ref)).toBe(false);
  });

  it("falls back to the command for older cards without a tool_use id", () => {
    const ix = card({ tool_use_id: undefined, tool_input: { command: "rm /tmp/x" } });
    expect(interactionAwaitsCall(ix, { sessionId: "s1", command: "rm /tmp/x", hasResult: false })).toBe(true);
    expect(interactionAwaitsCall(ix, { sessionId: "s1", command: "ls", hasResult: false })).toBe(false);
  });
});

describe("resolveAwaitingCall uniqueness", () => {
  const ix = card({ tool_use_id: undefined, created_at: "2026-12-09T10:00:05Z", tool_input: { command: "rm /tmp/x" } });

  it("resolves the single unfinished identical call", () => {
    const calls = [{ command: "rm /tmp/x", hasResult: false, order: 0, useTs: "2026-12-09T10:00:01Z" }];
    expect(resolveAwaitingCall(ix, calls)?.order).toBe(0);
  });

  it("ignores completed duplicates", () => {
    const calls = [
      { command: "rm /tmp/x", hasResult: true, order: 0 },
      { command: "rm /tmp/x", hasResult: false, order: 1 },
    ];
    expect(resolveAwaitingCall(ix, calls)?.order).toBe(1);
  });

  it("disambiguates two identical in-flight calls by timestamp/order", () => {
    const calls = [
      { command: "rm /tmp/x", hasResult: false, order: 0, useTs: "2026-12-09T09:59:00Z" },
      { command: "rm /tmp/x", hasResult: false, order: 1, useTs: "2026-12-09T10:00:02Z" },
    ];
    // The call closest before the card's created_at wins (order 1).
    expect(resolveAwaitingCall(ix, calls)?.order).toBe(1);
  });

  it("resolves an id card uniquely", () => {
    const idCard = card({ tool_use_id: "toolu_9" });
    const calls = [
      { toolUseId: "toolu_1", command: "x", hasResult: false },
      { toolUseId: "toolu_9", command: "y", hasResult: false },
    ];
    expect(resolveAwaitingCall(idCard, calls)?.toolUseId).toBe("toolu_9");
  });
});

describe("resultIsApprovalDenied", () => {
  const denied = (text: string, outcome?: Item["outcome"]): Item =>
    ({ id: "r", seq: 1, role: "assistant", kind: "tool_result", is_error: true, text, outcome });

  it("prefers the structured outcome status", () => {
    expect(resultIsApprovalDenied(denied("anything", { status: "denied" }))).toBe(true);
  });

  it.each(REAL_PREFIX_CASES)("matches the exact %s receipt prefix from the data catalog", (_label, prefix) => {
    expect(resultIsApprovalDenied(denied(prefix + "\nFeedback note"))).toBe(true);
  });

  it("keeps the data catalog byte-identical to the shipped server receipt prefixes", () => {
    // The web matcher must track the Go catalog exactly; the timeout default is intentionally excluded.
    const keys = ["perm_prefix_owner", "perm_prefix_dispatcher", "perm_prefix_chain", "perm_prefix_policy"] as const;
    for (const lang of ["en", "zh-Hans", "ja"] as const) {
      const url = new URL(`../../../server/internal/i18n/locales/${lang}/agent-receipts.json`, import.meta.url);
      const receipts = JSON.parse(readFileSync(url, "utf8")) as Record<string, string>;
      expect(DENIAL_CATALOG[lang]).toEqual(keys.map((k) => receipts[k]));
    }
  });

  it.each([
    ["en OS", "rm: cannot remove '/root/x': Permission denied"],
    ["zh OS", "用户权限不足，拒绝访问该文件。"],
    ["ja OS", "権限がありません: ファイルへのアクセスが拒否されました。"],
  ])("does not mislabel a localized OS permission error as Denied: %s", (_label, text) => {
    expect(resultIsApprovalDenied(denied(text))).toBe(false);
  });

  it("requires an error result and handles missing input", () => {
    expect(resultIsApprovalDenied(undefined)).toBe(false);
    expect(resultIsApprovalDenied({ id: "r", seq: 1, role: "assistant", kind: "tool_result", is_error: false, text: "The owner rejected this tool call from the Persona app." })).toBe(false);
  });
});

describe("resolveAwaitingCall tie handling", () => {
  const calls = [
    { key: "a", command: "rm x", hasResult: false, order: 0, useTs: "2026-12-09T09:59:00Z" },
    { key: "b", command: "rm x", hasResult: false, order: 1, useTs: "2026-12-09T10:00:02Z" },
  ];
  it("picks the latest call when the card has no timestamp", () => {
    const ix = card({ tool_use_id: undefined, created_at: undefined, tool_input: { command: "rm x" } });
    expect(resolveAwaitingCall(ix, calls)?.key).toBe("b");
  });
  it("picks by order when timestamps are equal", () => {
    const equal = [
      { key: "a", command: "rm x", hasResult: false, order: 0, useTs: "2026-12-09T10:00:00Z" },
      { key: "b", command: "rm x", hasResult: false, order: 1, useTs: "2026-12-09T10:00:00Z" },
    ];
    const ix = card({ tool_use_id: undefined, created_at: "2026-12-09T10:00:05Z", tool_input: { command: "rm x" } });
    expect(resolveAwaitingCall(ix, equal)?.key).toBe("b");
  });
  it("falls back to the command when the card has an id but the candidate has none", () => {
    const ix = card({ tool_use_id: "u_missing", created_at: "2026-12-09T10:00:05Z", tool_input: { command: "rm x" } });
    const c = [{ key: "k1", command: "rm x", hasResult: false }];
    expect(resolveAwaitingCall(ix, c)?.key).toBe("k1");
  });
});

describe("assignAwaitingSteps one-to-one", () => {
  const steps = [
    { key: "old", toolUseId: "u_old", command: "rm x", hasResult: false, order: 0, useTs: "2026-12-09T09:59:00Z" },
    { key: "new", toolUseId: "u_new", command: "rm x", hasResult: false, order: 1, useTs: "2026-12-09T10:00:02Z" },
  ];
  it("assigns one command-only card to exactly one step", () => {
    const ix = card({ id: "c1", tool_use_id: undefined, created_at: "2026-12-09T10:00:05Z", tool_input: { command: "rm x" } });
    const set = assignAwaitingSteps([ix], steps);
    expect([...set]).toEqual(["new"]);
  });
  it("assigns two cards to both steps one-to-one", () => {
    const cards = [
      card({ id: "c1", tool_use_id: undefined, created_at: "2026-12-09T10:00:05Z", tool_input: { command: "rm x" } }),
      card({ id: "c2", tool_use_id: undefined, created_at: "2026-12-09T10:00:06Z", tool_input: { command: "rm x" } }),
    ];
    const set = assignAwaitingSteps(cards, steps);
    expect(set.size).toBe(2);
    expect(set.has("old")).toBe(true);
    expect(set.has("new")).toBe(true);
  });
  it("gives ID cards exact ownership first", () => {
    const idCard = card({ id: "c1", tool_use_id: "u_old" });
    const commandCard = card({ id: "c2", tool_use_id: undefined, created_at: "2026-12-09T10:00:05Z", tool_input: { command: "rm x" } });
    const set = assignAwaitingSteps([commandCard, idCard], steps);
    // idCard claims old; commandCard then gets the remaining new.
    expect(set.has("old")).toBe(true);
    expect(set.has("new")).toBe(true);
  });
  it("filters by session and machine via scope", () => {
    const otherSession = card({ id: "c1", tool_use_id: undefined, session_id: "other", tool_input: { command: "rm x" } });
    expect(assignAwaitingSteps([otherSession], steps, { sid: "s1", mid: "m1" }).size).toBe(0);
    const wrongMachine = card({ id: "c2", machine_id: "m2", tool_use_id: undefined, tool_input: { command: "rm x" } });
    expect(assignAwaitingSteps([wrongMachine], steps, { sid: "s1", mid: "m1" }).size).toBe(0);
    const match = card({ id: "c3", tool_use_id: undefined, tool_input: { command: "rm x" } });
    expect(assignAwaitingSteps([match], steps, { sid: "s1", mid: "m1" }).size).toBe(1);
  });
  it("pins a command-only card to its chosen call once it finishes instead of transferring to a sibling", () => {
    const ix = card({ id: "c1", tool_use_id: undefined, created_at: "2026-12-09T10:00:05Z", tool_input: { command: "rm x" } });
    const live = [
      { key: "old", command: "rm x", hasResult: false, order: 0, useTs: "2026-12-09T09:59:00Z" },
      { key: "new", command: "rm x", hasResult: false, order: 1, useTs: "2026-12-09T10:00:02Z" },
    ];
    // While both are in flight the newer one is the card's call.
    expect([...assignAwaitingSteps([ix], live)]).toEqual(["new"]);
    // The chosen call finishes: it stays pinned to "new" (now finished), so the older identical sibling must not light up.
    const afterFinish = [live[0]!, { ...live[1]!, hasResult: true }];
    expect(assignAwaitingSteps([ix], afterFinish)).toEqual(new Set());
  });
  it("still shows the remaining live sibling for a second card after the first card is pinned to a finished call", () => {
    const cards = [
      card({ id: "c1", tool_use_id: undefined, created_at: "2026-12-09T10:00:05Z", tool_input: { command: "rm x" } }),
      card({ id: "c2", tool_use_id: undefined, created_at: "2026-12-09T10:00:06Z", tool_input: { command: "rm x" } }),
    ];
    const calls = [
      { key: "old", command: "rm x", hasResult: false, order: 0, useTs: "2026-12-09T09:59:00Z" },
      { key: "new", command: "rm x", hasResult: true, order: 1, useTs: "2026-12-09T10:00:02Z" },
    ];
    // c1 pins to the finished "new" (no waiting); c2 then claims the live "old".
    expect([...assignAwaitingSteps(cards, calls)]).toEqual(["old"]);
  });
});
