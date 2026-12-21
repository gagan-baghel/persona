// Regression for the ARK P2 race on PR #34522: a task push invalidated only "/todos" in-flight GETs, so a dedupe-shared
// "/tasks/.../deliverables" read could reuse a hub 409 produced by the changed updated_at and swallow the refresh.
// todosPushed() must detach "/tasks" reads too, so the next read opens a fresh request even while the old one is pending.
// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "./api";
import { reset, todosPushed } from "./store";

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function jsonResponse(body: unknown, init?: ResponseInit) {
  return new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" }, ...init });
}

beforeEach(() => {
  vi.stubGlobal("location", { protocol: "http:", host: "hub", href: "http://hub/" });
  vi.stubGlobal("localStorage", {
    getItem: () => null,
    setItem: () => {},
    removeItem: () => {},
  });
});

afterEach(async () => {
  reset();
  // Let the lazy todo-pushes import settle so its epoch guard sees the reset epoch.
  await new Promise((resolve) => setTimeout(resolve, 0));
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("todosPushed invalidates migrated /tasks reads", () => {
  it("detaches an in-flight deduped /tasks sub-resource GET so the refresh issues a new request", async () => {
    const first = deferred<Response>();
    const second = deferred<Response>();
    const fetchMock = vi.fn((url: string) => {
      const path = new URL(url, "http://hub").pathname;
      if (path.endsWith("/tasks/t1/deliverables")) {
        return fetchMock.mock.calls.filter(([u]) => new URL(String(u), "http://hub").pathname.endsWith("/tasks/t1/deliverables")).length === 1
          ? first.promise
          : second.promise;
      }
      return Promise.resolve(jsonResponse({}));
    });
    vi.stubGlobal("fetch", fetchMock);

    const headers = { "X-Persona-Manager": "release-manager" };
    // Two concurrent callers coalesce into one shared in-flight GET (the dedupe entry the race reuses).
    const readA = api<{ sources?: unknown[] }>("/tasks/t1/deliverables", { headers });
    const readB = api<{ sources?: unknown[] }>("/tasks/t1/deliverables", { headers });
    expect(fetchMock).toHaveBeenCalledTimes(1);

    // The task-changed push arrives while the deliverables read is still in flight.
    todosPushed();

    // The re-fetch after updated_at changed must not reuse the old dedupe entry.
    const readC = api<{ sources?: unknown[] }>("/tasks/t1/deliverables", { headers });
    expect(fetchMock).toHaveBeenCalledTimes(2);

    first.resolve(jsonResponse({ sources: [{ id: "old" }] }));
    second.resolve(jsonResponse({ sources: [{ id: "new" }] }));
    await expect(readA).resolves.toEqual({ sources: [{ id: "old" }] });
    await expect(readB).resolves.toEqual({ sources: [{ id: "old" }] });
    await expect(readC).resolves.toEqual({ sources: [{ id: "new" }] });
  });

  it("does not reuse a push-era 409 from the old /tasks request for the post-push refresh", async () => {
    const oldRequest = deferred<Response>();
    const fetchMock = vi.fn((url: string) => {
      const path = new URL(url, "http://hub").pathname;
      if (!path.endsWith("/tasks/t1/deliverables")) return Promise.resolve(jsonResponse({}));
      const n = fetchMock.mock.calls.filter(([u]) => new URL(String(u), "http://hub").pathname.endsWith("/tasks/t1/deliverables")).length;
      return n === 1 ? oldRequest.promise : Promise.resolve(jsonResponse({ sources: [] }));
    });
    vi.stubGlobal("fetch", fetchMock);

    const stale = api("/tasks/t1/deliverables");
    expect(fetchMock).toHaveBeenCalledTimes(1);
    todosPushed();
    const refreshed = api<{ sources: unknown[] }>("/tasks/t1/deliverables");
    expect(fetchMock).toHaveBeenCalledTimes(2);

    oldRequest.resolve(jsonResponse({ error: "task changed" }, { status: 409 }));
    await expect(stale).rejects.toMatchObject({ status: 409 });
    await expect(refreshed).resolves.toEqual({ sources: [] });
  });
});
