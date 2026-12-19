// Just me while a meeting records in this browser (docs/web/web.md "Meetings", Just me): the question goes to the hub
// with its id and text, where it went is kept, a failure is asked again under a new id, another meeting starts the list
// again; and the answer is the assistant's texts after the message, up to the next user text, as the phone reads it.
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Item } from "../../../lib/types";

const item = (seq: number, role: Item["role"], text: string, extra: Partial<Item> = {}): Item => ({ id: `i${seq}`, seq, role, kind: "text", text, ...extra });

beforeEach(() => vi.resetModules());

describe("Just me", () => {
  it("sends the question and keeps where it went", async () => {
    const j = await import("./just-me");
    const post = vi.fn(async () => ({ conversation: { machine_id: "m1", session_id: "s1" }, client_msg_id: "just-me-q1" }));
    j.setJustMeDeps({ post, uuid: () => "q1" });
    await j.askJustMe("rec-1", "  Did we agree on the date?  ");
    expect(post).toHaveBeenCalledWith("rec-1", { id: "q1", text: "Did we agree on the date?" });
    expect(j.justMeAsks()).toEqual([{ id: "q1", text: "Did we agree on the date?", state: "sent", conversation: { machine_id: "m1", session_id: "s1" }, clientMsgId: "just-me-q1" }]);
    await j.askJustMe("rec-1", "   ");
    expect(post).toHaveBeenCalledTimes(1);
  });

  it("asks a failed question again under a new id", async () => {
    const j = await import("./just-me");
    let n = 0;
    const post = vi.fn(async () => ({ conversation: { machine_id: "m1", session_id: "s1" } }));
    post.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    j.setJustMeDeps({ post, uuid: () => `q${++n}` });
    await j.askJustMe("rec-1", "Who owns the release?");
    expect(j.justMeAsks()[0].state).toBe("failed");
    await j.retryJustMe("q1");
    expect(j.justMeAsks()).toMatchObject([{ id: "q2", state: "sent", clientMsgId: "just-me-q2" }]);
    expect(post.mock.calls.map((c) => (c as unknown[])[1])).toEqual([{ id: "q1", text: "Who owns the release?" }, { id: "q2", text: "Who owns the release?" }]);
  });

  it("starts again for another meeting", async () => {
    const j = await import("./just-me");
    let n = 0;
    j.setJustMeDeps({ post: async () => ({}), uuid: () => `q${++n}` });
    await j.askJustMe("rec-1", "one");
    await j.askJustMe("rec-2", "two");
    expect(j.justMeAsks().map((a) => a.text)).toEqual(["two"]);
    expect(j.justMeRecording()).toBe("rec-2");
  });

  it("keeps the answer shown once the main chat's newest turns move past its question", async () => {
    const { keptAnswer } = await import("./LiveAsk");
    expect(keptAnswer({ text: "Bo owns it." }, null)).toEqual({ text: "Bo owns it." });
    expect(keptAnswer({ text: "Bo owns it." }, { text: null })).toEqual({ text: "Bo owns it." });
    expect(keptAnswer({ text: "Bo" }, { text: "Bo owns it." })).toEqual({ text: "Bo owns it." });
    expect(keptAnswer(null, { text: null })).toEqual({ text: null });
    expect(keptAnswer(null, null)).toBeNull();
  });

  it("reads the answer after the message, up to the next user text", async () => {
    const { justMeAnswer } = await import("./just-me");
    const items = [
      item(1, "user", "earlier"),
      item(2, "assistant", "earlier answer"),
      item(3, "user", "context + question", { client_msg_id: "JUST-ME-q1" }),
      item(4, "assistant", "Thinking out loud", { narration: true }),
      item(5, "assistant", "", { kind: "tool_use" }),
      item(6, "assistant", "Bo owns it."),
      item(7, "assistant", "Ask for a draft."),
      item(8, "user", "a task's notice", { injected: { kind: "task" } as Item["injected"] }),
      item(9, "assistant", "not this answer"),
    ];
    expect(justMeAnswer(items, "just-me-q1")).toEqual({ text: "Bo owns it.\n\nAsk for a draft." });
    expect(justMeAnswer(items.slice(0, 4), "just-me-q1")).toEqual({ text: null });
    expect(justMeAnswer(items, "just-me-other")).toBeNull();
  });
});
