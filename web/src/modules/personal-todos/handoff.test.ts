// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { addCatalogs, initI18n } from "../../i18n";
import { ApiError } from "../../lib/api";
import { startConversation } from "../../lib/assistant-start";
import { machineID, sessionID } from "../../lib/ids-wire";
import { adoptConversation, outboxEntry, queueToSession, retryOutboxEntry, type OutboxEntry } from "../../lib/outbox";
import { refreshAssistant } from "../../lib/store";
import {
  handoffPersonalTodoToMain,
  recordPersonalTodoHandoff,
  type PersonalTodo,
} from "./api";
import {
  personalTodoHandoffCacheSizesForTests,
  personalTodoHandOffs,
  queuePersonalTodoHandOff,
  resetPersonalTodoHandoffsForTests,
} from "./handoff";
import { personalTodos } from "./module";

vi.mock("../../lib/assistant-start", () => ({
  startConversation: vi.fn(),
}));
vi.mock("../../lib/outbox", async (original) => ({
  ...(await original<typeof import("../../lib/outbox")>()),
  adoptConversation: vi.fn(),
  noteSent: vi.fn(),
  outboxEntry: vi.fn(),
  queueToSession: vi.fn(),
  retryOutboxEntry: vi.fn(),
}));
vi.mock("../../lib/store", async (original) => ({
  ...(await original<typeof import("../../lib/store")>()),
  refreshAssistant: vi.fn(async () => {}),
}));
vi.mock("./api", async (original) => ({
  ...(await original<typeof import("./api")>()),
  handoffPersonalTodoToMain: vi.fn(),
  recordPersonalTodoHandoff: vi.fn(async () => ({ item: undefined })),
}));

function makeTodo(over: Partial<PersonalTodo> = {}): PersonalTodo {
  return {
    id: "pt-1",
    title: "Book dentist",
    notes: "Prefer Friday morning",
    created_at: "2026-12-01T08:00:00Z",
    updated_at: "2026-12-01T08:00:00Z",
    ...over,
  };
}

