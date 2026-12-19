import { describe, expect, it, vi } from "vitest";
import example from "../../../schema/extension/examples/ActionResult.conversation.json";
import { ExtensionConversation, pageOutcome, readConversation } from "./extension-conversation";
import { actUI, renderUI, uiContext } from "./extension-ui";

const intent = readConversation(example)!;
const origin = { manager: "first", extension: "example", ui: "lists" };

describe("extension conversation requests", () => {
  it("opts in on page renders and actions only when a panel is available", async () => {
    expect(uiContext()).not.toHaveProperty("conversation_presentations");
    const requests: unknown[] = [];
    vi.stubGlobal("fetch", async (_url: string, init: RequestInit) => {
      const body = JSON.parse(String(init.body));
      requests.push(body.context.conversation_presentations);
      return Response.json(body.action ? example : { view: { sections: [] } });
    });
    try {
      const context = { conversationPanel: true };
      await renderUI("example", "lists", context);
      const result = await actUI("example", "lists", "discuss", { context });
      expect(requests).toEqual([["panel"], ["panel"]]);
      expect(pageOutcome(result)).toMatchObject({ conversation: example.conversation, reload: false });
    } finally { vi.unstubAllGlobals(); }
  });

  it("accepts an intent with no selection or prompt and rejects unknown fields and malformed references", () => {
    const minimal = { scope: "document", object_ref: "obj_abcd" };
    expect(readConversation({ conversation: minimal })).toEqual(minimal);
    for (const extra of [{ scope: "" }, { object_ref: "abcd" }, { context_ref: "abc" }, { prompt_id: 2 },
      { presentation: "future" }, { session_id: "chosen" }, { send_now: true }]) {
      expect(readConversation({ conversation: { ...minimal, ...extra } })).toBeUndefined();
    }
  });

  it("never combines a conversation with another navigation effect", () => {
    for (const effect of [{ open_url: "https://example.com" }, { push: { ui: "next" } }, { pop: true }]) {
      const result = pageOutcome({ conversation: intent, ...effect });
      expect(result.reload).toBe(false);
      expect([result.conversation, result.url, result.push, result.pop].filter(Boolean)).toEqual([]);
    }
  });
});

describe("page-owned conversation", () => {
  it("keeps local text for the same object only and never carries over a binding", async () => {
    const page = new ExtensionConversation(origin, intent);
    page.setDraft("not sent");
    await page.resolve(async () => ({ status: "active", mid: "host", sid: "root" }));
    const next = new ExtensionConversation(origin, { ...intent, context_ref: undefined }, page);
    expect(next.getSnapshot()).toEqual({ draft: "not sent", binding: { status: "unsupported" } });
    for (const change of [{ manager: "second" }, { extension: "other" }]) {
      expect(new ExtensionConversation({ ...origin, ...change }, intent, page).getSnapshot().draft).toBe("");
    }
    const other = readConversation({ conversation: { ...intent, object_ref: "obj_1234" } })!;
    expect(new ExtensionConversation(origin, other, page).getSnapshot().draft).toBe("");
  });

  it("uses only the latest host resolution, preserving unsent text through lifecycle changes", async () => {
    const page = new ExtensionConversation(origin, intent);
    const stale = page.resolve(async () => ({ status: "active", mid: "old", sid: "old" }));
    page.setDraft("keep");
    await page.resolve(async () => ({ status: "archived", mid: "host", sid: "root" }));
    await stale;
    expect(page.getSnapshot().binding).toEqual({ status: "archived", mid: "host", sid: "root" });
    for (const status of ["invalidated", "unbound", "unsupported"] as const) {
      await page.resolve(async () => ({ status }));
      expect(page.getSnapshot()).toEqual({ draft: "keep", binding: { status } });
    }
  });
});
