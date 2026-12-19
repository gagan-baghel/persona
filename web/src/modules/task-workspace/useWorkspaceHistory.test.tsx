// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as apiModule from "./api";
import {
  useWorkspaceHistoryFeed,
  type UseWorkspaceHistoryOptions,
  type WorkspaceHistoryFeed,
} from "./useWorkspaceHistory";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

vi.mock("../../lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../lib/api")>();
  return {
    ...actual,
    credentialOwner: () => "owner-a",
  };
});

function makeItem(id: string): apiModule.WorkspaceHistoryItem {
  return {
    id,
    title: `Task ${id}`,
    phase: "done",
    updated_at: "2026-12-10T00:00:00Z",
    direction_id: "",
    direction_label: "",
    part_of: "",
    parent_title: "",
  };
}

function deferred<T>() {
  let resolve!: (v: T) => void;
  let reject!: (err: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

const flush = async () => {
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

describe("useWorkspaceHistoryFeed", () => {
  let container: HTMLDivElement;
  let root: Root;
  let fetchSpy: ReturnType<typeof vi.spyOn>;

  beforeEach(() => {
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
    fetchSpy = vi.spyOn(apiModule, "fetchWorkspaceHistory");
  });

  afterEach(() => {
    act(() => {
      root.unmount();
    });
    container.remove();
    vi.restoreAllMocks();
  });

  function mount(initial: UseWorkspaceHistoryOptions) {
    let latest!: WorkspaceHistoryFeed;
    const snapshots: WorkspaceHistoryFeed[] = [];

    function Harness({ opts }: { opts: UseWorkspaceHistoryOptions }) {
      latest = useWorkspaceHistoryFeed(opts);
      snapshots.push(latest);
      return null;
    }

    const render = (opts: UseWorkspaceHistoryOptions) => {
      act(() => {
        root.render(<Harness opts={opts} />);
      });
    };

    render(initial);
    return {
      get current() {
        return latest;
      },
      snapshots,
      rerender: render,
    };
  }

  it("retries page 1 instead of calling loadMore when a refresh fails with cached items and cursor", async () => {
    fetchSpy
      .mockResolvedValueOnce({
        items: [makeItem("t1")],
        total_count: 2,
        next_cursor: "cur-1",
      })
      .mockRejectedValueOnce(new Error("refresh timeout"))
      .mockResolvedValueOnce({
        items: [makeItem("t1-fresh")],
        total_count: 2,
        next_cursor: "cur-2",
      });

    const base: UseWorkspaceHistoryOptions = {
      enabled: true,
      status: "done",
      repositories: [],
      q: "",
      owner: "owner-a",
      manager: "mgr-1",
      refreshKey: 0,
    };
    const h = mount(base);
    await flush();

    expect(h.current.items.map((x) => x.id)).toEqual(["t1"]);
    expect(h.current.nextCursor).toBe("cur-1");

    // Trigger a refresh of page 1 that fails transiently.
    h.rerender({ ...base, refreshKey: 1 });
    await flush();

    expect(h.current.error).toBeInstanceOf(Error);
    expect(h.current.items.map((x) => x.id)).toEqual(["t1"]);
    expect(h.current.nextCursor).toBe("cur-1");

    // Clicking retry must re-fetch page 1 (cursor === undefined), not loadMore(cursor: "cur-1").
    act(() => {
      h.current.retry();
    });
    await flush();

    expect(fetchSpy).toHaveBeenCalledTimes(3);
    expect(fetchSpy.mock.calls[2][0].cursor).toBeUndefined();
    expect(h.current.items.map((x) => x.id)).toEqual(["t1-fresh"]);
    expect(h.current.nextCursor).toBe("cur-2");
    expect(h.current.error).toBeNull();
  });

  it("still retries loadMore when pagination itself fails", async () => {
    fetchSpy
      .mockResolvedValueOnce({
        items: [makeItem("t1")],
        total_count: 2,
        next_cursor: "cur-1",
      })
      .mockRejectedValueOnce(new Error("page 2 failed"))
      .mockResolvedValueOnce({
        items: [makeItem("t2")],
        total_count: 2,
        next_cursor: undefined,
      });

    const base: UseWorkspaceHistoryOptions = {
      enabled: true,
      status: "done",
      repositories: [],
      q: "",
      owner: "owner-a",
      manager: "mgr-1",
      refreshKey: 0,
    };
    const h = mount(base);
    await flush();

    act(() => {
      h.current.loadMore();
    });
    await flush();
    expect(h.current.error).toBeInstanceOf(Error);

    act(() => {
      h.current.retry();
    });
    await flush();

    expect(fetchSpy).toHaveBeenCalledTimes(3);
    expect(fetchSpy.mock.calls[2][0].cursor).toBe("cur-1");
    expect(h.current.items.map((x) => x.id)).toEqual(["t1", "t2"]);
    expect(h.current.error).toBeNull();
  });

  it("clears loading and loadingMore flags when disabled mid-flight", async () => {
    const page1 = deferred<apiModule.WorkspaceHistoryPage>();
    const page2 = deferred<apiModule.WorkspaceHistoryPage>();
    fetchSpy
      .mockReturnValueOnce(page1.promise)
      .mockResolvedValueOnce({
        items: [makeItem("t1")],
        total_count: 2,
        next_cursor: "cur-1",
      })
      .mockReturnValueOnce(page2.promise);

    const base: UseWorkspaceHistoryOptions = {
      enabled: true,
      status: "done",
      repositories: [],
      q: "",
      owner: "owner-a",
      manager: "mgr-1",
      refreshKey: 0,
    };
    const h = mount(base);
    expect(h.current.loading).toBe(true);

    // Collapse while page 1 is still pending.
    h.rerender({ ...base, enabled: false });
    await flush();
    expect(h.current.loading).toBe(false);
    expect(h.current.loadingMore).toBe(false);

    // Expand, resolve page 1, start loadMore, then collapse mid-flight.
    h.rerender({ ...base, enabled: true });
    await flush();
    expect(h.current.items.map((x) => x.id)).toEqual(["t1"]);

    act(() => {
      h.current.loadMore();
    });
    expect(h.current.loadingMore).toBe(true);

    h.rerender({ ...base, enabled: false });
    await flush();
    expect(h.current.loading).toBe(false);
    expect(h.current.loadingMore).toBe(false);
  });

  it("does not leak stale filter items or cursor when filters change while collapsed or across renders", async () => {
    fetchSpy.mockResolvedValueOnce({
      items: [makeItem("dir-a-1")],
      total_count: 1,
      next_cursor: "cur-a",
    });

    const base: UseWorkspaceHistoryOptions = {
      enabled: true,
      status: "done",
      direction: "dir-a",
      repositories: [],
      q: "",
      owner: "owner-a",
      manager: "mgr-1",
      refreshKey: 0,
    };
    const h = mount(base);
    await flush();
    expect(h.current.items.map((x) => x.id)).toEqual(["dir-a-1"]);
    expect(h.current.totalCount).toBe(1);

    // Collapse and change direction filter: stale dir-a items/totalCount/cursor must not leak.
    h.rerender({ ...base, enabled: false, direction: "dir-b" });
    await flush();
    expect(h.current.items).toEqual([]);
    expect(h.current.totalCount).toBeNull();
    expect(h.current.nextCursor).toBeUndefined();
    expect(h.current.error).toBeNull();
  });
});
