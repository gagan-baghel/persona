// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { LarkMessage } from "../../lib/inbox";
import { useLarkOutbox, type LarkOutgoing } from "./LarkOutbox";

const mocks = vi.hoisted(() => ({
  sendLarkMessage: vi.fn(),
  replyLarkMessage: vi.fn(),
  sendLarkAttachment: vi.fn(),
  releaseLarkAttachments: vi.fn(),
  toast: vi.fn(),
}));

vi.mock("../../lib/inbox-page", async (orig) => ({
  ...(await orig<typeof import("../../lib/inbox-page")>()),
  sendLarkMessage: (...args: unknown[]) => mocks.sendLarkMessage(...args),
  replyLarkMessage: (...args: unknown[]) => mocks.replyLarkMessage(...args),
}));

vi.mock("../../lib/lark-attachments", async (orig) => ({
  ...(await orig<typeof import("../../lib/lark-attachments")>()),
  sendLarkAttachment: (...args: unknown[]) => mocks.sendLarkAttachment(...args),
  releaseLarkAttachments: (...args: unknown[]) => mocks.releaseLarkAttachments(...args),
}));

vi.mock("../../ui/atoms", async (orig) => ({
  ...(await orig<typeof import("../../ui/atoms")>()),
  toast: (...args: unknown[]) => mocks.toast(...args),
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (err: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

type OutboxAPI = ReturnType<typeof useLarkOutbox>;

interface HarnessProps {
  feed: string;
  ol?: number;
  update: (fn: (messages: LarkMessage[]) => LarkMessage[]) => void;
  current: () => LarkMessage[];
  newest?: () => Promise<LarkMessage[]>;
  onReady: (api: OutboxAPI) => void;
}

function Harness({ feed, ol, update, current, newest, onReady }: HarnessProps) {
  const api = useLarkOutbox(feed, ol, update, current, newest);
  onReady(api);
  return null;
}

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  mocks.sendLarkMessage.mockReset();
  mocks.replyLarkMessage.mockReset();
  mocks.sendLarkAttachment.mockReset();
  mocks.releaseLarkAttachments.mockReset();
  mocks.toast.mockReset();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("useLarkOutbox", () => {
  it("does not append a late check() result into another chat after switching feeds", async () => {
    const readA = deferred<LarkMessage[]>();
    const listA: LarkMessage[] = [{ id: "temp-c1", client_id: "c1", position: "1", text: "upload", failed: true, local_state: "unknown" }];
    let listB: LarkMessage[] = [];
    let api!: OutboxAPI;

    act(() => {
      root.render(
        <Harness
          feed="chat-a"
          update={() => {}}
          current={() => listA}
          newest={() => readA.promise}
          onReady={(a) => { api = a; }}
        />,
      );
    });

    let checkPromise!: Promise<void>;
    act(() => {
      checkPromise = api.check(listA[0]);
    });

    // Switch to chat B before chat A's newest() finishes.
    const updateB = vi.fn((fn: (messages: LarkMessage[]) => LarkMessage[]) => {
      listB = fn(listB);
    });
    act(() => {
      root.render(
        <Harness
          feed="chat-b"
          update={updateB}
          current={() => listB}
          newest={async () => []}
          onReady={(a) => { api = a; }}
        />,
      );
    });

    await act(async () => {
      readA.resolve([{ id: "om_from_a", client_id: "c1", position: "2", text: "upload" }]);
      await checkPromise;
    });

    expect(updateB).not.toHaveBeenCalled();
    expect(listB).toEqual([]);
    expect(mocks.toast).not.toHaveBeenCalled();
  });

  it("does not mutate the new chat list when an in-flight send settles after switching feeds", async () => {
    const sendA = deferred<{ message_id?: string }>();
    mocks.sendLarkMessage.mockReturnValueOnce(sendA.promise);
    let listA: LarkMessage[] = [];
    let listB: LarkMessage[] = [];
    let api!: OutboxAPI;

    act(() => {
      root.render(
        <Harness
          feed="chat-a"
          update={(fn) => { listA = fn(listA); }}
          current={() => listA}
          onReady={(a) => { api = a; }}
        />,
      );
    });

    let sendPromise!: Promise<void>;
    act(() => {
      sendPromise = api.send([{ clientID: "c1", text: "hello A", route: {} }]);
    });

    const updateB = vi.fn((fn: (messages: LarkMessage[]) => LarkMessage[]) => {
      listB = fn(listB);
    });
    act(() => {
      root.render(
        <Harness
          feed="chat-b"
          update={updateB}
          current={() => listB}
          onReady={(a) => { api = a; }}
        />,
      );
    });

    await act(async () => {
      sendA.resolve({ message_id: "om_a1" });
      await sendPromise;
    });

    expect(updateB).not.toHaveBeenCalled();
  });

  it("skips delivering a queued message that was discarded before its turn", async () => {
    const first = deferred<{ message_id?: string }>();
    mocks.sendLarkMessage
      .mockReturnValueOnce(first.promise)
      .mockResolvedValueOnce({ message_id: "om_2" });

    let messages: LarkMessage[] = [];
    let api!: OutboxAPI;
    act(() => {
      root.render(
        <Harness
          feed="chat-a"
          update={(fn) => { messages = fn(messages); }}
          current={() => messages}
          onReady={(a) => { api = a; }}
        />,
      );
    });

    const outs: LarkOutgoing[] = [
      { clientID: "c1", text: "first", route: {} },
      { clientID: "c2", text: "second", route: {} },
    ];
    let sendPromise!: Promise<void>;
    act(() => {
      sendPromise = api.send(outs);
    });

    const secondLocal = messages.find((m) => m.client_id === "c2")!;
    expect(secondLocal).toBeTruthy();

    act(() => {
      api.discard(secondLocal);
    });

    await act(async () => {
      first.resolve({ message_id: "om_1" });
      await sendPromise;
    });

    expect(mocks.sendLarkMessage).toHaveBeenCalledTimes(1);
    expect(mocks.sendLarkMessage).toHaveBeenCalledWith("chat-a", "first", "c1", undefined, undefined, undefined);
    expect(messages.map((m) => m.id)).toEqual(["om_1"]);
  });

  it("does not match unrelated server messages in check() when client_id is missing", async () => {
    let messages: LarkMessage[] = [
      { id: "temp-legacy", position: "1", text: "local file", failed: true, local_state: "unknown" },
    ];
    let api!: OutboxAPI;
    act(() => {
      root.render(
        <Harness
          feed="chat-a"
          update={(fn) => { messages = fn(messages); }}
          current={() => messages}
          newest={async () => [{ id: "om_other", position: "2", text: "someone else" }]}
          onReady={(a) => { api = a; }}
        />,
      );
    });

    await act(async () => {
      await api.check(messages[0]);
    });

    expect(messages.map((m) => m.id)).toEqual(["temp-legacy"]);
    expect(mocks.toast).toHaveBeenCalledWith(expect.any(String), "error");
  });

  it("preserves thread routing and binds generated client_id on retry() fallback", async () => {
    mocks.replyLarkMessage.mockResolvedValueOnce({ message_id: "om_thread_reply" });
    let messages: LarkMessage[] = [
      { id: "temp-orphan", position: "1", text: "reply in thread", thread_id: "om_root", failed: true },
    ];
    let api!: OutboxAPI;
    act(() => {
      root.render(
        <Harness
          feed="chat-a"
          update={(fn) => { messages = fn(messages); }}
          current={() => messages}
          onReady={(a) => { api = a; }}
        />,
      );
    });

    await act(async () => {
      await api.retry(messages[0]);
    });

    expect(mocks.sendLarkMessage).not.toHaveBeenCalled();
    expect(mocks.replyLarkMessage).toHaveBeenCalledTimes(1);
    expect(mocks.replyLarkMessage).toHaveBeenCalledWith(
      "om_root",
      "reply in thread",
      true,
      expect.stringMatching(/^wmsg-/),
      undefined,
      undefined,
      undefined,
    );
    expect(messages).toHaveLength(1);
    expect(messages[0]).toMatchObject({ id: "om_thread_reply", sending: false, failed: false });
  });
});
