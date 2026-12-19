// @vitest-environment jsdom
import fs from "node:fs";
import { createRequire } from "node:module";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { IDBFactory } from "fake-indexeddb";
import { afterEach, describe, expect, it, vi } from "vitest";

const require = createRequire(import.meta.url);
const { JSDOM } = require("jsdom") as {
  JSDOM: new (html: string, opts?: { url?: string }) => { window: Window & typeof globalThis };
};

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "../../..");
const RUNTIME_SRC_PATH = path.join(REPO_ROOT, "server/internal/pageruntime/runtime.js");
const RUNTIME_MIN_PATH = path.join(REPO_ROOT, "server/internal/pageruntime/runtime.min.js");
const BUILD_SCRIPT_PATH = path.join(REPO_ROOT, "scripts/gen/page_runtime.mjs");
const LOCALES_ROOT = path.join(REPO_ROOT, "server/internal/i18n/locales");

const { initPageRuntime } = (await import(pathToFileURL(RUNTIME_SRC_PATH).href)) as {
  initPageRuntime: (win: Window & typeof globalThis, cfg: Record<string, unknown>) => void;
};
const { buildPageRuntime } = (await import(pathToFileURL(BUILD_SCRIPT_PATH).href)) as {
  buildPageRuntime: (source?: string) => Promise<string>;
};

function loadLocaleTuples(): Record<string, [string, string, string]> {
  const out: Record<string, [string, string, string]> = {};
  for (const lang of ["en", "zh-Hans", "ja"]) {
    const raw = JSON.parse(fs.readFileSync(path.join(LOCALES_ROOT, lang, "pageruntime.json"), "utf8")) as {
      owner_sign_in: string;
      public_write_notice: string;
      storage_unavailable: string;
    };
    out[lang] = [raw.owner_sign_in, raw.public_write_notice, raw.storage_unavailable];
  }
  return out;
}

const LOCALE_TUPLES = loadLocaleTuples();

type MockCacheEntry = Map<string, Response>;
class FakeCache {
  private readonly store: MockCacheEntry;
  constructor(store: MockCacheEntry) { this.store = store; }
  async put(req: string, res: Response) { this.store.set(req, res); }
  async match(req: string) { return this.store.get(req); }
}
class FakeCacheStorage {
  readonly backing = new Map<string, MockCacheEntry>();
  async open(name: string) {
    let m = this.backing.get(name);
    if (!m) { m = new Map(); this.backing.set(name, m); }
    return new FakeCache(m);
  }
  async has(name: string) { return this.backing.has(name); }
  async delete(name: string) { return this.backing.delete(name); }
  async keys() { return [...this.backing.keys()]; }
  async match(req: string, opts?: { cacheName?: string }) {
    if (opts?.cacheName !== undefined) {
      const m = this.backing.get(opts.cacheName);
      return m ? m.get(req) : undefined;
    }
    for (const m of this.backing.values()) {
      const hit = m.get(req);
      if (hit !== undefined) return hit;
    }
    return undefined;
  }
}

interface TestEnvOptions {
  ns?: string;
  base?: string;
  preview?: boolean;
  html?: string;
  url?: string;
  language?: string;
  languages?: string[];
  sharedLS?: Storage;
  sharedSS?: Storage;
  sharedIDB?: IDBFactory;
  sharedCaches?: FakeCacheStorage;
  fetch?: typeof fetch;
  useMinified?: boolean;
}

interface PersonaStorageAPI {
  readonly ready: Promise<{ mode: string; canWriteMine: boolean; canWritePublic: boolean; canAppend: boolean }>;
  readonly mode: string;
  signIn(opts?: { returnTo?: string }): void;
  signOut(): Promise<void>;
  get(scope: string, key: string): Promise<Record<string, unknown> | null>;
  getMany(scope: string, keys: string[]): Promise<Record<string, Record<string, unknown>>>;
  set<T = unknown>(scope: string, key: string, value: T, opts?: { ifMatch?: number }): Promise<Record<string, unknown>>;
  delete(scope: string, key: string, opts?: { ifMatch?: number }): Promise<{ deleted: boolean }>;
  append<T = unknown>(scope: string, value: T, opts?: { prefix?: string }): Promise<Record<string, unknown>>;
  list(scope: string, opts?: Record<string, unknown>): Promise<{ items: Array<Record<string, unknown>>; nextCursor: string | null }>;
  quota(): Promise<{ usedBytes: number; maxBytes: number; usedKeys: number; maxKeys: number; maxValueBytes: number }>;
  onAuthChange(fn: (info: { mode: string }) => void): () => void;
}

function createMockResponse(status: number, body: unknown, headers: Record<string, string> = {}): Response {
  const hdrs = new Headers({ "content-type": "application/json", ...headers });
  const ok = status >= 200 && status < 300;
  return {
    ok,
    status,
    headers: hdrs,
    async json() {
      if (typeof body === "string") return JSON.parse(body);
      return body;
    },
    async text() {
      return typeof body === "string" ? body : JSON.stringify(body);
    },
  } as unknown as Response;
}

