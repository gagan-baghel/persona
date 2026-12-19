// @vitest-environment jsdom
// Async race, abort, and polling-timer regression tests for useReview and ReviewPage.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { WeeklyReview } from "../../lib/weekly-review-wire";

interface Deferred<T> {
  promise: Promise<T>;
  resolve: (value: T) => void;
  reject: (err: unknown) => void;
}

function deferred<T>(): Deferred<T> {
  let resolve!: (value: T) => void;
  let reject!: (err: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

const hub = vi.hoisted(() => ({
  getRequests: [] as { path: string; headers?: HeadersInit; signal?: AbortSignal; d: Deferred<WeeklyReview> }[],
  startRequests: [] as Deferred<WeeklyReview>[],
  navigated: [] as string[],
}));

vi.mock("../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../lib/api")>()),
  api: (path: string, init: { method?: string; headers?: HeadersInit; signal?: AbortSignal } = {}) => {
    if (path === "/weekly-reviews" && init.method === "POST") {
      const d = deferred<WeeklyReview>();
      hub.startRequests.push(d);
      return d.promise;
    }
    if (path.startsWith("/weekly-reviews/")) {
      const d = deferred<WeeklyReview>();
      hub.getRequests.push({ path, headers: init.headers, signal: init.signal, d });
      return d.promise;
    }
    return Promise.reject(new Error(`unexpected ${path}`));
  },
}));

vi.mock("../../lib/router", async (orig) => ({
  ...(await orig<typeof import("../../lib/router")>()),
  navigate: (to: string) => void hub.navigated.push(to),
}));

import { setToken } from "../../lib/api";
import { MANAGER_HEADER } from "../../lib/manager-choice";
import { t } from "../../i18n";
import { PREPARING_POLL_MS, useReview } from "./api";
import { ReviewPage } from "./ReviewPage";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function makeReview(id: string, state: "preparing" | "ready" | "failed", title = `Review ${id}`): WeeklyReview {
  return {
    id: id as WeeklyReview["id"],
    state,
    from: "2026-11-28T00:00:00Z",
    to: "2026-12-05T00:00:00Z",
    version: 1,
    title,
    updated_at: "2026-12-05T00:00:00Z",
    pages: [],
  };
}

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

beforeEach(() => {
  vi.useFakeTimers();
  localStorage.clear();
  setToken("tok-a");
  hub.getRequests = [];
  hub.startRequests = [];
  hub.navigated = [];
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
});

function HookProbe({ id, onState }: { id: string; onState: (s: ReturnType<typeof useReview>) => void }) {
  const state = useReview(id);
  onState(state);
  return <div data-review={state.review?.id ?? ""} data-state={state.review?.state ?? ""} data-title={state.review?.title ?? ""} data-error={state.error ?? ""} />;
}