describe("personal-todos handoff queue reliability", () => {
  beforeEach(async () => {
    if (personalTodos.locales) addCatalogs(personalTodos.locales);
    await initI18n("en");
    resetPersonalTodoHandoffsForTests();
    personalTodoHandOffs.configure({ windowMs: 5000, sentMs: 5000 });
    vi.clearAllMocks();
  });

  afterEach(() => {
    resetPersonalTodoHandoffsForTests();
  });

  it("returns the existing job id instead of starting a duplicate hand-off while sending", async () => {
    let resolveMain!: (value: Awaited<ReturnType<typeof handoffPersonalTodoToMain>>) => void;
    vi.mocked(handoffPersonalTodoToMain).mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveMain = resolve;
        }),
    );

    const item = makeTodo();
    const firstId = queuePersonalTodoHandOff(
      { item, manager: "assistant" },
      { kind: "main" },
      { text: "Handle this" },
      true,
    );
    expect(personalTodoHandOffs.snapshot()).toHaveLength(1);
    expect(personalTodoHandOffs.snapshot()[0]?.phase).toBe("sending");

    const secondId = queuePersonalTodoHandOff(
      { item, manager: "assistant" },
      { kind: "main" },
      { text: "Handle this" },
      true,
    );

    expect(secondId).toBe(firstId);
    expect(personalTodoHandOffs.snapshot()).toHaveLength(1);
    expect(handoffPersonalTodoToMain).toHaveBeenCalledTimes(1);

    resolveMain({
      session: { machine_id: machineID("m1"), session_id: sessionID("s-main") },
      reused: false,
      item,
    });
    await vi.waitFor(() => expect(personalTodoHandOffs.snapshot()[0]?.phase).toBe("sent"));
    expect(refreshAssistant).toHaveBeenCalledOnce();
  });

  it("reuses the same durable opId across retries for new-conversation transient failures", async () => {
    vi.mocked(startConversation)
      .mockRejectedValueOnce(new ApiError(503, "delivery uncertain", { code: "assistant_in_doubt" }))
      .mockResolvedValueOnce({
        session: {
          machine_id: machineID("m1"),
          session_id: sessionID("conv-new"),
          title: "Dentist",
          cwd: "",
          status: "idle",
        },
      });

    const item = makeTodo();
    const id = queuePersonalTodoHandOff(
      { item, manager: "assistant" },
      { kind: "new" },
      { text: "Start a new chat for this" },
      true,
    );
    await vi.waitFor(() => expect(personalTodoHandOffs.snapshot()[0]?.phase).toBe("failed"));

    personalTodoHandOffs.retry(id);
    await vi.waitFor(() => expect(personalTodoHandOffs.snapshot()[0]?.phase).toBe("sent"));

    expect(startConversation).toHaveBeenCalledTimes(2);
    const firstOpId = vi.mocked(startConversation).mock.calls[0]?.[2];
    const secondOpId = vi.mocked(startConversation).mock.calls[1]?.[2];
    expect(typeof firstOpId).toBe("string");
    expect(firstOpId).not.toBe("");
    expect(secondOpId).toBe(firstOpId);
    expect(recordPersonalTodoHandoff).toHaveBeenCalledOnce();
  });

  it("allocates a fresh opId after a definitive non-transient new-conversation failure", async () => {
    vi.mocked(startConversation)
      .mockRejectedValueOnce(new ApiError(400, "bad request", { code: "invalid_request" }))
      .mockResolvedValueOnce({
        session: {
          machine_id: machineID("m1"),
          session_id: sessionID("conv-fresh"),
          title: "Dentist",
          cwd: "",
          status: "idle",
        },
      });

    const item = makeTodo();
    const id = queuePersonalTodoHandOff(
      { item, manager: "assistant" },
      { kind: "new" },
      { text: "Start a fresh chat" },
      true,
    );
    await vi.waitFor(() => expect(personalTodoHandOffs.snapshot()[0]?.phase).toBe("failed"));

    personalTodoHandOffs.retry(id);
    await vi.waitFor(() => expect(personalTodoHandOffs.snapshot()[0]?.phase).toBe("sent"));

    expect(startConversation).toHaveBeenCalledTimes(2);
    const firstOpId = vi.mocked(startConversation).mock.calls[0]?.[2];
    const secondOpId = vi.mocked(startConversation).mock.calls[1]?.[2];
    expect(typeof firstOpId).toBe("string");
    expect(firstOpId).not.toBe("");
    expect(typeof secondOpId).toBe("string");
    expect(secondOpId).not.toBe("");
    expect(secondOpId).not.toBe(firstOpId);
  });

  it("re-queues on retry when a prior outbox entry was removed, and retries in place when still present", async () => {
    const target = {
      kind: "conversation" as const,
      machine_id: machineID("m1"),
      session_id: sessionID("conv-1"),
      title: "Errands",
    };

    // Case 1: prior outbox entry is dismissed/evicted before Retry -> must re-queue instead of failing forever.
    vi.mocked(queueToSession)
      .mockReturnValueOnce({ id: "ob-1", sent: Promise.resolve(false) })
      .mockReturnValueOnce({ id: "ob-2", sent: Promise.resolve(true) });
    vi.mocked(outboxEntry)
      .mockReturnValueOnce({ id: "ob-1", state: "failed", text: "x", images: [], at: 1 } as OutboxEntry)
      .mockReturnValueOnce(undefined); // entry vanished before retry

    const id1 = queuePersonalTodoHandOff(
      { item: makeTodo({ id: "pt-missing" }), manager: "assistant" },
      target,
      { text: "Follow up" },
      true,
    );
    await vi.waitFor(() => expect(personalTodoHandOffs.snapshot()[0]?.phase).toBe("failed"));

    personalTodoHandOffs.retry(id1);
    await vi.waitFor(() => expect(personalTodoHandOffs.snapshot()[0]?.phase).toBe("sent"));

    expect(retryOutboxEntry).not.toHaveBeenCalled();
    expect(queueToSession).toHaveBeenCalledTimes(2);
    expect(adoptConversation).toHaveBeenCalledWith("assistant", "conv-1", "m1");

    // Case 2: prior outbox entry still exists in failed state -> must retry the same outbox entry.
    resetPersonalTodoHandoffsForTests();
    vi.clearAllMocks();
    vi.mocked(queueToSession).mockReturnValueOnce({ id: "ob-3", sent: Promise.resolve(false) });
    vi.mocked(outboxEntry).mockReturnValue({ id: "ob-3", state: "failed", text: "x", images: [], at: 1 } as OutboxEntry);
    vi.mocked(retryOutboxEntry).mockReturnValueOnce({ id: "ob-3", sent: Promise.resolve(true) });

    const id2 = queuePersonalTodoHandOff(
      { item: makeTodo({ id: "pt-existing" }), manager: "assistant" },
      target,
      { text: "Follow up again" },
      true,
    );
    await vi.waitFor(() => expect(personalTodoHandOffs.snapshot()[0]?.phase).toBe("failed"));

    personalTodoHandOffs.retry(id2);
    await vi.waitFor(() => expect(personalTodoHandOffs.snapshot()[0]?.phase).toBe("sent"));

    expect(queueToSession).toHaveBeenCalledTimes(1);
    expect(retryOutboxEntry).toHaveBeenCalledWith("m1", "conv-1", "ob-3");
  });

  it("prunes attempts, outboxIds, and places when settled jobs are dismissed", async () => {
    // 1. Failed transient main hand-off populates attempts; dismissing it must prune attempts.
    vi.mocked(handoffPersonalTodoToMain).mockRejectedValueOnce(
      new ApiError(503, "uncertain", { code: "assistant_in_doubt" }),
    );
    const mainId = queuePersonalTodoHandOff(
      { item: makeTodo({ id: "pt-main-fail" }), manager: "assistant" },
      { kind: "main" },
      { text: "Try main" },
      true,
    );
    await vi.waitFor(() => expect(personalTodoHandOffs.snapshot().find((j) => j.id === mainId)?.phase).toBe("failed"));
    expect(personalTodoHandoffCacheSizesForTests().attempts).toBe(1);
    personalTodoHandOffs.dismiss(mainId);
    expect(personalTodoHandoffCacheSizesForTests().attempts).toBe(0);

    // 2. Failed conversation hand-off populates outboxIds; dismissing it must prune outboxIds.
    vi.mocked(queueToSession).mockReturnValueOnce({ id: "ob-leak", sent: Promise.resolve(false) });
    vi.mocked(outboxEntry).mockReturnValueOnce({ id: "ob-leak", state: "failed", text: "x", images: [], at: 1 } as OutboxEntry);
    const convId = queuePersonalTodoHandOff(
      { item: makeTodo({ id: "pt-conv-fail" }), manager: "assistant" },
      { kind: "conversation", machine_id: machineID("m1"), session_id: sessionID("s1"), title: "Chat" },
      { text: "Try conv" },
      true,
    );
    await vi.waitFor(() => expect(personalTodoHandOffs.snapshot().find((j) => j.id === convId)?.phase).toBe("failed"));
    expect(personalTodoHandoffCacheSizesForTests().outboxIds).toBe(1);
    personalTodoHandOffs.dismiss(convId);
    expect(personalTodoHandoffCacheSizesForTests().outboxIds).toBe(0);

    // 3. Sent main hand-off populates places; dismissing without View must prune places.
    vi.mocked(handoffPersonalTodoToMain).mockResolvedValueOnce({
      session: { machine_id: machineID("m1"), session_id: sessionID("s-main") },
      reused: false,
      item: makeTodo({ id: "pt-main-ok" }),
    });
    const sentId = queuePersonalTodoHandOff(
      { item: makeTodo({ id: "pt-main-ok" }), manager: "assistant" },
      { kind: "main" },
      { text: "Send ok" },
      true,
    );
    await vi.waitFor(() => expect(personalTodoHandOffs.snapshot().find((j) => j.id === sentId)?.phase).toBe("sent"));
    expect(personalTodoHandoffCacheSizesForTests().places).toBe(1);
    personalTodoHandOffs.dismiss(sentId);
    expect(personalTodoHandoffCacheSizesForTests()).toEqual({ attempts: 0, outboxIds: 0, places: 0 });
  });
});