function createPageEnv(opts: TestEnvOptions = {}) {
  const dom = new JSDOM(opts.html ?? "<!doctype html><html><head></head><body></body></html>", {
    url: opts.url ?? "https://pages.example.com/s/tokA/app.html?tab=1#top",
  });
  const win = dom.window as Window & typeof globalThis & { persona?: { storage: PersonaStorageAPI } };

  // Allow sharing underlying browser storage across two simulated pages on the same origin.
  const rawLS = opts.sharedLS ?? win.localStorage;
  const rawSS = opts.sharedSS ?? win.sessionStorage;
  if (opts.sharedLS) {
    Object.defineProperty(win, "localStorage", { configurable: true, enumerable: true, get: () => rawLS });
  }
  if (opts.sharedSS) {
    Object.defineProperty(win, "sessionStorage", { configurable: true, enumerable: true, get: () => rawSS });
  }
  const rawIDB = opts.sharedIDB ?? new IDBFactory();
  Object.defineProperty(win, "indexedDB", { configurable: true, enumerable: true, get: () => rawIDB });
  Object.defineProperty(win, "IDBFactory", { configurable: true, value: IDBFactory });

  const rawCaches = opts.sharedCaches ?? new FakeCacheStorage();
  Object.defineProperty(win, "caches", { configurable: true, enumerable: true, get: () => rawCaches });

  if (opts.language || opts.languages) {
    Object.defineProperty(win.navigator, "language", { configurable: true, value: opts.language ?? opts.languages?.[0] ?? "en-US" });
    Object.defineProperty(win.navigator, "languages", { configurable: true, value: opts.languages ?? [opts.language ?? "en-US"] });
  }

  const assignedURLs: string[] = [];
  const parsedURL = new URL(opts.url ?? "https://pages.example.com/s/tokA/app.html?tab=1#top");
  const mockLocation = {
    pathname: parsedURL.pathname,
    search: parsedURL.search,
    hash: parsedURL.hash,
    href: parsedURL.href,
    assign(u: string) { assignedURLs.push(u); },
  };
  const testWin = new Proxy(win, {
    get(target, prop) {
      if (prop === "location") return mockLocation;
      const v = Reflect.get(target, prop, target);
      return typeof v === "function" && prop !== "Storage" && prop !== "StorageEvent" && prop !== "IDBFactory" && prop !== "TextEncoder"
        ? v.bind(target)
        : v;
    },
    set(target, prop, value) {
      return Reflect.set(target, prop, value, target);
    },
  }) as unknown as Window & typeof globalThis;

  if (opts.fetch) {
    win.fetch = opts.fetch;
  }

  const cfg = {
    n: opts.ns ?? "aaaaaaaaaaaa",
    b: opts.base ?? "/s/tokA/",
    p: Boolean(opts.preview),
    t: LOCALE_TUPLES,
  };

  if (opts.useMinified) {
    const minCode = fs.readFileSync(RUNTIME_MIN_PATH, "utf8");
    const run = new Function("W", "C", `${minCode}(W,C);`);
    run(testWin, cfg);
  } else {
    initPageRuntime(testWin, cfg);
  }

  return {
    dom,
    win,
    rawLS,
    rawSS,
    rawIDB,
    rawCaches,
    assignedURLs,
    storage: () => (win.persona as { storage: PersonaStorageAPI }).storage,
  };
}

function idbPutAndGet(idb: IDBFactory, dbName: string, key: string, value: string): Promise<string | undefined> {
  return new Promise((resolve, reject) => {
    const req = idb.open(dbName, 1);
    req.onupgradeneeded = () => {
      const db = req.result;
      if (!db.objectStoreNames.contains("kv")) db.createObjectStore("kv");
    };
    req.onerror = () => reject(req.error);
    req.onsuccess = () => {
      const db = req.result;
      const tx = db.transaction("kv", "readwrite");
      tx.objectStore("kv").put(value, key);
      tx.oncomplete = () => {
        const tx2 = db.transaction("kv", "readonly");
        const g = tx2.objectStore("kv").get(key);
        g.onsuccess = () => { db.close(); resolve(g.result as string | undefined); };
        g.onerror = () => { db.close(); reject(g.error); };
      };
      tx.onerror = () => { db.close(); reject(tx.error); };
    };
  });
}

function idbGet(idb: IDBFactory, dbName: string, key: string): Promise<string | undefined> {
  return new Promise((resolve, reject) => {
    const req = idb.open(dbName);
    req.onerror = () => reject(req.error);
    req.onsuccess = () => {
      const db = req.result;
      if (!db.objectStoreNames.contains("kv")) { db.close(); resolve(undefined); return; }
      const tx = db.transaction("kv", "readonly");
      const g = tx.objectStore("kv").get(key);
      g.onsuccess = () => { db.close(); resolve(g.result as string | undefined); };
      g.onerror = () => { db.close(); reject(g.error); };
    };
  });
}

function idbDelete(idb: IDBFactory, dbName: string): Promise<void> {
  return new Promise((resolve, reject) => {
    const req = idb.deleteDatabase(dbName);
    req.onsuccess = () => resolve();
    req.onerror = () => reject(req.error);
  });
}

afterEach(() => {
  vi.useRealTimers();
});

describe("page runtime build artifact", () => {
  it("keeps runtime.min.js in sync with runtime.js and safe for inline <script>", async () => {
    const built = await buildPageRuntime();
    const committed = fs.readFileSync(RUNTIME_MIN_PATH, "utf8");
    expect(committed).toBe(built);
    expect(Buffer.byteLength(committed, "utf8")).toBeGreaterThan(1000);
    expect(committed.toLowerCase()).not.toContain("</script");
    expect(committed).not.toContain("<!--");
  });
});

