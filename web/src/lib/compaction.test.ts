import { describe, expect, it } from "vitest";
import { currentLanguage, initI18n } from "../i18n";
import {
  archivedMainTitle, COMMAND_TEXT, COMPACTED_TEXT, compactBody, compactionLabel, compactionNoteText, compactionView, compactPath, CONTINUED_TEXT, DONE_RECENT_MS, FAILED_RECENT_MS, foldCompactions,
  isCompaction, newMainBody, NEW_MAIN_PATH,
} from "./compaction";
import { formatTokens } from "./tokens";
import { chatLines } from "./turns";
import type { Compaction, Item } from "./types";

const u = (seq: number, text: string): Item => ({ id: `u${seq}#0`, seq, role: "user", kind: "text", text });
const a = (seq: number, text: string): Item => ({ id: `a${seq}#0`, seq, role: "assistant", kind: "text", text });
const tool = (seq: number, id: string): Item => ({ id: `t${seq}#0`, seq, role: "assistant", kind: "tool_use", tool_use_id: id, tool_name: "Bash", tool_input: { command: "ls" } });
const res = (seq: number, id: string): Item => ({ id: `r${seq}#0`, seq, role: "user", kind: "tool_result", tool_use_id: id, text: "ok" });
const notice = (seq: number, text: string, extra: Partial<Item> = {}): Item => ({ id: `n${seq}#0`, seq, role: "system", kind: "notice", text, ...extra });
const boundary = (seq: number, compact: Item["compact"] = {}) => notice(seq, "上下文已压缩", { compact });

describe("the requests", () => {
  it("compacts the conversation, with its machine when known", () => {
    expect(compactPath("s/1")).toBe("/assistant/conversations/s%2F1/compact");
    expect(compactBody()).toEqual({});
    expect(compactBody("m1")).toEqual({ machine_id: "m1" });
  });

  it("starts a new main conversation carrying the summary or nothing, expecting the current one", () => {
    expect(NEW_MAIN_PATH).toBe("/assistant/main/new");
    expect(newMainBody(true, "old")).toEqual({ carry: "summary", expect: "old" });
    expect(newMainBody(false, "old")).toEqual({ carry: "none", expect: "old" });
  });

  it("names the archived conversation by the day", () => {
    expect(archivedMainTitle(new Date(2026, 10, 4, 9))).toBe("旧主对话 · 至 11月4日");
  });
});

describe("compactionView", () => {
  const now = Date.parse("2026-11-04T10:00:00Z");
  const at = (ms: number) => new Date(now - ms).toISOString();
  const c = (state: Compaction["state"], finishedAgo?: number, error?: string): Compaction => ({
    state,
    started_at: at((finishedAgo ?? 0) + 30_000),
    finished_at: finishedAgo === undefined ? undefined : at(finishedAgo),
    error,
  });

  it("shows a running one, and nothing without one", () => {
    expect(compactionView(undefined, undefined, now)).toBeNull();
    expect(compactionView(c("running"), undefined, now)).toEqual({ kind: "running" });
  });

  it("says done when it saw it finish or it just finished, not for an old one", () => {
    expect(compactionView(c("done", 2 * DONE_RECENT_MS), "running", now)?.kind).toBe("done");
    expect(compactionView(c("done", 5_000), undefined, now)?.kind).toBe("done");
    expect(compactionView(c("done", 2 * DONE_RECENT_MS), undefined, now)).toBeNull();
    expect(compactionView(c("done", 2 * DONE_RECENT_MS), "done", now)).toBeNull();
  });

  it("keeps a recent failure until it is dismissed", () => {
    const f = c("failed", FAILED_RECENT_MS / 2, "上下文太短");
    const v = compactionView(f, undefined, now);
    expect(v).toMatchObject({ kind: "failed", error: "上下文太短" });
    expect(compactionView(f, undefined, now, v && v.kind === "failed" ? v.key : undefined)).toBeNull();
    expect(compactionView(c("failed", 2 * FAILED_RECENT_MS, "x"), undefined, now)).toBeNull();
    expect(compactionView(c("failed", 2 * FAILED_RECENT_MS, "x"), "running", now)?.kind).toBe("failed");
    expect(compactionView(c("failed", 0, ""), "running", now)).toMatchObject({ error: "未知错误" });
  });
});

