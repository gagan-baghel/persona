import { beforeEach, describe, expect, it, vi } from "vitest";

const { state, request, reload } = vi.hoisted(() => ({
  state: { assistant: { manager: "m-1", conversation_order: ["a", "b"] } as { manager?: string; conversation_order?: string[] } | null },
  request: vi.fn(),
  reload: vi.fn(),
}));
vi.mock("./api", async (orig) => ({ ...(await orig<typeof import("./api")>()), api: (...args: unknown[]) => request(...args) }));
vi.mock("./store", () => ({
  getState: () => state,
  patchAssistant: (patch: { conversation_order?: string[] }) => {
    if (state.assistant) state.assistant = { ...state.assistant, ...patch };
  },
  refreshAssistant: () => reload(),
}));

import { saveConversationOrder } from "./conversation-order-save";

describe("saving the shared conversation order (#12017)", () => {
  beforeEach(() => {
    state.assistant = { manager: "m-1", conversation_order: ["a", "b"] };
    request.mockReset();
    reload.mockReset().mockResolvedValue(undefined);
  });

  it("updates immediately, sends only the order, and accepts the hub's normalization", async () => {
    request.mockResolvedValue({ conversation_order: ["b", "a"] });
    const saving = saveConversationOrder([" b ", "a", "b"]);
    expect(state.assistant?.conversation_order).toEqual([" b ", "a", "b"]);
    await saving;
    expect(request).toHaveBeenCalledWith("/assistant", { method: "PUT", json: { conversation_order: [" b ", "a", "b"] } });
    expect(state.assistant?.conversation_order).toEqual(["b", "a"]);
  });

  it("rolls back and reloads when the hub refuses", async () => {
    request.mockRejectedValue(new Error("offline"));
    await expect(saveConversationOrder(["b", "a"])).rejects.toThrow("offline");
    expect(state.assistant?.conversation_order).toEqual(["a", "b"]);
    expect(reload).toHaveBeenCalledOnce();
  });

  it("rejects an unacknowledged move but accepts an empty reset from the omitempty hub", async () => {
    request.mockResolvedValue({});
    await expect(saveConversationOrder(["b", "a"])).rejects.toThrow("does not support");
    expect(state.assistant?.conversation_order).toEqual(["a", "b"]);
    expect(reload).toHaveBeenCalledOnce();

    await saveConversationOrder([]);
    expect(state.assistant?.conversation_order).toEqual([]);
  });

  it("serializes rapid moves and never lets an older response replace a newer one", async () => {
    const answers: ((value: unknown) => void)[] = [];
    request.mockImplementation(() => new Promise((resolve) => answers.push(resolve)));
    const first = saveConversationOrder(["b", "a"]);
    const second = saveConversationOrder(["c", "b", "a"]);
    await vi.waitFor(() => expect(request).toHaveBeenCalledTimes(1));
    answers[0]({ conversation_order: ["b", "a"] });
    await first;
    expect(state.assistant?.conversation_order).toEqual(["c", "b", "a"]);
    await vi.waitFor(() => expect(request).toHaveBeenCalledTimes(2));
    answers[1]({ conversation_order: ["c", "b", "a"] });
    await second;
    expect(state.assistant?.conversation_order).toEqual(["c", "b", "a"]);
  });

  it("keeps a newer optimistic move when an older queued write fails", async () => {
    let refuse: (error: Error) => void = () => {};
    request.mockImplementationOnce(() => new Promise((_, reject) => { refuse = reject; })).mockResolvedValueOnce({ conversation_order: ["c", "b", "a"] });
    const first = saveConversationOrder(["b", "a"]);
    const second = saveConversationOrder(["c", "b", "a"]);
    await vi.waitFor(() => expect(request).toHaveBeenCalledTimes(1));
    refuse(new Error("offline"));
    await expect(first).rejects.toThrow("offline");
    await second;
    expect(state.assistant?.conversation_order).toEqual(["c", "b", "a"]);
    expect(reload).not.toHaveBeenCalled();
  });

  it("rolls back overlapping failed drags to the last confirmed order instead of an unconfirmed drag", async () => {
    state.assistant = { manager: "m-1", conversation_order: ["a", "b", "c"] };
    let rejectFirst!: (error: Error) => void;
    request
      .mockImplementationOnce(() => new Promise((_, reject) => { rejectFirst = reject; }))
      .mockRejectedValueOnce(new Error("still offline"));
    const first = saveConversationOrder(["b", "a", "c"]);
    const second = saveConversationOrder(["c", "b", "a"]);
    await vi.waitFor(() => expect(request).toHaveBeenCalledTimes(1));
    rejectFirst(new Error("offline"));
    await expect(first).rejects.toThrow("offline");
    await expect(second).rejects.toThrow("still offline");
    expect(state.assistant?.conversation_order).toEqual(["a", "b", "c"]);
    expect(reload).toHaveBeenCalledOnce();
  });

  it("rolls back a failed second drag to the first drag's server-confirmed order", async () => {
    state.assistant = { manager: "m-1", conversation_order: ["a", "b", "c"] };
    let resolveFirst!: (value: unknown) => void;
    request
      .mockImplementationOnce(() => new Promise((resolve) => { resolveFirst = resolve; }))
      .mockRejectedValueOnce(new Error("offline"));
    const first = saveConversationOrder(["b", "a", "c"]);
    const second = saveConversationOrder(["c", "b", "a"]);
    await vi.waitFor(() => expect(request).toHaveBeenCalledTimes(1));
    resolveFirst({ conversation_order: ["b", "a", "c"] });
    await first;
    await expect(second).rejects.toThrow("offline");
    expect(state.assistant?.conversation_order).toEqual(["b", "a", "c"]);
    expect(reload).toHaveBeenCalledOnce();
  });

  it("does not roll back when an older write fails while a newer write targets the same order", async () => {
    let rejectFirst!: (error: Error) => void;
    request
      .mockImplementationOnce(() => new Promise((_, reject) => { rejectFirst = reject; }))
      .mockRejectedValueOnce(new Error("offline-2"))
      .mockResolvedValueOnce({ conversation_order: ["b", "a"] });
    const first = saveConversationOrder(["b", "a"]);
    const second = saveConversationOrder(["a", "b"]);
    const third = saveConversationOrder(["b", "a"]);
    const firstDone = expect(first).rejects.toThrow("offline-1");
    const secondDone = expect(second).rejects.toThrow("offline-2");
    await vi.waitFor(() => expect(request).toHaveBeenCalledTimes(1));
    rejectFirst(new Error("offline-1"));
    await firstDone;
    expect(reload).not.toHaveBeenCalled();
    await secondDone;
    await third;
    expect(state.assistant?.conversation_order).toEqual(["b", "a"]);
    expect(reload).not.toHaveBeenCalled();
  });

  it("scopes confirmed rollback state per manager when switching managers mid-flight", async () => {
    let resolveFirst!: (value: unknown) => void;
    request
      .mockImplementationOnce(() => new Promise((resolve) => { resolveFirst = resolve; }))
      .mockRejectedValueOnce(new Error("m2 offline"));
    const first = saveConversationOrder(["b", "a"]);
    await vi.waitFor(() => expect(request).toHaveBeenCalledTimes(1));

    // Switch to manager m-2 while m-1's write is still in flight.
    state.assistant = { manager: "m-2", conversation_order: ["x", "y"] };
    const second = saveConversationOrder(["y", "x"]);
    resolveFirst({ conversation_order: ["b", "a"] });
    await first;
    await expect(second).rejects.toThrow("m2 offline");
    expect(state.assistant).toEqual({ manager: "m-2", conversation_order: ["x", "y"] });
  });
});
