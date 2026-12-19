// @vitest-environment jsdom
import { Blob as NativeBlob } from "node:buffer";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { setToken } from "./api";
import type { Attachment } from "./composer-images";
import { imageDraftMarker, imageDraftOwner } from "./composer-images-index";

function makeAttachment(name = "draft.png"): Attachment {
  return {
    id: "att-1",
    name,
    mime: "image/png",
    data: btoa("pixels"),
    url: "blob:draft/1",
  };
}

class FakeDB {
  onversionchange: (() => void) | null = null;
  onclose: (() => void) | null = null;
  closed = false;
  closeCalls = 0;
  records = new Map<string, unknown>();
  abortManual = false;
  syncGetError: Error | null = null;

  close() {
    this.closed = true;
    this.closeCalls++;
  }

  transaction(_store: string, _mode: IDBTransactionMode) {
    const self = this;
    const tx = {
      error: null as DOMException | null,
      oncomplete: null as (() => void) | null,
      onabort: null as (() => void) | null,
      abort() {
        tx.onabort?.();
      },
      objectStore() {
        return {
          get(key: [string, string]) {
            if (self.syncGetError) throw self.syncGetError;
            const req = { result: self.records.get(key.join("|")), onsuccess: null as (() => void) | null };
            queueMicrotask(() => {
              if (self.abortManual) {
                tx.abort();
                return;
              }
              req.onsuccess?.();
              tx.oncomplete?.();
            });
            return req;
          },
          delete(key: [string, string]) {
            self.records.delete(key.join("|"));
            queueMicrotask(() => tx.oncomplete?.());
          },
          put(val: { owner: string; draftKey: string }) {
            self.records.set(`${val.owner}|${val.draftKey}`, val);
            queueMicrotask(() => tx.oncomplete?.());
          },
          index() {
            return {
              openKeyCursor() {
                const req = { result: null, onsuccess: null as (() => void) | null };
                queueMicrotask(() => req.onsuccess?.());
                return req;
              },
            };
          },
        };
      },
    };
    return tx as unknown as IDBTransaction;
  }
}

beforeEach(() => {
  vi.resetModules();
  localStorage.clear();
  vi.stubGlobal("Blob", NativeBlob);
  setToken("owner-a");
});

afterEach(() => {
  setToken("");
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("composer-images-idb lifecycle and error handling", () => {
  it("does not clear a newly opened connection when a superseded database fires onclose", async () => {
    const dbs: FakeDB[] = [];
    const open = vi.fn(() => {
      const db = new FakeDB();
      dbs.push(db);
      const req = {
        result: db,
        error: null,
        onupgradeneeded: null as (() => void) | null,
        onblocked: null as (() => void) | null,
        onerror: null as (() => void) | null,
        onsuccess: null as (() => void) | null,
      };
      queueMicrotask(() => req.onsuccess?.());
      return req;
    });
    vi.stubGlobal("indexedDB", { open });

    const idb = await import("./composer-images-idb");
    await idb.writeImageDraft("k1", [makeAttachment()], () => true);
    expect(open).toHaveBeenCalledTimes(1);
    const db1 = dbs[0];

    // Connection 1 receives versionchange (closing it and clearing cache), then connection 2 opens.
    db1.onversionchange?.();
    await idb.writeImageDraft("k2", [makeAttachment()], () => true);
    expect(open).toHaveBeenCalledTimes(2);

    // Late onclose from superseded db1 must not clear db2 from the cache.
    db1.onclose?.();
    await idb.writeImageDraft("k3", [makeAttachment()], () => true);
    expect(open).toHaveBeenCalledTimes(2);
  });

  it("forgets stale markers and settles without re-opening IndexedDB when open is blocked or throws", async () => {
    const owner = imageDraftOwner()!;
    localStorage.setItem(imageDraftMarker("k1"), owner);

    const blockedOpen = vi.fn(() => {
      const req = {
        result: new FakeDB(),
        error: null,
        onupgradeneeded: null as (() => void) | null,
        onblocked: null as (() => void) | null,
        onerror: null as (() => void) | null,
        onsuccess: null as (() => void) | null,
      };
      queueMicrotask(() => req.onblocked?.());
      return req;
    });
    vi.stubGlobal("indexedDB", { open: blockedOpen });

    const idb = await import("./composer-images-idb");
    await expect(idb.writeImageDraft("k1", [makeAttachment()], () => true)).resolves.toBeUndefined();
    expect(blockedOpen).toHaveBeenCalledTimes(1);
    expect(localStorage.getItem(imageDraftMarker("k1"))).toBeNull();

    localStorage.setItem(imageDraftMarker("k2"), owner);
    const throwingOpen = vi.fn(() => {
      throw new DOMException("Storage unavailable", "SecurityError");
    });
    vi.stubGlobal("indexedDB", { open: throwingOpen });
    await expect(idb.writeImageDraft("k2", [makeAttachment()], () => true)).resolves.toBeUndefined();
    expect(throwingOpen).toHaveBeenCalledTimes(1);
    expect(localStorage.getItem(imageDraftMarker("k2"))).toBeNull();
  });

  it("rejects with an Error rather than null when a transaction aborts with tx.error === null", async () => {
    const db = new FakeDB();
    db.abortManual = true;
    const open = vi.fn(() => {
      const req = {
        result: db,
        error: null,
        onupgradeneeded: null as (() => void) | null,
        onblocked: null as (() => void) | null,
        onerror: null as (() => void) | null,
        onsuccess: null as (() => void) | null,
      };
      queueMicrotask(() => req.onsuccess?.());
      return req;
    });
    vi.stubGlobal("indexedDB", { open });
    const owner = imageDraftOwner()!;
    localStorage.setItem(imageDraftMarker("k1"), owner);

    const idb = await import("./composer-images-idb");
    const err = await idb.readImageDraft("k1", () => true).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(Error);
  });

  it("preserves synchronous work() errors even when tx.abort() triggers tx.onabort synchronously", async () => {
    const db = new FakeDB();
    const boom = new Error("store get failed");
    db.syncGetError = boom;
    const open = vi.fn(() => {
      const req = {
        result: db,
        error: null,
        onupgradeneeded: null as (() => void) | null,
        onblocked: null as (() => void) | null,
        onerror: null as (() => void) | null,
        onsuccess: null as (() => void) | null,
      };
      queueMicrotask(() => req.onsuccess?.());
      return req;
    });
    vi.stubGlobal("indexedDB", { open });
    const owner = imageDraftOwner()!;
    localStorage.setItem(imageDraftMarker("k1"), owner);

    const idb = await import("./composer-images-idb");
    const err = await idb.readImageDraft("k1", () => true).catch((e: unknown) => e);
    expect(err).toBe(boom);
  });
});
