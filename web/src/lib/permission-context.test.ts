import { describe, expect, it } from "vitest";
import { permissionContext, permissionExcerpt, stripPermissionProtocol } from "./permission-context";
import type { Interaction, Item } from "./types";

function item(partial: Partial<Item> & Pick<Item, "id" | "role" | "kind">): Item {
  return { seq: 0, ...partial } as Item;
}

const permission = (over: Partial<Interaction> = {}): Interaction => ({
  id: "ix_1", machine_id: "m", session_id: "s", kind: "permission", tool_name: "Bash",
  tool_use_id: "call_1", created_at: "2026-12-10T03:00:00Z", ...over,
});

describe("permissionContext", () => {
  it("drops a truncated protocol tag while preserving preceding text", () => {
    expect(stripPermissionProtocol("Please help <persona-")).toBe("Please help");
    expect(stripPermissionProtocol("<persona-approval-res")).toBe("");
  });

  it("skips approval callbacks and cleans mixed user and assistant text", () => {
    const items: Item[] = [
      item({ id: "u1", role: "user", kind: "text", text: '<persona-context kind="context">private</persona-context>\nFind the report' }),
      item({ id: "u2", role: "user", kind: "text", text: '<persona-approval-result>{"status":"approved"}</persona-approval-result>' }),
      item({ id: "u3", role: "user", kind: "text", text: '<persona-approval-result>{"status":"approved"}</persona-approval-result>' }),
      item({ id: "a1", role: "assistant", kind: "text", text: '<persona-other>private</persona-other>Read the report' }),
      item({ id: "a2", role: "assistant", kind: "text", text: '<persona-approval-result>{"status":' }),
      item({ id: "t1", role: "assistant", kind: "tool_use", tool_use_id: "call_1" }),
    ];
    expect(permissionContext(permission(), items)).toEqual({
      request: { id: "u1", text: "Find the report" },
      rationale: { id: "a1", text: "Read the report" }, sourceItemId: "a1",
    });
  });

  it("returns no context for consecutive internal and truncated messages", () => {
    const items: Item[] = [
      item({ id: "u1", role: "user", kind: "text", text: '<persona-approval-result>{}</persona-approval-result>' }),
      item({ id: "u2", role: "user", kind: "text", text: '<persona-approval-result>{"status":' }),
      item({ id: "t1", role: "assistant", kind: "tool_use", tool_use_id: "call_1" }),
    ];
    expect(permissionContext(permission(), items)).toEqual({});
  });
  it("returns the assistant explanation right before the call and the owner request", () => {
    const items: Item[] = [
      item({ id: "u1", role: "user", kind: "text", text: "帮我查一下重启明细", ts: "2026-12-10T02:58:00Z" }),
      item({ id: "a1", role: "assistant", kind: "text", text: "先定位重启明细表并读记录。", ts: "2026-12-10T02:59:00Z" }),
      item({ id: "t1", role: "assistant", kind: "tool_use", tool_use_id: "call_1", tool_name: "Bash", tool_input: { command: "ol routes" }, ts: "2026-12-10T03:00:00Z" }),
    ];
    const ctx = permissionContext(permission(), items);
    expect(ctx.rationale?.id).toBe("a1");
    expect(ctx.rationale?.text).toBe("先定位重启明细表并读记录。");
    expect(ctx.request?.id).toBe("u1");
    expect(ctx.sourceItemId).toBe("a1");
  });

  it("skips tool-result user items when finding the request", () => {
    const items: Item[] = [
      item({ id: "u1", role: "user", kind: "text", text: "继续", ts: "2026-12-10T02:57:00Z" }),
      item({ id: "tr1", role: "user", kind: "tool_result", tool_use_id: "call_0", text: "result", ts: "2026-12-10T02:58:00Z" }),
      item({ id: "a1", role: "assistant", kind: "text", text: "下一步读路由。", ts: "2026-12-10T02:59:00Z" }),
      item({ id: "t1", role: "assistant", kind: "tool_use", tool_use_id: "call_1", ts: "2026-12-10T03:00:00Z" }),
    ];
    const ctx = permissionContext(permission(), items);
    expect(ctx.request?.id).toBe("u1");
  });

  it("ignores withdrawn assistant messages", () => {
    const items: Item[] = [
      item({ id: "a1", role: "assistant", kind: "text", text: "撤回的话", withdrawn: true }),
      item({ id: "t1", role: "assistant", kind: "tool_use", tool_use_id: "call_1" }),
    ];
    expect(permissionContext(permission(), items).rationale).toBeUndefined();
  });

  it("matches an id-less card by normalized command and picks the latest before the card", () => {
    const ix = permission({ tool_use_id: undefined, tool_input: { command: "ol routes" } });
    const items: Item[] = [
      item({ id: "a0", role: "assistant", kind: "text", text: "早先一次", ts: "2026-12-10T01:00:00Z" }),
      item({ id: "t0", role: "assistant", kind: "tool_use", tool_use_id: "call_old", tool_input: { command: "ol routes" }, ts: "2026-12-10T01:01:00Z" }),
      item({ id: "a1", role: "assistant", kind: "text", text: "最近一次的理由", ts: "2026-12-10T02:59:00Z" }),
      item({ id: "t1", role: "assistant", kind: "tool_use", tool_use_id: "call_new", tool_input: { command: "ol routes" }, ts: "2026-12-10T03:00:00Z" }),
    ];
    const ctx = permissionContext(ix, items);
    expect(ctx.rationale?.id).toBe("a1");
  });

  it("does not return context for non-permission cards or empty transcripts", () => {
    expect(permissionContext({ ...permission(), kind: "question" }, [])).toEqual({});
    expect(permissionContext(permission(), [])).toEqual({});
  });

  it.each([
    { tool_use_id: "call_missing", tool_input: { command: "echo example" } },
    { tool_use_id: undefined, tool_input: { command: "echo other" } },
    { machine_id: "server" },
    { session_id: "" },
    { mirror_of: "original" },
    { tool_use_id: undefined, can_clarify: true },
    { tool_use_id: undefined, tool_name: "persona_settings" },
  ])("ignores transcript text for a card without a matching local source (%j)", (fields) => {
    const items: Item[] = [
      item({ id: "u1", role: "user", kind: "text", text: "Check the sample report", ts: "2026-12-10T02:59:50Z" }),
      item({ id: "a1", role: "assistant", kind: "text", text: "The report is ready.", ts: "2026-12-10T02:59:55Z" }),
      item({ id: "t1", role: "assistant", kind: "tool_use", tool_use_id: "call_1", tool_input: { command: "echo example" }, ts: "2026-12-10T02:59:59Z" }),
    ];
    expect(permissionContext(permission(fields), items)).toEqual({});
  });

  it("does not match an id-less command to a later invocation of the same command", () => {
    const ix = permission({ tool_use_id: undefined, tool_input: { command: "echo example" } });
    const items: Item[] = [
      item({ id: "a1", role: "assistant", kind: "text", text: "A later explanation", ts: "2026-12-10T03:00:01Z" }),
      item({ id: "t1", role: "assistant", kind: "tool_use", tool_input: { command: "echo example" }, ts: "2026-12-10T03:00:02Z" }),
    ];
    expect(permissionContext(ix, items)).toEqual({});
  });

  it("does not match an id-less command across a newer request", () => {
    const ix = permission({ tool_use_id: undefined, tool_input: { command: "echo example" } });
    const items: Item[] = [
      item({ id: "a1", role: "assistant", kind: "text", text: "The earlier explanation", ts: "2026-12-10T02:59:30Z" }),
      item({ id: "t1", role: "assistant", kind: "tool_use", tool_input: { command: "echo example" }, ts: "2026-12-10T02:59:40Z" }),
      item({ id: "u2", role: "user", kind: "text", text: "Now save the sample", ts: "2026-12-10T02:59:50Z" }),
    ];
    expect(permissionContext(ix, items)).toEqual({});
  });

  it("uses the latest turn's recent text for a legacy card with no call ID or command", () => {
    const ix = permission({ tool_use_id: undefined, tool_name: "Write" });
    const items: Item[] = [
      item({ id: "old", role: "assistant", kind: "text", text: "The old report is ready.", ts: "2026-12-10T02:59:30Z" }),
      item({ id: "u1", role: "user", kind: "text", text: "Save the sample", ts: "2026-12-10T02:59:50Z" }),
      item({ id: "a1", role: "assistant", kind: "text", text: "I will save a copy.", ts: "2026-12-10T02:59:55Z" }),
    ];
    expect(permissionContext(ix, items)).toEqual({
      request: { id: "u1", text: "Save the sample" }, rationale: { id: "a1", text: "I will save a copy." }, sourceItemId: "a1",
    });
    expect(permissionContext(ix, items.slice(0, 2))).toEqual({
      request: { id: "u1", text: "Save the sample" }, sourceItemId: "u1",
    });
  });

  it.each(["2026-12-10T01:00:00Z", "2026-12-10T03:00:00Z", "2026-12-10T04:00:00Z", undefined])(
    "ignores stale, simultaneous, future, or undated text for a legacy card (%s)", (ts) => {
      const ix = permission({ tool_use_id: undefined, tool_name: "Write" });
      const items: Item[] = [
        item({ id: "u1", role: "user", kind: "text", text: "Save the sample", ts }),
        item({ id: "a1", role: "assistant", kind: "text", text: "I will save a copy.", ts }),
      ];
      expect(permissionContext(ix, items)).toEqual({});
    },
  );

  it("does not pair an anchored call with a reply from before its own request", () => {
    const items: Item[] = [
      item({ id: "old", role: "assistant", kind: "text", text: "The old report is ready." }),
      item({ id: "u1", role: "user", kind: "text", text: "Save the sample" }),
      item({ id: "t1", role: "assistant", kind: "tool_use", tool_use_id: "call_1" }),
    ];
    expect(permissionContext(permission(), items)).toEqual({
      request: { id: "u1", text: "Save the sample" }, sourceItemId: "u1",
    });
  });

  it("bounds long messages to an excerpt instead of carrying the whole text", () => {
    const long = "理由".repeat(300);
    const items: Item[] = [
      item({ id: "a1", role: "assistant", kind: "text", text: long }),
      item({ id: "t1", role: "assistant", kind: "tool_use", tool_use_id: "call_1" }),
    ];
    const ctx = permissionContext(permission(), items);
    expect(ctx.rationale?.text.length).toBeLessThanOrEqual(240);
    expect(ctx.rationale?.text.endsWith("…")).toBe(true);
  });

  it("does not use a newer text as fallback when the card predates it", () => {
    const ix = permission({ tool_use_id: "call_missing", created_at: "2026-12-10T03:00:00Z" });
    const items: Item[] = [
      item({ id: "a1", role: "assistant", kind: "text", text: "卡之后才说的话", ts: "2026-12-10T04:00:00Z" }),
    ];
    expect(permissionContext(ix, items).rationale).toBeUndefined();
  });
});

describe("permissionExcerpt", () => {
  it("flattens whitespace and markdown emphasis and truncates", () => {
    expect(permissionExcerpt("**加粗**  多行\n文本", 100)).toBe("加粗 多行 文本");
    expect(permissionExcerpt("a".repeat(300), 240)).toHaveLength(240);
  });
});