describe("the divider", () => {
  it("labels what is known", () => {
    expect(compactionLabel({ trigger: "manual", pre_tokens: 181_000 })).toBe("以上内容已压缩 · 手动 · 压缩前 181K token");
    expect(compactionLabel({ trigger: "auto", pre_tokens: 150_000 })).toBe("以上内容已压缩 · 自动 · 压缩前 150K token");
    expect(compactionLabel({ trigger: "idle" })).toBe("以上内容已压缩 · 空闲时");
    expect(compactionLabel({ trigger: "weird" })).toBe("以上内容已压缩");
    expect(compactionLabel(undefined)).toBe("以上内容已压缩");
    expect(formatTokens(8500)).toBe("8.5K");
  });

  it("folds the command, the boundary and the summary into one", () => {
    const items = [u(1, "hi"), a(2, "ok"), notice(3, "压缩上下文"), boundary(4, { trigger: "manual", pre_tokens: 181_000 }), notice(5, "已从压缩的上下文继续"), u(6, "next")];
    const out = foldCompactions(items);
    expect(out.map((i) => i.id)).toEqual(["u1#0", "a2#0", "n4#0", "u6#0"]);
    expect(out[2].compact).toEqual({ trigger: "manual", pre_tokens: 181_000, notes: ["压缩上下文", "上下文已压缩", "已从压缩的上下文继续"] });
  });

  it("marks an idle compaction, stands a lone summary in for its boundary, leaves a pending command alone", () => {
    const idle = foldCompactions([a(1, "ok"), notice(2, "上下文已压缩"), notice(3, "已从压缩的上下文继续"), notice(4, "Compacted while idle, before the cache expired")]);
    expect(idle).toHaveLength(2);
    expect(idle[1].compact?.trigger).toBe("idle");
    const alone = foldCompactions([notice(1, "已从压缩的上下文继续"), u(2, "go")]);
    expect(isCompaction(alone[0])).toBe(true);
    const pending = [u(1, "hi"), notice(2, "压缩上下文")];
    expect(foldCompactions(pending)).toBe(pending);
    // a command not followed by its boundary stays a notice
    const later = foldCompactions([notice(1, "压缩上下文"), u(2, "x"), boundary(3)]);
    expect(later.map((i) => i.id)).toEqual(["n1#0", "u2#0", "n3#0"]);
    expect(later[0].compact).toBeUndefined();
  });

  it("is a line of its own after the exchange", () => {
    const ls = chatLines([u(1, "hi"), tool(2, "x"), res(3, "x"), a(4, "done"), notice(5, "压缩上下文"), boundary(6, { trigger: "manual" }), notice(7, "已从压缩的上下文继续"), u(8, "next"), a(9, "ok")]);
    expect(ls.map((l) => l.kind)).toEqual(["segment", "compact", "segment"]);
    expect(ls[0].kind === "segment" && ls[0].seg.answer?.text).toBe("done");
    expect(ls[1].kind === "compact" && ls[1].item.id).toBe("n6#0");
  });

  it("keeps a pending /compact after the finished answer and before the live placeholder", () => {
    const reply = a(4, "Done.");
    const exchange = [u(1, "Check this"), tool(2, "x"), res(3, "x"), reply];
    const command = notice(5, COMMAND_TEXT);
    const [finished] = chatLines(exchange);
    const lines = chatLines([...exchange, command], { live: true });
    expect(lines).toEqual([
      finished,
      { kind: "notice", id: command.id, item: command },
      expect.objectContaining({ kind: "segment", id: "live", live: true, seg: expect.objectContaining({ steps: [] }) }),
    ]);
    expect(chatLines([...exchange, command])).toEqual(lines.slice(0, 2));
    expect(chatLines([...exchange, command, boundary(6, { trigger: "manual" })])).toEqual([
      finished,
      expect.objectContaining({ kind: "compact", id: "n6#0" }),
    ]);
  });

  it("keeps a pending /compact and its live placeholder outside a finished supervision round", () => {
    const input = { ...u(1, "Check the status"), injected: { kind: "system", state: "supervise", line: "Check the status" } } satisfies Item;
    const command = notice(2, COMMAND_TEXT);
    const lines = chatLines([input, command], { background: true, live: true });
    expect(lines).toEqual([
      expect.objectContaining({ kind: "supervision", live: false }),
      { kind: "notice", id: command.id, item: command },
      expect.objectContaining({ kind: "segment", id: "live", live: true }),
    ]);
  });

  it("takes in the command claude -p writes after the boundary (#1865)", () => {
    // The order a /compact sent to an idle claude -p left in a real transcript: boundary, summary, command, note.
    const ls = chatLines([u(1, "hi"), a(2, "done"), boundary(3, { trigger: "manual", pre_tokens: 89119 }), notice(4, "已从压缩的上下文继续"),
      notice(5, "压缩上下文"), notice(6, "Compacted")]);
    expect(ls.map((l) => l.kind)).toEqual(["segment", "compact"]);
    expect(ls[1].kind === "compact" && ls[1].item.compact?.notes).toEqual(["上下文已压缩", "已从压缩的上下文继续", "压缩上下文", "Compacted"]);
    expect(ls[1].kind === "compact" && compactionLabel(ls[1].item.compact)).toBe("以上内容已压缩 · 手动 · 压缩前 89.1K token");
  });

  it("stays a step of the work when compacted in the middle of it", () => {
    const ls = chatLines([u(1, "do"), tool(2, "x"), res(3, "x"), boundary(4, { trigger: "auto" }), notice(5, "已从压缩的上下文继续"), tool(6, "y"), res(7, "y"), a(8, "done")]);
    expect(ls.map((l) => l.kind)).toEqual(["segment"]);
    const seg = ls[0].kind === "segment" ? ls[0].seg : undefined;
    expect(seg?.steps.filter((s) => s.kind === "notice").map((s) => s.id)).toEqual(["n4#0"]);
    expect(seg?.answer?.text).toBe("done");
  });

  it("keeps bare mid-turn auto-compaction (without command notice or manual/idle trigger) inside the exchange", () => {
    const ls = chatLines([u(1, "do"), tool(2, "x"), res(3, "x"), notice(4, COMPACTED_TEXT), tool(5, "y"), res(6, "y"), a(7, "done")]);
    expect(ls.map((l) => l.kind)).toEqual(["segment"]);
    const seg = ls[0].kind === "segment" ? ls[0].seg : undefined;
    expect(seg?.steps.filter((s) => s.kind === "notice").map((s) => s.id)).toEqual(["n4#0"]);
    expect(seg?.answer?.text).toBe("done");
  });

  it("closes the prior turn on standalone /compact even when post-checkpoint continuation follows", () => {
    const t1 = "2026-12-13T07:00:00Z";
    const t2 = "2026-12-13T07:00:10Z";
    const t3 = "2026-12-13T07:08:00Z";
    const t4 = "2026-12-13T07:08:05Z";
    const usage1 = [{ model: "gemini-4-neon-high", in: 4000, out: 150, cache_read: 200000 }];
    const usage2 = [{ model: "gemini-4-neon-high", in: 1200, out: 20, cache_read: 15000 }];
    const ls = chatLines([
      { ...u(1, "summarize the plan"), ts: t1 },
      { ...tool(2, "t1"), ts: t1 },
      { ...res(3, "t1"), ts: t1 },
      { ...a(4, "Here is the real answer."), ts: t2, usage: usage1 },
      { ...notice(5, COMMAND_TEXT), ts: t3 },
      { ...boundary(6, { pre_tokens: 482775 }), ts: t3 },
      { id: "k7#0", seq: 7, role: "assistant", kind: "thinking", text: "Checking checkpoint", ts: t4 },
      { ...tool(8, "t2"), ts: t4 },
      { ...res(9, "t2"), ts: t4 },
      { ...a(10, "Context compaction completed."), ts: t4, usage: usage2 },
    ]);
    expect(ls.map((l) => l.kind)).toEqual(["segment", "compact", "segment"]);
    const first = ls[0].kind === "segment" ? ls[0].seg : undefined;
    const second = ls[2].kind === "segment" ? ls[2].seg : undefined;
    expect(first?.answer?.text).toBe("Here is the real answer.");
    expect(first?.replies).toBe(0);
    expect(first?.tools).toBe(1);
    expect(first?.end).toBe(t2);
    expect(first?.usage?.entries).toEqual(usage1);
    expect(ls[1].kind === "compact" && ls[1].item.id).toBe("n6#0");
    expect(second?.user).toBeUndefined();
    expect(second?.answer?.text).toBe("Context compaction completed.");
    expect(second?.tools).toBe(1);
    expect(second?.usage?.entries).toEqual(usage2);
  });

  it("closes the prior turn on manual or idle triggered compaction when continuation follows", () => {
    for (const trigger of ["manual", "idle"] as const) {
      const ls = chatLines([
        u(1, "question"),
        a(2, "Real reply."),
        boundary(3, { trigger, pre_tokens: 180000 }),
        a(4, "Compaction completed."),
      ]);
      expect(ls.map((l) => l.kind)).toEqual(["segment", "compact", "segment"]);
      expect(ls[0].kind === "segment" && ls[0].seg.answer?.text).toBe("Real reply.");
      expect(ls[2].kind === "segment" && ls[2].seg.answer?.text).toBe("Compaction completed.");
    }
  });

  it("opens the chat when the page starts with it", () => {
    const ls = chatLines([notice(1, "已从压缩的上下文继续"), u(2, "go"), a(3, "ok")]);
    expect(ls.map((l) => l.kind)).toEqual(["compact", "segment"]);
  });

  it("localizes rendered compaction notes while preserving historical Chinese parsing", async () => {
    const prev = currentLanguage();
    try {
      await initI18n("en");
      const ls = chatLines([u(1, "hi"), a(2, "done"), boundary(3, { trigger: "manual", pre_tokens: 89119 }), notice(4, CONTINUED_TEXT), notice(5, COMMAND_TEXT)]);
      expect(ls.map((l) => l.kind)).toEqual(["segment", "compact"]);
      expect(compactionNoteText(COMPACTED_TEXT)).toBe("Context compacted");
      expect(compactionNoteText(CONTINUED_TEXT)).toBe("Continued from compacted context");
      expect(compactionNoteText(COMMAND_TEXT)).toBe("Compact context");
      expect(compactionNoteText("Compacted")).toBe("Compacted");
    } finally {
      await initI18n(prev);
    }
  });
});
