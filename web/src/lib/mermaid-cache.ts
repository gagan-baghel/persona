import DOMPurify from "dompurify";
import { version as mermaidVersion } from "mermaid/package.json";
import { sha256Hex } from "./text-digest";

const DB = "persona-mermaid";
// Bump when the stored shape or Persona's Mermaid rendering options change.
const SCHEMA_VERSION = 1;
const STORE = "svg";
const BY_LAST_USE = "byLastUse";
const MAX_ENTRIES = 80;
// Bound the cache even when a conversation contains unusually large diagrams.
const MAX_SVG_LENGTH = 128 * 1024;
let connection: Promise<IDBDatabase | undefined> | undefined;

interface Entry {
  key: string;
  svg: string;
  lastUsed: number;
}

function database(): Promise<IDBDatabase | undefined> {
  if (connection) return connection;
  const opening = new Promise<IDBDatabase | undefined>((resolve) => {
    const request = globalThis.indexedDB?.open(DB, SCHEMA_VERSION);
    if (!request) return resolve(undefined);
    let blocked = false;
    request.onupgradeneeded = () => {
      const db = request.result;
      if (db.objectStoreNames.contains(STORE)) db.deleteObjectStore(STORE);
      db.createObjectStore(STORE, { keyPath: "key" }).createIndex(BY_LAST_USE, "lastUsed");
    };
    request.onblocked = () => {
      blocked = true;
      resolve(undefined);
    };
    request.onerror = () => {
      clearConnection();
      resolve(undefined);
    };
    request.onsuccess = () => {
      const db = request.result;
      const close = () => {
        db.close();
        clearConnection();
      };
      if (blocked) return close();
      db.onversionchange = close;
      db.onclose = clearConnection;
      resolve(db);
    };
  }).catch(() => {
    clearConnection();
    return undefined;
  });

  function clearConnection() {
    if (connection === opening) connection = undefined;
  }

  connection = opening;
  return opening;
}

function update(db: IDBDatabase, work: (store: IDBObjectStore) => void): Promise<void> {
  return new Promise((resolve, reject) => {
    const tx = db.transaction(STORE, "readwrite");
    tx.oncomplete = () => resolve();
    tx.onabort = () => reject(tx.error);
    work(tx.objectStore(STORE));
  });
}

async function cacheKey(code: string, dark: boolean): Promise<string | undefined> {
  // JSON escapes lone surrogates so UTF-8 encoding cannot collapse distinct sources to the same digest.
  const digest = await sha256Hex(JSON.stringify(code));
  if (digest) return `${mermaidVersion}:${dark ? "dark" : "light"}:${digest}`;
}

function touch(store: IDBObjectStore, key: string, svg: string): IDBRequest<IDBCursor | null> {
  // A readwrite transaction serializes touches across tabs, even when the clock has the same value.
  const newest = store.index(BY_LAST_USE).openKeyCursor(null, "prev");
  newest.addEventListener("success", () => {
    const previous = newest.result?.key;
    const lastUsed = typeof previous === "number" ? previous + 1 : 1;
    store.put({ key, svg, lastUsed } satisfies Entry);
  });
  return newest;
}

function isCacheableSvg(svg: unknown): svg is string {
  return typeof svg === "string" && svg.length <= MAX_SVG_LENGTH && svg.startsWith("<svg ");
}

function isSafeStoredSvg(svg: string): boolean {
  if (!DOMPurify.isSupported) return false;
  // Use Mermaid strict mode's DOMPurify options, including its HTML labels and SVG text alignment.
  const body = DOMPurify.sanitize(svg, {
    ADD_TAGS: ["foreignobject"],
    ADD_ATTR: ["dominant-baseline"],
    HTML_INTEGRATION_POINTS: { foreignobject: true },
    RETURN_DOM: true,
  });
  const root = body.firstChild;
  return root instanceof Element && root === body.lastChild
    && root.namespaceURI === "http://www.w3.org/2000/svg" && root.localName === "svg" && root.outerHTML === svg;
}

/** Try a previously rendered diagram without importing Mermaid. */
export async function readMermaidSvg(code: string, dark: boolean): Promise<string | undefined> {
  try {
    const key = await cacheKey(code, dark);
    const db = key && await database();
    if (!key || !db) return undefined;
    let svg: string | undefined;
    await update(db, (store) => {
      const request = store.get(key);
      request.onsuccess = () => {
        const stored: Entry | undefined = request.result;
        if (!stored) return;
        if (isCacheableSvg(stored.svg) && isSafeStoredSvg(stored.svg)) {
          svg = stored.svg;
          touch(store, key, svg);
        } else {
          store.delete(key);
        }
      };
    });
    return svg;
  } catch {
    return undefined;
  }
}

/** Save SVG produced by a successful Mermaid render with securityLevel: "strict". */
export async function writeMermaidSvg(code: string, dark: boolean, strictSvg: string): Promise<void> {
  if (!isCacheableSvg(strictSvg)) return;
  try {
    const key = await cacheKey(code, dark);
    const db = key && await database();
    if (!key || !db) return;
    await update(db, (store) => {
      touch(store, key, strictSvg).addEventListener("success", () => {
        const count = store.count();
        count.onsuccess = () => {
          let excess = count.result - MAX_ENTRIES;
          if (excess <= 0) return;
          const oldest = store.index(BY_LAST_USE).openKeyCursor();
          oldest.onsuccess = () => {
            const cursor = oldest.result;
            if (!cursor) return;
            store.delete(cursor.primaryKey);
            excess -= 1;
            if (excess > 0) cursor.continue();
          };
        };
      });
    });
  } catch {
    // A blocked or full database leaves the in-memory result available for this session.
  }
}
