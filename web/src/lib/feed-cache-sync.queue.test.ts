// @vitest-environment jsdom
// #35662: the IndexedDB page cache is written when the browser is idle, not in the task that switches chats.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { FeedCache } from "./feed-cache";

const idb = vi.hoisted(() => ({
  prepared: [] as string[],
  written: [] as string[],
}));
vi.mock("./feed-cache-idb", () => ({
  prepareFeedCachePage: (_scope: string, page: FeedCache) => {
    idb.prepared.push(`${page.sessionID}@${page.rev}`);
    return page;
  },
  writePreparedFeedCachePage: async (_scope: string, page: FeedCache) => {
    idb.written.push(`${page.sessionID}@${page.rev}`);
    return true;
  },
  clearFeedCacheIDB: async () => {},
  deleteFeedCachePage: async () => {},
  deleteFeedCacheScope: async () => {},
  deleteFeedCacheConversation: async () => {},
}));

let cache: typeof import("./feed-cache");
let sync: typeof import("./feed-cache-sync");
let idle: (() => void)[];

beforeEach(async () => {
  vi.resetModules();
  idb.prepared = [];
  idb.written = [];
  idle = [];
  vi.stubGlobal("indexedDB", {});
  vi.stubGlobal("requestIdleCallback", (run: () => void) => { idle.push(run); return idle.length; });
  localStorage.setItem("persona.token", "token-demo");
  localStorage.setItem("persona.tokenId", "device-demo");
  cache = await import("./feed-cache");
  sync = await import("./feed-cache-sync");
});

afterEach(() => {
  localStorage.clear();
  vi.unstubAllGlobals();
});

const page = (sessionID: string, rev: number): FeedCache => ({
  machineID: "machine-demo", sessionID, items: [{ id: `${sessionID}-${rev}`, seq: rev, role: "assistant", kind: "text", text: `rev ${rev}` }],
  hasMore: false, clearFloorSeq: 0, coveredSeq: rev, rev, updatedAt: 1000 + rev,
});
const settle = () => new Promise((resolve) => setTimeout(resolve, 0));
const runIdle = async () => {
  const run = idle.shift();
  run?.();
  await settle();
  await settle();
};

describe("queued IndexedDB page writes", () => {
  it("does no IndexedDB work in the switch, and the caller's memory page answers at once", async () => {
    const scope = cache.feedCacheScope()!;
    cache.writeMemoryPage(scope, page("left", 1)); // useTranscript's save, before it asks for the IndexedDB write
    const written = sync.writeCachedFeedPage(scope, page("left", 1));
    await settle();
    expect(idb.prepared).toEqual([]);
    expect(cache.readMemoryPage(scope, "machine-demo", "left")?.rev).toBe(1);
    await runIdle();
    expect(idb.written).toEqual(["left@1"]);
    await expect(written).resolves.toBe(true);
  });

  it("keeps only each session's latest page and writes one session per idle callback", async () => {
    const scope = cache.feedCacheScope()!;
    const first = sync.writeCachedFeedPage(scope, page("a", 1));
    void sync.writeCachedFeedPage(scope, page("b", 1));
    const latest = sync.writeCachedFeedPage(scope, page("a", 2));
    void sync.writeCachedFeedPage(scope, page("c", 1));
    await settle();
    expect(idb.prepared).toEqual([]);
    await runIdle();
    expect(idb.prepared).toEqual(["a@2"]);
    await expect(first).resolves.toBe(true);
    await expect(latest).resolves.toBe(true);
    await runIdle();
    expect(idb.prepared).toEqual(["a@2", "b@1"]);
    await runIdle();
    expect(idb.prepared).toEqual(["a@2", "b@1", "c@1"]);
    expect(idle).toHaveLength(0);
  });

  it("writes everything still queued when the page is hidden", async () => {
    const scope = cache.feedCacheScope()!;
    void sync.writeCachedFeedPage(scope, page("a", 1));
    void sync.writeCachedFeedPage(scope, page("b", 1));
    Object.defineProperty(document, "visibilityState", { configurable: true, get: () => "hidden" });
    document.dispatchEvent(new Event("visibilitychange"));
    await settle();
    await settle();
    expect(idb.written.sort()).toEqual(["a@1", "b@1"]);
    Reflect.deleteProperty(document, "visibilityState");
    void sync.writeCachedFeedPage(scope, page("c", 1));
    dispatchEvent(new Event("pagehide"));
    await settle();
    await settle();
    expect(idb.written).toContain("c@1");
  });

  it("does not write back a page removed while its write waited", async () => {
    const scope = cache.feedCacheScope()!;
    const queued = sync.writeCachedFeedPage(scope, page("a", 1));
    await sync.deleteCachedPage(scope, "machine-demo", "a");
    await expect(queued).resolves.toBe(false);
    while (idle.length) await runIdle();
    expect(idb.prepared).toEqual([]);
  });
});
