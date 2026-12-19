// @vitest-environment jsdom
import { act, Activity, StrictMode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { setToken } from "../../../lib/api";
import type { ConnectorDeleted, IMessageStatus } from "../../../lib/connectors";
import { bindScopedAssistant, ownedAssistant, type ScopedAssistantClient } from "../../../lib/scoped-assistant-api";

const mockApi = vi.hoisted(() => ({
  status: vi.fn(),
  setAI: vi.fn(),
  del: vi.fn(),
}));

vi.mock("../../../lib/connectors", async (original) => ({
  ...(await original<typeof import("../../../lib/connectors")>()),
  imessageStatus: (client: ScopedAssistantClient | undefined, fresh: boolean) => mockApi.status(client, fresh),
  setIMessageAI: (on: boolean, client: ScopedAssistantClient | undefined) => mockApi.setAI(on, client),
  deleteIMessageData: (client: ScopedAssistantClient | undefined) => mockApi.del(client),
}));

import { useIMessageSettings } from "./useIMessageSettings";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

type HookResult = ReturnType<typeof useIMessageSettings>;

const clientA = bindScopedAssistant(ownedAssistant("assistant-a"), { kind: "connector", id: "imessage" });
const clientB = bindScopedAssistant(ownedAssistant("assistant-b"), { kind: "connector", id: "imessage" });

let host: HTMLDivElement;
let root: Root;
let latest!: HookResult;

function Harness({
  client,
  enabled = true,
  onChanged,
}: {
  client: ScopedAssistantClient;
  enabled?: boolean;
  onChanged: () => void;
}) {
  latest = useIMessageSettings(client, enabled, onChanged);
  return null;
}

const flush = () => act(async () => {});

beforeEach(() => {
  mockApi.status.mockReset();
  mockApi.setAI.mockReset();
  mockApi.del.mockReset();
  setToken("tok-initial");
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => {
    root.unmount();
  });
  host.remove();
});