describe("browser storage prefix wrappers (Design section 2)", () => {
  it.each([false, true])("isolates localStorage and sessionStorage across sibling pages (minified=%s)", (useMinified) => {
    const host = new JSDOM("<!doctype html><html></html>", { url: "https://pages.example.com/" });
    const sharedLS = host.window.localStorage;
    const sharedSS = host.window.sessionStorage;
    sharedLS.setItem("unprefixed_foreign", "keep");

    const pageA = createPageEnv({ ns: "111111111111", sharedLS, sharedSS, useMinified });
    const pageB = createPageEnv({ ns: "222222222222", sharedLS, sharedSS, useMinified });

    // instanceof Storage & toStringTag
    expect(pageA.win.localStorage instanceof host.window.Storage).toBe(true);
    expect(pageA.win.sessionStorage instanceof host.window.Storage).toBe(true);
    expect(Object.prototype.toString.call(pageA.win.localStorage)).toBe("[object Storage]");

    // getItem / setItem / removeItem & raw prefix format
    pageA.win.localStorage.setItem("todos", "A1");
    pageB.win.localStorage.setItem("todos", "B1");
    expect(pageA.win.localStorage.getItem("todos")).toBe("A1");
    expect(pageB.win.localStorage.getItem("todos")).toBe("B1");
    expect(sharedLS.getItem("pg.111111111111.todos")).toBe("A1");
    expect(sharedLS.getItem("pg.222222222222.todos")).toBe("B1");
    expect(pageA.win.localStorage.getItem("missing")).toBeNull();

    // Property access, numeric coercion, in operator, length, key(i), Object.keys, Object.entries, hasOwn
    const lsA = pageA.win.localStorage as unknown as Record<string, unknown>;
    const lsB = pageB.win.localStorage as unknown as Record<string, unknown>;
    lsA.count = 42;
    lsB.onlyB = "secret";
    expect(lsA.count).toBe("42");
    expect(lsA.onlyB).toBeUndefined();
    expect("todos" in pageA.win.localStorage).toBe(true);
    expect("count" in pageA.win.localStorage).toBe(true);
    expect("onlyB" in pageA.win.localStorage).toBe(false);
    expect("unprefixed_foreign" in pageA.win.localStorage).toBe(false);
    expect("getItem" in pageA.win.localStorage).toBe(true);
    expect(Object.hasOwn(pageA.win.localStorage, "todos")).toBe(true);
    expect(Object.hasOwn(pageA.win.localStorage, "onlyB")).toBe(false);
    expect(Object.prototype.hasOwnProperty.call(pageA.win.localStorage, "count")).toBe(true);
    expect(pageA.win.localStorage.length).toBe(2);
    expect([pageA.win.localStorage.key(0), pageA.win.localStorage.key(1)].sort()).toEqual(["count", "todos"]);
    expect(pageA.win.localStorage.key(2)).toBeNull();
    expect(pageA.win.localStorage.key(-1)).toBeNull();
    expect(Object.keys(pageA.win.localStorage).sort()).toEqual(["count", "todos"]);
    expect(Object.entries(pageA.win.localStorage).sort()).toEqual([["count", "42"], ["todos", "A1"]]);

    // delete property & removeItem
    delete lsA.count;
    expect(pageA.win.localStorage.getItem("count")).toBeNull();
    expect(pageA.win.localStorage.length).toBe(1);
    pageA.win.localStorage.setItem("extra", "x");
    pageA.win.localStorage.removeItem("extra");
    expect(pageA.win.localStorage.getItem("extra")).toBeNull();

    // clear() clears ONLY this page
    pageA.win.localStorage.clear();
    expect(pageA.win.localStorage.length).toBe(0);
    expect(Object.keys(pageA.win.localStorage)).toEqual([]);
    expect(pageB.win.localStorage.getItem("todos")).toBe("B1");
    expect(pageB.win.localStorage.getItem("onlyB")).toBe("secret");
    expect(pageB.win.localStorage.length).toBe(2);
    expect(sharedLS.getItem("unprefixed_foreign")).toBe("keep");

    // sessionStorage isolation + clear()
    pageA.win.sessionStorage.setItem("draft", "sA");
    pageB.win.sessionStorage.setItem("draft", "sB");
    expect(pageA.win.sessionStorage.getItem("draft")).toBe("sA");
    expect(pageB.win.sessionStorage.getItem("draft")).toBe("sB");
    pageA.win.sessionStorage.clear();
    expect(pageA.win.sessionStorage.length).toBe(0);
    expect(pageB.win.sessionStorage.getItem("draft")).toBe("sB");

    // Missing required arguments throw TypeError
    expect(() => (pageA.win.localStorage.getItem as unknown as () => void)()).toThrow(TypeError);
    expect(() => (pageA.win.localStorage.setItem as unknown as (k: string) => void)("k")).toThrow(TypeError);
    expect(() => (pageA.win.localStorage.removeItem as unknown as () => void)()).toThrow(TypeError);
    expect(() => (pageA.win.localStorage.key as unknown as () => void)()).toThrow(TypeError);
  });

  it("routes preview localStorage onto sessionStorage without colliding with preview sessionStorage or published localStorage", () => {
    const host = new JSDOM("<!doctype html><html></html>", { url: "https://pages.example.com/" });
    const sharedLS = host.window.localStorage;
    const sharedSS = host.window.sessionStorage;

    const published = createPageEnv({ ns: "aaaaaaaaaaaa", sharedLS, sharedSS, preview: false });
    const preview = createPageEnv({ ns: "bbbbbbbbbbbb", base: "/p/prev1/", sharedLS, sharedSS, preview: true });

    published.win.localStorage.setItem("state", "live");
    preview.win.localStorage.setItem("state", "preview-ls");
    preview.win.sessionStorage.setItem("state", "preview-ss");

    expect(preview.win.localStorage.getItem("state")).toBe("preview-ls");
    expect(preview.win.sessionStorage.getItem("state")).toBe("preview-ss");
    expect(published.win.localStorage.getItem("state")).toBe("live");
    // Preview never wrote to native localStorage:
    expect(sharedLS.length).toBe(1);
    expect(sharedLS.key(0)).toBe("pg.aaaaaaaaaaaa.state");
    // Preview wrote under sessionStorage with separate ls/ss sub-prefixes:
    expect(sharedSS.getItem("pg.bbbbbbbbbbbb.ls.state")).toBe("preview-ls");
    expect(sharedSS.getItem("pg.bbbbbbbbbbbb.ss.state")).toBe("preview-ss");

    preview.win.localStorage.clear();
    expect(preview.win.localStorage.length).toBe(0);
    expect(preview.win.sessionStorage.getItem("state")).toBe("preview-ss");
    expect(published.win.localStorage.getItem("state")).toBe("live");
  });

  it("filters storage events in capture phase and strips only this page's prefix", () => {
    const env = createPageEnv({ ns: "111111111111" });
    const received: Array<{ key: string | null; oldValue: string | null; newValue: string | null; areaMatch: boolean }> = [];
    env.win.addEventListener("storage", (ev) => {
      const se = ev as StorageEvent;
      received.push({
        key: se.key,
        oldValue: se.oldValue,
        newValue: se.newValue,
        areaMatch: se.storageArea === env.win.localStorage,
      });
    });

    // Foreign page key -> suppressed
    env.win.dispatchEvent(new env.win.StorageEvent("storage", {
      key: "pg.222222222222.todos",
      oldValue: null,
      newValue: "B",
      storageArea: env.rawLS,
    }));
    // Unprefixed key -> suppressed
    env.win.dispatchEvent(new env.win.StorageEvent("storage", {
      key: "todos",
      oldValue: null,
      newValue: "raw",
      storageArea: env.rawLS,
    }));
    // Null key (raw clear) -> suppressed
    env.win.dispatchEvent(new env.win.StorageEvent("storage", {
      key: null,
      storageArea: env.rawLS,
    }));
    // Own page key -> re-dispatched stripped
    env.win.dispatchEvent(new env.win.StorageEvent("storage", {
      key: "pg.111111111111.todos",
      oldValue: "old",
      newValue: "new",
      url: "https://pages.example.com/s/tokA/",
      storageArea: env.rawLS,
    }));

    expect(received).toEqual([
      { key: "todos", oldValue: "old", newValue: "new", areaMatch: true },
    ]);

    // Preview suppresses published localStorage events:
    const prev = createPageEnv({ ns: "333333333333", preview: true });
    const prevEvents: Array<string | null> = [];
    prev.win.addEventListener("storage", (ev) => prevEvents.push((ev as StorageEvent).key));
    prev.win.dispatchEvent(new prev.win.StorageEvent("storage", {
      key: "pg.333333333333.ls.k",
      newValue: "from-ls",
      storageArea: prev.rawLS,
    }));
    expect(prevEvents).toEqual([]);
  });

  it("prefixes IndexedDB open, deleteDatabase, and databases() across sibling pages", async () => {
    const sharedIDB = new IDBFactory();
    const pageA = createPageEnv({ ns: "aaaaaaaaaaaa", sharedIDB });
    const pageB = createPageEnv({ ns: "bbbbbbbbbbbb", sharedIDB });

    expect(pageA.win.indexedDB instanceof IDBFactory).toBe(true);
    expect(pageA.win.indexedDB.cmp(1, 2)).toBe(-1);

    expect(await idbPutAndGet(pageA.win.indexedDB, "app", "k", "from-A")).toBe("from-A");
    expect(await idbPutAndGet(pageB.win.indexedDB, "app", "k", "from-B")).toBe("from-B");

    // Re-open without explicit version argument:
    expect(await idbGet(pageA.win.indexedDB, "app", "k")).toBe("from-A");
    expect(await idbGet(pageB.win.indexedDB, "app", "k")).toBe("from-B");

    // databases() lists only each page's unprefixed database names:
    const dbsA = await pageA.win.indexedDB.databases();
    const dbsB = await pageB.win.indexedDB.databases();
    expect(dbsA.map((d) => d.name)).toEqual(["app"]);
    expect(dbsB.map((d) => d.name)).toEqual(["app"]);
    const rawNames = (await sharedIDB.databases()).map((d) => d.name).sort();
    expect(rawNames).toEqual(["pg.aaaaaaaaaaaa.app", "pg.bbbbbbbbbbbb.app"]);

    // deleteDatabase() deletes only page A's database:
    await idbDelete(pageA.win.indexedDB, "app");
    expect((await pageA.win.indexedDB.databases()).map((d) => d.name)).toEqual([]);
    expect((await pageB.win.indexedDB.databases()).map((d) => d.name)).toEqual(["app"]);
    expect(await idbGet(pageB.win.indexedDB, "app", "k")).toBe("from-B");
  });

  it("prefixes Cache API open, has, delete, keys, and match across sibling pages", async () => {
    const sharedCaches = new FakeCacheStorage();
    const pageA = createPageEnv({ ns: "aaaaaaaaaaaa", sharedCaches });
    const pageB = createPageEnv({ ns: "bbbbbbbbbbbb", sharedCaches });

    const cA = await pageA.win.caches.open("v1");
    const cB = await pageB.win.caches.open("v1");
    await cA.put("/data.json", createMockResponse(200, { from: "A" }));
    await cB.put("/data.json", createMockResponse(200, { from: "B" }));

    expect(await pageA.win.caches.has("v1")).toBe(true);
    expect(await pageA.win.caches.keys()).toEqual(["v1"]);
    expect(await pageB.win.caches.keys()).toEqual(["v1"]);
    expect([...sharedCaches.backing.keys()].sort()).toEqual(["pg.aaaaaaaaaaaa.v1", "pg.bbbbbbbbbbbb.v1"]);

    const hitA = await pageA.win.caches.match("/data.json");
    const hitB = await pageB.win.caches.match("/data.json", { cacheName: "v1" });
    expect(await hitA?.json()).toEqual({ from: "A" });
    expect(await hitB?.json()).toEqual({ from: "B" });

    expect(await pageA.win.caches.delete("v1")).toBe(true);
    expect(await pageA.win.caches.has("v1")).toBe(false);
    expect(await pageB.win.caches.has("v1")).toBe(true);
    expect(await pageA.win.caches.match("/data.json")).toBeUndefined();
    expect(await (await pageB.win.caches.match("/data.json"))?.json()).toEqual({ from: "B" });
  });
});