describe("useReview async race & polling safety", () => {
  it("ignores stale responses after reload(), aborts superseded reads, and leaks no polling timer", async () => {
    let latest!: ReturnType<typeof useReview>;
    act(() => root.render(<HookProbe id="2026-W49" onState={(s) => { latest = s; }} />));
    expect(hub.getRequests).toHaveLength(1);
    const req1 = hub.getRequests[0]!;

    // Trigger reload() while req1 is still in flight.
    act(() => latest.reload());
    expect(hub.getRequests).toHaveLength(2);
    const req2 = hub.getRequests[1]!;

    // Newer req2 settles first as ready.
    req2.d.resolve(makeReview("2026-W49", "ready", "Fresh ready review"));
    await flush();
    expect(latest.review?.state).toBe("ready");
    expect(latest.review?.title).toBe("Fresh ready review");

    // Stale req1 resolves late as preparing — must NOT overwrite ready state or spawn a leaked timer.
    req1.d.resolve(makeReview("2026-W49", "preparing", "Stale preparing review"));
    await flush();
    expect(latest.review?.state).toBe("ready");
    expect(latest.review?.title).toBe("Fresh ready review");

    // Advancing fake timers must trigger zero additional polls.
    await act(async () => {
      vi.advanceTimersByTime(PREPARING_POLL_MS * 3);
      await Promise.resolve();
    });
    expect(hub.getRequests).toHaveLength(2);
    expect(req1.signal?.aborted).toBe(true);
  });

  it("clears previous review on id switch and blocks stale responses and timers from the old id", async () => {
    let latest!: ReturnType<typeof useReview>;
    act(() => root.render(<HookProbe id="2026-W48" onState={(s) => { latest = s; }} />));
    const reqW48 = hub.getRequests[0]!;
    reqW48.d.resolve(makeReview("2026-W48", "preparing", "Week 48 preparing"));
    await flush();
    expect(latest.review?.id).toBe("2026-W48");

    // Advance one poll interval so a second W48 request is in flight.
    await act(async () => {
      vi.advanceTimersByTime(PREPARING_POLL_MS);
      await Promise.resolve();
    });
    expect(hub.getRequests).toHaveLength(2);
    const reqW48Poll = hub.getRequests[1]!;

    // Switch to W49 while W48's poll is in flight.
    act(() => root.render(<HookProbe id="2026-W49" onState={(s) => { latest = s; }} />));
    expect(latest.review).toBeNull();
    expect(reqW48Poll.signal?.aborted).toBe(true);
    expect(hub.getRequests).toHaveLength(3);
    const reqW49 = hub.getRequests[2]!;

    reqW49.d.resolve(makeReview("2026-W49", "ready", "Week 49 ready"));
    await flush();
    expect(latest.review?.id).toBe("2026-W49");

    // Stale W48 poll resolves late as preparing — must NOT clobber W49 or schedule ghost W48 polling.
    reqW48Poll.d.resolve(makeReview("2026-W48", "preparing", "Ghost W48"));
    await flush();
    expect(latest.review?.id).toBe("2026-W49");
    expect(latest.review?.title).toBe("Week 49 ready");

    await act(async () => {
      vi.advanceTimersByTime(PREPARING_POLL_MS * 3);
      await Promise.resolve();
    });
    expect(hub.getRequests).toHaveLength(3);
  });

  it("ignores late responses after credentialOwner changes", async () => {
    let latest!: ReturnType<typeof useReview>;
    act(() => root.render(<HookProbe id="2026-W49" onState={(s) => { latest = s; }} />));
    const req1 = hub.getRequests[0]!;

    setToken("tok-b");
    req1.d.resolve(makeReview("2026-W49", "ready", "Old account review"));
    await flush();
    expect(latest.review).toBeNull();
  });
});

describe("ReviewPage retry safety", () => {
  it("reads a saved review and opens its integration settings for the named assistant", async () => {
    act(() => root.render(<ReviewPage path={["2026-W48"]} manager="work" />));
    const request = hub.getRequests[0]!;
    expect(new Headers(request.headers).get(MANAGER_HEADER)).toBe("work");
    request.d.resolve(makeReview("2026-W48", "ready", "Work's weekly review"));
    await flush();
    expect(host.querySelector("h1")?.textContent).toBe("Work's weekly review");
    const back = [...host.querySelectorAll("button")].find((button) => button.getAttribute("aria-label") === t("weekly-review.back"));
    act(() => back!.click());
    const address = new URL(hub.navigated[0]!, "https://example.invalid");
    expect(address.searchParams.get("manager")).toBe("work");
    expect(address.searchParams.get("integration")).toBe("builtin_module:weekly-review@work");
  });

  it("deduplicates synchronous Try again clicks and does not navigate after unmount", async () => {
    act(() => root.render(<ReviewPage path={["2026-W48"]} />));
    expect(hub.getRequests).toHaveLength(1);
    hub.getRequests[0]!.d.resolve(makeReview("2026-W48", "failed", "Week 48"));
    await flush();

    const retryBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(t("weekly-review.try_again")))!;
    expect(retryBtn).toBeTruthy();

    // Two synchronous clicks before React re-renders should only fire one startReview().
    act(() => {
      retryBtn.click();
      retryBtn.click();
    });
    expect(hub.startRequests).toHaveLength(1);

    // Unmount before startReview() resolves: must NOT navigate afterwards.
    act(() => root.unmount());
    root = createRoot(host);
    hub.startRequests[0]!.resolve(makeReview("2026-W49", "preparing", "Week 49"));
    await flush();
    expect(hub.navigated).toEqual([]);
  });
});