describe("useIMessageSettings", () => {
  it("resets status, confirm dialog, deleted notice, error, and busy when switching assistants or disabling", async () => {
    const readA = deferred<IMessageStatus>();
    const readB = deferred<IMessageStatus>();
    mockApi.status
      .mockImplementationOnce(() => readA.promise)
      .mockImplementationOnce(() => readB.promise);
    const delA = deferred<ConnectorDeleted>();
    mockApi.del.mockReturnValueOnce(delA.promise);
    const onChanged = vi.fn();

    await act(async () => {
      root.render(<Harness client={clientA} onChanged={onChanged} />);
    });
    await act(async () => {
      readA.resolve({ machine: "mac-a", status: "ok", ai: false });
    });
    expect(latest.ai).toBe(false);
    expect(latest.canDelete).toBe(true);

    act(() => {
      latest.onDelete();
    });
    expect(latest.confirm).toBe(true);

    act(() => {
      latest.onConfirm();
    });
    expect(latest.busy).toBe("delete");

    // Switch to assistant B while A's delete is still in flight.
    await act(async () => {
      root.render(<Harness client={clientB} onChanged={onChanged} />);
    });
    expect(latest.ai).toBeUndefined();
    expect(latest.busy).toBe("");
    expect(latest.confirm).toBe(false);
    expect(latest.deleted).toBe("");
    expect(latest.error).toBe("");

    // Assistant A's late delete resolves: must not leak onto assistant B.
    await act(async () => {
      delA.resolve({ chats: 3, people: 2, inbox: 1 });
    });
    expect(latest.deleted).toBe("");
    expect(latest.error).toBe("");
    expect(onChanged).not.toHaveBeenCalled();

    // Assistant B finishes loading its own state.
    await act(async () => {
      readB.resolve({ machine: "mac-b", status: "ok", ai: true });
    });
    expect(latest.ai).toBe(true);
    expect(latest.canDelete).toBe(false);

    // Disabling resets state cleanly.
    await act(async () => {
      root.render(<Harness client={clientB} enabled={false} onChanged={onChanged} />);
    });
    expect(latest.ai).toBeUndefined();
    expect(latest.error).toBe("");
    expect(latest.deleted).toBe("");
  });

  it("ignores late setAI resolve and reject after switching assistants", async () => {
    const readA = deferred<IMessageStatus>();
    const readB = deferred<IMessageStatus>();
    mockApi.status
      .mockImplementationOnce(() => readA.promise)
      .mockImplementationOnce(() => readB.promise);
    const putA = deferred<IMessageStatus>();
    mockApi.setAI.mockReturnValueOnce(putA.promise);
    const onChanged = vi.fn();

    await act(async () => {
      root.render(<Harness client={clientA} onChanged={onChanged} />);
    });
    await act(async () => {
      readA.resolve({ machine: "mac-a", status: "ok", ai: false });
    });

    act(() => {
      latest.onAI(true);
    });
    expect(latest.busy).toBe("ai");

    await act(async () => {
      root.render(<Harness client={clientB} onChanged={onChanged} />);
    });
    await act(async () => {
      readB.resolve({ machine: "mac-b", status: "ok", ai: false });
    });
    expect(latest.ai).toBe(false);

    await act(async () => {
      putA.resolve({ machine: "mac-a", status: "ok", ai: true });
    });
    expect(latest.ai).toBe(false);
    expect(latest.error).toBe("");
    expect(onChanged).not.toHaveBeenCalled();
  });

  it("serializes rapid same-frame clicks on onAI and onConfirm", async () => {
    mockApi.status.mockResolvedValueOnce({ machine: "mac-a", status: "ok", ai: false });
    const put = deferred<IMessageStatus>();
    mockApi.setAI.mockReturnValueOnce(put.promise);
    const onChanged = vi.fn();

    await act(async () => {
      root.render(<Harness client={clientA} onChanged={onChanged} />);
    });
    await flush();
    expect(latest.ai).toBe(false);

    act(() => {
      latest.onAI(true);
      latest.onAI(true);
    });
    expect(mockApi.setAI).toHaveBeenCalledTimes(1);

    await act(async () => {
      put.resolve({ machine: "mac-a", status: "ok", ai: false });
    });
    expect(latest.busy).toBe("");

    const del = deferred<ConnectorDeleted>();
    mockApi.del.mockReturnValueOnce(del.promise);
    act(() => {
      latest.onDelete();
    });
    act(() => {
      latest.onConfirm();
      latest.onConfirm();
    });
    expect(mockApi.del).toHaveBeenCalledTimes(1);

    await act(async () => {
      del.resolve({ chats: 1, people: 0, inbox: 0 });
    });
    expect(latest.busy).toBe("");
    expect(latest.deleted).not.toBe("");
  });

  it("reconciles an in-flight setAI write across an A -> B -> A switch without racing a stale read", async () => {
    mockApi.status
      .mockResolvedValueOnce({ machine: "mac-a", status: "ok", ai: false })
      .mockResolvedValueOnce({ machine: "mac-b", status: "ok", ai: true });
    const putA = deferred<IMessageStatus>();
    mockApi.setAI.mockReturnValueOnce(putA.promise);
    const onChanged = vi.fn();

    await act(async () => {
      root.render(<Harness client={clientA} onChanged={onChanged} />);
    });
    await flush();

    act(() => {
      latest.onAI(true);
    });
    expect(latest.busy).toBe("ai");

    // Switch A -> B -> A while A's PUT is still in flight.
    await act(async () => {
      root.render(<Harness client={clientB} onChanged={onChanged} />);
    });
    await flush();
    await act(async () => {
      root.render(<Harness client={clientA} onChanged={onChanged} />);
    });
    await flush();

    // Returning to A must wait on the pending write instead of firing a doomed GET.
    expect(mockApi.status).toHaveBeenCalledTimes(2);
    expect(latest.busy).toBe("ai");

    await act(async () => {
      putA.resolve({ machine: "mac-a", status: "ok", ai: true });
    });
    expect(latest.busy).toBe("");
    expect(latest.ai).toBe(true);
    expect(latest.error).toBe("");
    expect(onChanged).toHaveBeenCalledTimes(1);
  });

  it("reconciles a failed pending write on return by showing the error and refreshing status", async () => {
    mockApi.status
      .mockResolvedValueOnce({ machine: "mac-a", status: "ok", ai: false })
      .mockResolvedValueOnce({ machine: "mac-b", status: "ok", ai: true })
      .mockResolvedValueOnce({ machine: "mac-a", status: "ok", ai: false });
    const putA = deferred<IMessageStatus>();
    mockApi.setAI.mockReturnValueOnce(putA.promise);
    const onChanged = vi.fn();

    await act(async () => {
      root.render(<Harness client={clientA} onChanged={onChanged} />);
    });
    await flush();

    act(() => {
      latest.onAI(true);
    });
    await act(async () => {
      root.render(<Harness client={clientB} onChanged={onChanged} />);
    });
    await flush();
    await act(async () => {
      root.render(<Harness client={clientA} onChanged={onChanged} />);
    });
    await flush();

    await act(async () => {
      putA.reject(new Error("hub rejected"));
    });
    await flush();

    expect(latest.busy).toBe("");
    expect(latest.error).toContain("hub rejected");
    expect(latest.ai).toBe(false);
    expect(mockApi.status).toHaveBeenCalledTimes(3);
  });

  it("recovers from a detachReads AbortError by retrying freshly instead of wiping status to null", async () => {
    mockApi.status
      .mockRejectedValueOnce(new DOMException("aborted", "AbortError"))
      .mockResolvedValueOnce({ machine: "mac-a", status: "ok", ai: true });
    const onChanged = vi.fn();

    await act(async () => {
      root.render(<Harness client={clientA} onChanged={onChanged} />);
    });
    await flush();

    expect(mockApi.status).toHaveBeenCalledTimes(2);
    expect(mockApi.status).toHaveBeenNthCalledWith(2, clientA, true);
    expect(latest.ai).toBe(true);
  });

  it("retires pending writes on credential change and clears busy on synchronous throws under StrictMode", async () => {
    mockApi.status.mockResolvedValue({ machine: "mac-a", status: "ok", ai: false });
    const putA = deferred<IMessageStatus>();
    mockApi.setAI
      .mockReturnValueOnce(putA.promise)
      .mockImplementationOnce(() => {
        throw new Error("sync boom");
      });
    const onChanged = vi.fn();

    await act(async () => {
      root.render(
        <StrictMode>
          <Harness client={clientA} onChanged={onChanged} />
        </StrictMode>,
      );
    });
    await flush();
    expect(latest.ai).toBe(false);

    // Start a write, unmount, change credentials, and remount: stale pending write must be retired.
    act(() => {
      latest.onAI(true);
    });
    act(() => {
      root.unmount();
    });
    setToken("tok-rotated");
    root = createRoot(host);

    await act(async () => {
      root.render(
        <StrictMode>
          <Harness client={clientA} onChanged={onChanged} />
        </StrictMode>,
      );
    });
    await flush();
    expect(latest.busy).toBe("");
    expect(latest.ai).toBe(false);

    // Synchronous throw in setIMessageAI must not wedge busy.
    await act(async () => {
      latest.onAI(true);
    });
    expect(latest.busy).toBe("");
    expect(latest.error).toContain("sync boom");

    // Settle original deferred to avoid unhandled rejection.
    putA.resolve({ machine: "mac-a", status: "ok", ai: true });
    await flush();
  });

  it("ignores late setAI and delete rejections after switching assistants and masks stale state on the first render frame", async () => {
    const snapshots: Array<{ clientKey: string; ai: boolean | undefined; busy: string; confirm: boolean; error: string }> = [];
    function SpyHarness({ client, enabled = true, onChanged }: { client: ScopedAssistantClient; enabled?: boolean; onChanged: () => void }) {
      latest = useIMessageSettings(client, enabled, onChanged);
      snapshots.push({ clientKey: client.key, ai: latest.ai, busy: latest.busy, confirm: latest.confirm, error: latest.error });
      return null;
    }

    mockApi.status
      .mockResolvedValueOnce({ machine: "mac-a", status: "ok", ai: false })
      .mockResolvedValueOnce({ machine: "mac-b", status: "ok", ai: false })
      .mockResolvedValueOnce({ machine: "mac-a", status: "ok", ai: false });
    const putA = deferred<IMessageStatus>();
    mockApi.setAI.mockReturnValueOnce(putA.promise);
    const onChanged = vi.fn();

    await act(async () => {
      root.render(<SpyHarness client={clientA} onChanged={onChanged} />);
    });
    await flush();

    act(() => {
      latest.onDelete();
    });
    expect(latest.confirm).toBe(true);
    act(() => {
      latest.onAI(true);
    });
    expect(latest.busy).toBe("ai");

    snapshots.length = 0;
    await act(async () => {
      root.render(<SpyHarness client={clientB} onChanged={onChanged} />);
    });
    // First render frame on clientB (before passive effect runs) must already mask clientA state.
    expect(snapshots[0]).toEqual({ clientKey: clientB.key, ai: undefined, busy: "", confirm: false, error: "" });
    await flush();

    await act(async () => {
      putA.reject(new Error("late put failure"));
    });
    expect(latest.error).toBe("");
    expect(latest.ai).toBe(false);

    // Late delete rejection from clientB after switching back to clientA must not leak.
    const delB = deferred<ConnectorDeleted>();
    mockApi.del.mockReturnValueOnce(delB.promise);
    act(() => {
      latest.onDelete();
    });
    act(() => {
      latest.onConfirm();
    });
    await act(async () => {
      root.render(<SpyHarness client={clientA} onChanged={onChanged} />);
    });
    await flush();

    await act(async () => {
      delB.reject(new Error("late delete failure"));
    });
    expect(latest.error).toBe("");
    expect(latest.ai).toBe(false);
    expect(onChanged).not.toHaveBeenCalled();
  });

  it("reconciles in-flight delete writes across A -> B -> A switches (both success and failure)", async () => {
    mockApi.status
      .mockResolvedValueOnce({ machine: "mac-a", status: "ok", ai: false })
      .mockResolvedValueOnce({ machine: "mac-b", status: "ok", ai: true })
      .mockResolvedValueOnce({ machine: "mac-a", status: "ok", ai: false })
      .mockResolvedValueOnce({ machine: "mac-b", status: "ok", ai: true })
      .mockResolvedValueOnce({ machine: "mac-a", status: "ok", ai: false });
    const delOk = deferred<ConnectorDeleted>();
    const delFail = deferred<ConnectorDeleted>();
    mockApi.del.mockReturnValueOnce(delOk.promise).mockReturnValueOnce(delFail.promise);
    const onChanged = vi.fn();

    await act(async () => {
      root.render(<Harness client={clientA} onChanged={onChanged} />);
    });
    await flush();

    act(() => {
      latest.onDelete();
    });
    act(() => {
      latest.onConfirm();
    });
    await act(async () => {
      root.render(<Harness client={clientB} onChanged={onChanged} />);
    });
    await flush();
    await act(async () => {
      root.render(<Harness client={clientA} onChanged={onChanged} />);
    });
    await flush();
    expect(latest.busy).toBe("delete");

    await act(async () => {
      delOk.resolve({ chats: 2, people: 1, inbox: 4 });
    });
    await flush();
    expect(latest.busy).toBe("");
    expect(latest.deleted).not.toBe("");
    expect(latest.ai).toBe(false);
    expect(onChanged).toHaveBeenCalledTimes(1);

    // Now test failure branch across A -> B -> A.
    act(() => {
      latest.onDelete();
    });
    act(() => {
      latest.onConfirm();
    });
    await act(async () => {
      root.render(<Harness client={clientB} onChanged={onChanged} />);
    });
    await flush();
    await act(async () => {
      root.render(<Harness client={clientA} onChanged={onChanged} />);
    });
    await flush();

    await act(async () => {
      delFail.reject(new Error("delete refused"));
    });
    await flush();
    expect(latest.busy).toBe("");
    expect(latest.error).toContain("delete refused");
    expect(latest.ai).toBe(false);
    expect(onChanged).toHaveBeenCalledTimes(1);
  });

  it("handles Activity hide/show effect replay without sticking busy or double-firing onChanged, and lets onChanged trigger load", async () => {
    mockApi.status.mockResolvedValue({ machine: "mac-a", status: "ok", ai: false });
    const put1 = deferred<IMessageStatus>();
    const put2 = deferred<IMessageStatus>();
    mockApi.setAI.mockReturnValueOnce(put1.promise).mockReturnValueOnce(put2.promise);
    const onChanged = vi.fn(() => {
      latest.load(true);
    });

    await act(async () => {
      root.render(
        <Activity mode="visible">
          <Harness client={clientA} onChanged={onChanged} />
        </Activity>,
      );
    });
    await flush();

    // Case 1 (P1-1): write settles while effects are cleaned up by Activity hide, then Activity reveals same (client, enabled).
    act(() => {
      latest.onAI(true);
    });
    expect(latest.busy).toBe("ai");

    await act(async () => {
      root.render(
        <Activity mode="hidden">
          <Harness client={clientA} onChanged={onChanged} />
        </Activity>,
      );
    });
    await act(async () => {
      put1.resolve({ machine: "mac-a", status: "ok", ai: true });
    });
    expect(onChanged).not.toHaveBeenCalled();

    await act(async () => {
      root.render(
        <Activity mode="visible">
          <Harness client={clientA} onChanged={onChanged} />
        </Activity>,
      );
    });
    await flush();
    expect(latest.busy).toBe("");

    // Case 2 (P1-2 + P2-1): Activity hides and reveals while write is still in flight; settlement fires onChanged once and allows load(true).
    const statusCallsBefore = mockApi.status.mock.calls.length;
    act(() => {
      latest.onAI(true);
    });
    expect(latest.busy).toBe("ai");

    await act(async () => {
      root.render(
        <Activity mode="hidden">
          <Harness client={clientA} onChanged={onChanged} />
        </Activity>,
      );
    });
    await act(async () => {
      root.render(
        <Activity mode="visible">
          <Harness client={clientA} onChanged={onChanged} />
        </Activity>,
      );
    });
    await flush();
    expect(latest.busy).toBe("ai");

    await act(async () => {
      put2.resolve({ machine: "mac-a", status: "ok", ai: true });
    });
    await flush();
    expect(latest.busy).toBe("");
    expect(onChanged).toHaveBeenCalledTimes(1);
    expect(mockApi.status.mock.calls.length).toBeGreaterThan(statusCallsBefore);
  });
});
