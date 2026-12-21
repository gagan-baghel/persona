// @vitest-environment jsdom
// #35662: the IndexedDB page cache is written when the browser is idle, not in the task that switches chats.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { FeedCache } from "./feed-cache";

const idb = vi.hoisted(() => ({
  prepared: [] as string[],
  written: [] as string[],
  writeHook: undefined as ((page: FeedCache, current: () => boolean) => Promise<boolean>) | undefined,
}));
vi.mock("./feed-cache-idb", () => ({
  prepareFeedCachePage: (_scope: string, page: FeedCache) => {
    idb.prepared.push(`${page.sessionID}@${page.rev}`);
    return page;
  },
  writePreparedFeedCachePage: async (_scope: string, page: FeedCache, current: () => boolean = () => true) => {
    if (idb.writeHook) return idb.writeHook(page, current);
    if (!current()) return false;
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
  idb.writeHook = undefined;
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

  it("fences an in-flight write when the page is deleted, discarded, or cleared before commit", async () => {
    const scope = cache.feedCacheScope()!;
    const pending: { page: FeedCache; current: () => boolean; finish: () => void }[] = [];
    idb.writeHook = (p, current) => new Promise<boolean>((resolve) => {
      pending.push({
        page: p,
        current,
        finish: () => {
          if (!current()) { resolve(false); return; }
          idb.written.push(`${p.sessionID}@${p.rev}`);
          resolve(true);
        },
      });
    });

    const first = sync.writeCachedFeedPage(scope, page("a", 1));
    idle.shift()?.();
    await settle();
    expect(pending).toHaveLength(1);

    await sync.deleteCachedPage(scope, "machine-demo", "a");
    expect(pending[0].current()).toBe(false);
    pending.shift()!.finish();
    await expect(first).resolves.toBe(false);
    expect(idb.written).toEqual([]);

    // Same for whole-scope discardFeedCacheSync (e.g. malformed localStorage record).
    const second = sync.writeCachedFeedPage(scope, page("b", 1));
    idle.shift()?.();
    await settle();
    expect(pending).toHaveLength(1);

    await sync.discardFeedCacheSync(scope, null);
    expect(pending[0].current()).toBe(false);
    pending.shift()!.finish();
    await expect(second).resolves.toBe(false);
    expect(idb.written).toEqual([]);
  });

  it("fences an in-flight write when a newer write for the same session supersedes it", async () => {
    const scope = cache.feedCacheScope()!;
    let releaseOlder: (() => void) | undefined;
    let olderCurrent: (() => boolean) | undefined;
    idb.writeHook = (p, current) => {
      if (p.rev === 1) {
        olderCurrent = current;
        return new Promise<boolean>((resolve) => {
          releaseOlder = () => {
            if (!current()) { resolve(false); return; }
            idb.written.push(`${p.sessionID}@${p.rev}`);
            resolve(true);
          };
        });
      }
      if (!current()) return Promise.resolve(false);
      idb.written.push(`${p.sessionID}@${p.rev}`);
      return Promise.resolve(true);
    };

    const older = sync.writeCachedFeedPage(scope, page("a", 1));
    idle.shift()?.();
    await settle();
    expect(releaseOlder).toBeDefined();

    // A newer page for the same session arrives and flushes while rev 1 is still in flight.
    const newer = sync.writeCachedFeedPage(scope, page("a", 2));
    sync.flushQueuedWrites();
    await expect(newer).resolves.toBe(true);
    expect(idb.written).toEqual(["a@2"]);

    // When the older write finally resumes, its fence must reject it instead of overwriting rev 2.
    expect(olderCurrent?.()).toBe(false);
    releaseOlder?.();
    await expect(older).resolves.toBe(false);
    expect(idb.written).toEqual(["a@2"]);
  });
});