describe("window.persona.storage API (Design sections 4.2 & 4.3)", () => {
  it("does not fetch _session or mount sign-in UI if page never touches persona.storage", () => {
    const fetchSpy = vi.fn();
    const env = createPageEnv({ fetch: fetchSpy as unknown as typeof fetch });
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(env.win.document.body.children.length).toBe(0);
  });

  it("queues calls before ready resolves and enforces local OWNER_REQUIRED for visitors", async () => {
    let resolveSession!: (r: Response) => void;
    const calls: Array<{ url: string; method: string; headers: Record<string, string> }> = [];
    const fetchMock = vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      const headers = (init?.headers ?? {}) as Record<string, string>;
      calls.push({ url, method, headers });
      if (url.endsWith("__state/_session")) {
        return new Promise<Response>((r) => { resolveSession = r; });
      }
      if (url.includes("__state/public-read/item?key=pub")) {
        return Promise.resolve(createMockResponse(200, {
          key: "pub", scope: "public-read", value: { ok: true }, rev: 2, bytes: 11, updated_at: "2026-12-09T00:00:00Z",
        }));
      }
      return Promise.reject(new Error(`unexpected fetch: ${method} ${url}`));
    });

    const env = createPageEnv({ fetch: fetchMock as unknown as typeof fetch });
    const st = env.storage();
    expect(st.mode).toBe("initializing");

    const authEvents: string[] = [];
    const unsub = st.onAuthChange((info) => authEvents.push(info.mode));

    // Fire multiple operations BEFORE _session finishes:
    const pPub = st.get("public-read", "pub");
    const pMine = st.get("mine", "secret");
    const pWrite = st.set("public-read", "pub", { x: 1 });
    const pDel = st.delete("public-read", "pub");
    const pQuota = st.quota();

    // Only the single deduplicated _session request should have been dispatched so far:
    expect(calls).toHaveLength(1);
    expect(calls[0].url).toBe("/s/tokA/__state/_session");
    expect(calls[0].headers["X-Persona-State"]).toBe("1");

    // Settle _session as visitor:
    resolveSession(createMockResponse(200, { mode: "visitor", canWriteMine: false, canWritePublic: false }));

    const readyInfo = await st.ready;
    expect(readyInfo).toEqual({ mode: "visitor", canWriteMine: false, canWritePublic: false, canAppend: false });
    expect(st.mode).toBe("visitor");
    expect(authEvents).toEqual(["visitor"]);
    unsub();

    // Public read succeeds; all owner-only ops fail locally with OWNER_REQUIRED without extra fetches:
    expect(await pPub).toEqual({
      key: "pub", scope: "public-read", value: { ok: true }, rev: 2, bytes: 11, updatedAt: "2026-12-09T00:00:00Z",
    });
    await expect(pMine).rejects.toMatchObject({ name: "PersonaStorageError", code: "OWNER_REQUIRED" });
    await expect(pWrite).rejects.toMatchObject({ name: "PersonaStorageError", code: "OWNER_REQUIRED" });
    await expect(pDel).rejects.toMatchObject({ name: "PersonaStorageError", code: "OWNER_REQUIRED" });
    await expect(pQuota).rejects.toMatchObject({ name: "PersonaStorageError", code: "OWNER_REQUIRED" });

    // Only _session + public-read/item were fetched:
    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual([
      "GET /s/tokA/__state/_session",
      "GET /s/tokA/__state/public-read/item?key=pub",
    ]);
  });

  it("supports full owner CRUD, If-Match, getMany, list, quota, and snake/camel normalization", async () => {
    const requests: Array<{ url: string; method: string; headers: Record<string, string>; body?: string }> = [];
    const fetchMock = vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      const headers = (init?.headers ?? {}) as Record<string, string>;
      const body = typeof init?.body === "string" ? init.body : undefined;
      requests.push({ url, method, headers, body });

      if (url.endsWith("__state/_session")) {
        return Promise.resolve(createMockResponse(200, { mode: "owner", can_write_mine: true, can_write_public: true }));
      }
      if (method === "PUT" && url.includes("__state/mine/item?key=dir%2Fk%3A1")) {
        return Promise.resolve(createMockResponse(200, {
          key: "dir/k:1", scope: "mine", value: [1, 2], rev: 1, bytes: 5, updated_at: "2026-12-09T01:00:00Z",
        }));
      }
      if (method === "GET" && url.includes("__state/mine/item?key=absent")) {
        return Promise.resolve(createMockResponse(404, { code: "KEY_NOT_FOUND" }));
      }
      if (method === "POST" && url.endsWith("__state/mine/batch-get")) {
        return Promise.resolve(createMockResponse(200, {
          items: [{ key: "a", scope: "mine", value: 1, rev: 3, bytes: 1, updated_at: "2026-12-09T01:00:00Z" }],
        }));
      }
      if (method === "GET" && url.includes("__state/mine/list?")) {
        return Promise.resolve(createMockResponse(200, {
          items: [{ key: "dir/k:1", rev: 1, bytes: 5, updated_at: "2026-12-09T01:00:00Z", value: [1, 2] }],
          next_cursor: "cur2",
        }));
      }
      if (method === "DELETE" && url.includes("__state/mine/item?key=dir%2Fk%3A1")) {
        return Promise.resolve(createMockResponse(200, { deleted: true }));
      }
      if (method === "GET" && url.endsWith("__state/_quota")) {
        return Promise.resolve(createMockResponse(200, {
          used_bytes: 512, max_bytes: 10485760, used_keys: 2, max_keys: 5000, max_value_bytes: 262144,
        }));
      }
      return Promise.reject(new Error(`unexpected: ${method} ${url}`));
    });

    const env = createPageEnv({ fetch: fetchMock as unknown as typeof fetch, useMinified: true });
    const st = env.storage();

    const item = await st.set("mine", "dir/k:1", [1, 2], { ifMatch: 0 });
    expect(item).toEqual({
      key: "dir/k:1", scope: "mine", value: [1, 2], rev: 1, bytes: 5, updatedAt: "2026-12-09T01:00:00Z",
    });
    const putReq = requests.find((r) => r.method === "PUT")!;
    expect(putReq.headers["If-Match"]).toBe('"0"');
    expect(putReq.headers["X-Persona-State"]).toBe("1");
    expect(putReq.body).toBe('{"value":[1,2]}');

    expect(await st.get("mine", "absent")).toBeNull();
    expect(await st.getMany("mine", [])).toEqual({});
    expect(await st.getMany("mine", ["a", "b"])).toEqual({
      a: { key: "a", scope: "mine", value: 1, rev: 3, bytes: 1, updatedAt: "2026-12-09T01:00:00Z" },
    });

    const listed = await st.list("mine", { prefix: "dir/", limit: 25, cursor: "cur1", includeValues: true });
    expect(listed).toEqual({
      items: [{ key: "dir/k:1", rev: 1, bytes: 5, updatedAt: "2026-12-09T01:00:00Z", value: [1, 2] }],
      nextCursor: "cur2",
    });
    const listReq = requests.find((r) => r.url.includes("/list?"))!;
    expect(listReq.url).toContain("prefix=dir%2F");
    expect(listReq.url).toContain("limit=25");
    expect(listReq.url).toContain("cursor=cur1");
    expect(listReq.url).toContain("include_values=1");

    expect(await st.delete("mine", "dir/k:1", { ifMatch: 1 })).toEqual({ deleted: true });
    expect(requests.find((r) => r.method === "DELETE")!.headers["If-Match"]).toBe('"1"');

    expect(await st.quota()).toEqual({
      usedBytes: 512, maxBytes: 10485760, usedKeys: 2, maxKeys: 5000, maxValueBytes: 262144,
    });
  });

  it("lets anyone append to the opt-in guest-append scope, reads entries, and reports limit errors by code", async () => {
    const requests: Array<{ url: string; method: string; body?: string }> = [];
    const answers: Response[] = [];
    const fetchMock = vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      requests.push({ url, method, body: typeof init?.body === "string" ? init.body : undefined });
      if (url.endsWith("__state/_session")) {
        return Promise.resolve(createMockResponse(200, { mode: "visitor", canWriteMine: false, canWritePublic: false, canAppend: true }));
      }
      if (method === "GET" && url.includes("__state/guest-append/list?")) {
        return Promise.resolve(createMockResponse(200, {
          items: [{ key: "t1/1765000000000-aaaaaaaaaaaa", rev: 1, bytes: 13, updated_at: "2026-12-09T02:00:00Z", value: { text: "hi" }, by: "guest" }],
          next_cursor: null,
        }));
      }
      if (method === "POST" && url.endsWith("__state/guest-append/append")) {
        return Promise.resolve(answers.shift()!);
      }
      return Promise.reject(new Error(`unexpected: ${method} ${url}`));
    });
    const env = createPageEnv({ fetch: fetchMock as unknown as typeof fetch, useMinified: true });
    const st = env.storage();
    expect(await st.ready).toEqual({ mode: "visitor", canWriteMine: false, canWritePublic: false, canAppend: true });

    answers.push(createMockResponse(201, {
      key: "t1/1765000000000-aaaaaaaaaaaa", scope: "guest-append", value: { text: "hi" }, rev: 1, bytes: 13,
      updated_at: "2026-12-09T02:00:00Z", by: "guest",
    }));
    expect(await st.append("guest-append", { text: "hi" }, { prefix: "t1/" })).toEqual({
      key: "t1/1765000000000-aaaaaaaaaaaa", scope: "guest-append", value: { text: "hi" }, rev: 1, bytes: 13,
      updatedAt: "2026-12-09T02:00:00Z", by: "guest",
    });
    const post = requests.find((r) => r.method === "POST")!;
    expect(post.url).toBe("/s/tokA/__state/guest-append/append");
    expect(post.body).toBe('{"value":{"text":"hi"},"prefix":"t1/"}');

    // Visitors read entries; they cannot delete or set one, and bad input fails before any request.
    expect(await st.list("guest-append", { prefix: "t1/", includeValues: true })).toEqual({
      items: [{ key: "t1/1765000000000-aaaaaaaaaaaa", rev: 1, bytes: 13, updatedAt: "2026-12-09T02:00:00Z", value: { text: "hi" }, by: "guest" }],
      nextCursor: null,
    });
    const before = requests.length;
    await expect(st.delete("guest-append", "t1/1765000000000-aaaaaaaaaaaa")).rejects.toMatchObject({ code: "OWNER_REQUIRED" });
    await expect(st.set("guest-append", "k", 1)).rejects.toMatchObject({ code: "APPEND_ONLY" });
    await expect(st.append("mine", 1)).rejects.toMatchObject({ code: "INVALID_VALUE" });
    await expect(st.append("guest-append", 1, { prefix: "../up" })).rejects.toMatchObject({ code: "INVALID_KEY" });
    await expect(st.append("guest-append", "x".repeat(4096))).rejects.toMatchObject({ code: "VALUE_TOO_LARGE", status: 413 });
    expect(requests.length).toBe(before);

    // The hub's limit errors arrive as codes a page can show.
    answers.push(createMockResponse(429, { code: "RATE_LIMITED", error: "Too many requests.", retry_after: 7 }, { "retry-after": "7" }));
    await expect(st.append("guest-append", "again")).rejects.toMatchObject({ code: "RATE_LIMITED", retryAfter: 7, retryable: true, status: 429 });
    answers.push(createMockResponse(409, { code: "QUOTA_EXCEEDED", error: "No room left." }));
    await expect(st.append("guest-append", "full")).rejects.toMatchObject({ code: "QUOTA_EXCEEDED", retryable: false });
    answers.push(createMockResponse(413, { code: "VALUE_TOO_LARGE", error: "Too large.", max_value_bytes: 4096 }));
    await expect(st.append("guest-append", "big")).rejects.toMatchObject({ code: "VALUE_TOO_LARGE" });
    answers.push(createMockResponse(403, { code: "GUEST_APPEND_DISABLED", error: "Not accepting entries." }));
    await expect(st.append("guest-append", "closed")).rejects.toMatchObject({ code: "GUEST_APPEND_DISABLED", message: "Not accepting entries." });
    expect((await st.ready).canAppend).toBe(false);
  });

  it("handles signIn, signOut, mid-session revocation, and preview no-op auth", async () => {
    let revoked = false;
    const fetchMock = vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("__state/_session")) {
        return Promise.resolve(createMockResponse(200, { mode: "owner", canWriteMine: true, canWritePublic: true }));
      }
      if (url.endsWith("__persona/logout")) {
        expect(init?.method).toBe("POST");
        expect((init?.headers as Record<string, string>)["X-Persona-State"]).toBe("1");
        return Promise.resolve(createMockResponse(204, null));
      }
      if (revoked) {
        return Promise.resolve(createMockResponse(401, { code: "OWNER_REQUIRED", error: "Session revoked" }));
      }
      return Promise.resolve(createMockResponse(200, { key: "k", scope: "mine", value: 1, rev: 1, bytes: 1, updated_at: "2026-12-09T00:00:00Z" }));
    });

    const env = createPageEnv({ fetch: fetchMock as unknown as typeof fetch });
    const st = env.storage();
    const modes: string[] = [];
    st.onAuthChange((i) => modes.push(i.mode));
    await st.ready;

    st.signIn();
    expect(env.assignedURLs[0]).toBe("/s/tokA/__persona/login?return_to=%2Fs%2FtokA%2Fapp.html%3Ftab%3D1%23top");
    st.signIn({ returnTo: "/s/tokA/custom" });
    expect(env.assignedURLs[1]).toBe("/s/tokA/__persona/login?return_to=%2Fs%2FtokA%2Fcustom");

    await st.signOut();
    expect(st.mode).toBe("visitor");
    expect(await st.ready).toEqual({ mode: "visitor", canWriteMine: false, canWritePublic: false, canAppend: false });
    expect(modes).toEqual(["owner", "visitor"]);

    // Mid-session remote revocation transitions owner back to visitor:
    const env2 = createPageEnv({ fetch: fetchMock as unknown as typeof fetch });
    const st2 = env2.storage();
    const modes2: string[] = [];
    st2.onAuthChange((i) => modes2.push(i.mode));
    await st2.ready;
    revoked = true;
    await expect(st2.set("mine", "k", 2)).rejects.toMatchObject({ code: "OWNER_REQUIRED" });
    expect(st2.mode).toBe("visitor");
    expect(modes2).toEqual(["owner", "visitor"]);

    // Preview signIn/signOut are no-ops:
    const prevFetch = vi.fn(() => Promise.resolve(createMockResponse(200, { mode: "preview", canWriteMine: true, canWritePublic: true })));
    const prev = createPageEnv({ preview: true, base: "/p/prev1/", fetch: prevFetch as unknown as typeof fetch });
    await prev.storage().ready;
    prev.storage().signIn();
    await prev.storage().signOut();
    expect(prev.assignedURLs).toEqual([]);
    expect(prevFetch).toHaveBeenCalledTimes(1);
  });

  it("maps every error code in Design section 4.3 with structured metadata and no hub wording", async () => {
    let responder: (url: string) => Promise<Response> | Response = () =>
      createMockResponse(200, { mode: "owner", canWriteMine: true, canWritePublic: true });
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("__state/_session")) {
        return Promise.resolve(createMockResponse(200, { mode: "owner", canWriteMine: true, canWritePublic: true }));
      }
      return Promise.resolve(responder(url));
    });

    const env = createPageEnv({ fetch: fetchMock as unknown as typeof fetch });
    const st = env.storage();
    await st.ready;

    // Local validation: INVALID_KEY, INVALID_VALUE, VALUE_TOO_LARGE
    await expect(st.get("mine", "")).rejects.toMatchObject({ code: "INVALID_KEY" });
    await expect(st.get("mine", "a..b")).rejects.toMatchObject({ code: "INVALID_KEY" });
    await expect(st.get("mine", "bad key")).rejects.toMatchObject({ code: "INVALID_KEY" });
    await expect(st.get("mine", "a".repeat(129))).rejects.toMatchObject({ code: "INVALID_KEY" });
    await expect(st.get("other", "ok")).rejects.toMatchObject({ code: "INVALID_VALUE" });
    await expect(st.set("mine", "k", undefined)).rejects.toMatchObject({ code: "INVALID_VALUE" });
    const circ: Record<string, unknown> = {};
    circ.self = circ;
    await expect(st.set("mine", "k", circ)).rejects.toMatchObject({ code: "INVALID_VALUE" });
    await expect(st.set("mine", "k", "x", { ifMatch: -1 })).rejects.toMatchObject({ code: "INVALID_VALUE" });
    await expect(st.set("mine", "k", "a".repeat(262145))).rejects.toMatchObject({ code: "VALUE_TOO_LARGE", status: 413 });
    await expect(st.getMany("mine", Array.from({ length: 51 }, (_, i) => `k${i}`))).rejects.toMatchObject({ code: "INVALID_VALUE" });

    // STATE_LOCKED (403) does not log owner out
    responder = () => createMockResponse(403, { code: "STATE_LOCKED", error: "Read-only lock enabled" });
    await expect(st.set("mine", "k", 1)).rejects.toMatchObject({ code: "STATE_LOCKED", status: 403, retryable: false });
    expect(st.mode).toBe("owner");

    // CONFLICT (409) carries latest item
    responder = () => createMockResponse(409, {
      code: "CONFLICT",
      error: "Revision mismatch",
      current: { key: "k", scope: "mine", value: { v: 9 }, rev: 5, bytes: 7, updated_at: "2026-12-09T02:00:00Z" },
    });
    await expect(st.set("mine", "k", { v: 10 }, { ifMatch: 4 })).rejects.toMatchObject({
      code: "CONFLICT",
      status: 409,
      current: { key: "k", scope: "mine", value: { v: 9 }, rev: 5, bytes: 7, updatedAt: "2026-12-09T02:00:00Z" },
    });

    // QUOTA_EXCEEDED (409)
    responder = () => createMockResponse(409, { code: "QUOTA_EXCEEDED", error: "Quota exceeded" });
    await expect(st.set("mine", "k", 1)).rejects.toMatchObject({ code: "QUOTA_EXCEEDED", status: 409 });

    // VALUE_TOO_LARGE (413)
    responder = () => createMockResponse(413, { code: "VALUE_TOO_LARGE" });
    await expect(st.set("mine", "k", "ok")).rejects.toMatchObject({ code: "VALUE_TOO_LARGE", status: 413 });

    // RATE_LIMITED (429) from header and from body, and undefined when absent
    responder = () => createMockResponse(429, { code: "RATE_LIMITED" }, { "Retry-After": "17" });
    await expect(st.get("mine", "k")).rejects.toMatchObject({ code: "RATE_LIMITED", status: 429, retryable: true, retryAfter: 17 });
    responder = () => createMockResponse(429, { code: "RATE_LIMITED", retry_after: 9 });
    await expect(st.get("mine", "k")).rejects.toMatchObject({ code: "RATE_LIMITED", retryAfter: 9 });
    responder = () => createMockResponse(429, { code: "RATE_LIMITED" });
    try {
      await st.get("mine", "k");
      expect.unreachable();
    } catch (err) {
      expect((err as { code: string; retryAfter?: number }).code).toBe("RATE_LIMITED");
      expect((err as { retryAfter?: number }).retryAfter).toBeUndefined();
    }

    // NOT_FOUND (404 revoked/expired/paused)
    responder = () => createMockResponse(404, { code: "NOT_FOUND", error: "Page unavailable" });
    await expect(st.get("mine", "k")).rejects.toMatchObject({ code: "NOT_FOUND", status: 404 });

    // UNAVAILABLE (503) scrubs hub wording & network failure recovers
    responder = () => createMockResponse(503, { code: "UNAVAILABLE", error: "center hub unreachable" });
    try {
      await st.get("mine", "k");
      expect.unreachable();
    } catch (err) {
      const e = err as Error & { code: string; retryable: boolean };
      expect(e.code).toBe("UNAVAILABLE");
      expect(e.retryable).toBe(true);
      expect(e.message.toLowerCase()).not.toContain("hub");
    }

    responder = () => Promise.reject(new Error("ECONNREFUSED"));
    await expect(st.get("mine", "k")).rejects.toMatchObject({ code: "UNAVAILABLE", retryable: true });
  });

  it("renders a neutral Shadow DOM sign-in icon for visitors (localized, no product name) and honors meta opt-out", async () => {
    const visitorFetch = () => Promise.resolve(createMockResponse(200, { mode: "visitor", canWriteMine: false, canWritePublic: false }));

    for (const [lang, expectedLabel] of [
      ["en-US", "Owner sign-in"],
      ["zh-CN", "主人登录"],
      ["ja-JP", "オーナーログイン"],
    ] as const) {
      const env = createPageEnv({ language: lang, fetch: visitorFetch as unknown as typeof fetch });
      await env.storage().ready;

      const host = env.win.document.body.lastElementChild as HTMLElement | null;
      expect(host?.shadowRoot).toBeTruthy();
      const btn = host!.shadowRoot!.querySelector("button")!;
      expect(btn).toBeTruthy();
      expect(btn.title).toBe(expectedLabel);
      expect(btn.getAttribute("aria-label")).toBe(expectedLabel);
      expect(btn.textContent?.trim()).toBe("");
      expect(host!.outerHTML.toLowerCase()).not.toContain("persona");
      expect(host!.shadowRoot!.innerHTML.toLowerCase()).not.toContain("persona");

      btn.click();
      expect(env.assignedURLs).toHaveLength(1);
      expect(env.assignedURLs[0]).toContain("/s/tokA/__persona/login?return_to=");
    }

    // Opt-out meta tag suppresses the badge:
    const optedOut = createPageEnv({
      html: '<!doctype html><html><head><meta name="persona-login-badge" content="off"></head><body></body></html>',
      fetch: visitorFetch as unknown as typeof fetch,
    });
    await optedOut.storage().ready;
    expect(optedOut.win.document.body.children.length).toBe(0);
  });

  it("shows a 4-second localized Shadow DOM notice only on the first successful public-read write", async () => {
    vi.useFakeTimers();
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("__state/_session")) {
        return Promise.resolve(createMockResponse(200, { mode: "owner", canWriteMine: true, canWritePublic: true }));
      }
      return Promise.resolve(createMockResponse(200, {
        key: "k", scope: "public-read", value: "v", rev: 1, bytes: 3, updated_at: "2026-12-09T00:00:00Z",
      }));
    });

    const env = createPageEnv({ language: "zh-CN", fetch: fetchMock as unknown as typeof fetch });
    const st = env.storage();
    await st.ready;

    // Writing to "mine" does NOT trigger the public-write notice:
    await st.set("mine", "priv", 1);
    expect(env.win.document.body.children.length).toBe(0);

    // First write to "public-read" triggers the 4-second localized Shadow DOM notice:
    await st.set("public-read", "pub1", "hello");
    expect(env.win.document.body.children.length).toBe(1);
    const noticeHost = env.win.document.body.firstElementChild as HTMLElement;
    const status = noticeHost.shadowRoot!.querySelector('[role="status"]')!;
    expect(status.textContent).toBe("已写入公开数据，拿到链接的人都能看到");
    // Internal notice persistence marker is invisible to wrapped localStorage:
    expect(env.win.localStorage.length).toBe(0);
    expect(Object.keys(env.win.localStorage)).toEqual([]);

    // Still present at 3999 ms, dismissed at 4000 ms:
    vi.advanceTimersByTime(3999);
    expect(noticeHost.isConnected).toBe(true);
    vi.advanceTimersByTime(1);
    expect(noticeHost.isConnected).toBe(false);

    // Second write to "public-read" does NOT show the notice again:
    await st.set("public-read", "pub2", "again");
    expect(env.win.document.body.children.length).toBe(0);
  });

  it("defers badge mounting until DOMContentLoaded so late meta opt-out is respected and recovers after transient _session 503", async () => {
    let attempts = 0;
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("__state/_session")) {
        attempts++;
        if (attempts === 1) {
          return Promise.resolve(createMockResponse(503, { code: "UNAVAILABLE", error: "hub restarting" }));
        }
        return Promise.resolve(createMockResponse(200, { mode: "visitor", canWriteMine: false, canWritePublic: false }));
      }
      if (url.includes("__state/public-read/item?key=k")) {
        return Promise.resolve(createMockResponse(204, null));
      }
      return Promise.reject(new Error(`unexpected: ${url}`));
    });

    const env = createPageEnv({ fetch: fetchMock as unknown as typeof fetch });
    Object.defineProperty(env.win.document, "readyState", { configurable: true, value: "loading" });

    // Initial _session 503 fails with retryable UNAVAILABLE (no hub wording):
    const st = env.storage();
    await expect(st.ready).rejects.toMatchObject({ code: "UNAVAILABLE", retryable: true });
    expect(st.mode).toBe("initializing");

    // Subsequent call retries _session and succeeds:
    expect(await st.get("public-read", "k")).toBeNull();
    expect(st.mode).toBe("visitor");
    // Badge is still deferred while readyState === "loading":
    expect(env.win.document.body.children.length).toBe(0);

    // Late <meta name="persona-login-badge" content="off"> arrives before DOMContentLoaded:
    const meta = env.win.document.createElement("meta");
    meta.name = "persona-login-badge";
    meta.content = "OFF";
    env.win.document.head.appendChild(meta);
    Object.defineProperty(env.win.document, "readyState", { configurable: true, value: "interactive" });
    env.win.document.dispatchEvent(new env.win.Event("DOMContentLoaded"));

    expect(env.win.document.body.children.length).toBe(0);
  });

  it("notifies parent window on preview pages without leaking tokens, and stays silent on published pages", () => {
    const posted: unknown[] = [];
    const parentWin = { postMessage: (msg: unknown, targetOrigin: string) => posted.push({ msg, targetOrigin }) };

    const domPreview = new JSDOM("<!doctype html><html><body></body></html>", { url: "https://pages.example.com/p/tok/" });
    Object.defineProperty(domPreview.window, "parent", { configurable: true, value: parentWin });
    initPageRuntime(domPreview.window as unknown as Window & typeof globalThis, { n: "prev123", b: "/p/tok/", p: true });
    expect(posted).toEqual([{ msg: { type: "persona:artifact-preview-ready" }, targetOrigin: "*" }]);

    posted.length = 0;
    const domLive = new JSDOM("<!doctype html><html><body></body></html>", { url: "https://pages.example.com/s/tok/" });
    Object.defineProperty(domLive.window, "parent", { configurable: true, value: parentWin });
    initPageRuntime(domLive.window as unknown as Window & typeof globalThis, { n: "live123", b: "/s/tok/", p: false });
    expect(posted).toEqual([]);
  });
});
