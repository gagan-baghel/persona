// In-memory Blob URL cache for package persona face assets (avatars and animated state dots).
//
// Hub `/api/v1/personas/{id}/{file}?rev=...` responses carry `Cache-Control: private, max-age=31536000, immutable`
// when fetched with `Authorization: Bearer`, whereas signed URLs (`?sig=`) are forced to `private, no-store` by
// `signedNoStoreWriter` so expiring/revoked shares cannot linger in browser caches. Fetching face assets through
// `fetchWithAuth` into rev-keyed in-memory `blob:` URLs lets state switches and remounts render synchronously without
// network refetches or flicker while keeping the hub's signed-URL `no-store` boundary intact (#31673).
import { credentialOwner, getToken, onCredentialChange } from "../../lib/api";
import { fetchWithAuth, isHubApiURL } from "../../lib/url-sign-reads";

const MAX_FACE_CACHE = 128;

let cacheOwner = "";
const cache = new Map<string, string>();
const inFlight = new Map<string, Promise<string | null>>();

function revokeBlobURL(url: string | undefined) {
  if (url?.startsWith("blob:") && typeof URL !== "undefined" && typeof URL.revokeObjectURL === "function") {
    URL.revokeObjectURL(url);
  }
}

function clearCacheForOwner(nextOwner: string) {
  cacheOwner = nextOwner;
  for (const blobURL of cache.values()) revokeBlobURL(blobURL);
  cache.clear();
  inFlight.clear();
}

if (typeof onCredentialChange === "function") {
  onCredentialChange((nextOwner) => {
    clearCacheForOwner(nextOwner);
  });
}

function isAuthCurrent(owner: string, token: string): boolean {
  return credentialOwner() === owner && getToken() === token;
}

function withSignal<T>(promise: Promise<T>, signal?: AbortSignal): Promise<T> {
  if (!signal) return promise;
  if (signal.aborted) return Promise.reject(signal.reason ?? new DOMException("Aborted", "AbortError"));
  return new Promise<T>((resolve, reject) => {
    const onAbort = () => reject(signal.reason ?? new DOMException("Aborted", "AbortError"));
    signal.addEventListener("abort", onAbort, { once: true });
    promise.then(
      (value) => {
        signal.removeEventListener("abort", onAbort);
        resolve(value);
      },
      (err) => {
        signal.removeEventListener("abort", onAbort);
        reject(err);
      },
    );
  });
}

function putCache(owner: string, url: string, blobURL: string): boolean {
  if (owner !== credentialOwner()) {
    revokeBlobURL(blobURL);
    return false;
  }
  if (cacheOwner !== owner) clearCacheForOwner(owner);
  const existing = cache.get(url);
  if (existing && existing !== blobURL) revokeBlobURL(existing);
  cache.delete(url);
  cache.set(url, blobURL);
  while (cache.size > MAX_FACE_CACHE) {
    const oldestKey = cache.keys().next().value;
    if (oldestKey === undefined) break;
    const oldestURL = cache.get(oldestKey);
    cache.delete(oldestKey);
    revokeBlobURL(oldestURL);
  }
  return true;
}

/** Whether this environment can fetch authenticated persona assets into local `blob:` URLs. */
export function canCacheFaceBlob(): boolean {
  return (
    typeof fetch === "function" &&
    typeof URL !== "undefined" &&
    typeof URL.createObjectURL === "function"
  );
}

/** Synchronously returns a cached `blob:` URL for a hub persona asset when warm. */
export function peekFaceBlob(url: string | undefined): string | undefined {
  if (!url || !isHubApiURL(url)) return undefined;
  const owner = credentialOwner();
  if (cacheOwner !== owner) return undefined;
  const hit = cache.get(url);
  if (!hit) return undefined;
  // Refresh LRU order.
  cache.delete(url);
  cache.set(url, hit);
  return hit;
}

/** Removes and revokes a cached `blob:` URL (for example after an <img> decode error). */
export function evictFaceBlob(url: string | undefined): void {
  if (!url) return;
  const existing = cache.get(url);
  if (!existing) return;
  cache.delete(url);
  revokeBlobURL(existing);
}

/** Test helper to clear cached face blobs between test cases. */
export function resetFaceCache(): void {
  clearCacheForOwner("");
}

/**
 * Fetches a hub persona asset via `fetchWithAuth` and caches it as an in-memory `blob:` URL.
 * Returns `null` when the environment cannot create blob URLs or the fetch does not yield an image blob
 * (callers may then fall back to signed-URL loading).
 */
export function loadFaceBlob(
  url: string,
  opts?: { fresh?: boolean; signal?: AbortSignal },
): Promise<string | null> {
  if (!url || !isHubApiURL(url) || !canCacheFaceBlob()) return Promise.resolve(null);
  const token = getToken();
  if (!token) return Promise.resolve(null);
  const owner = credentialOwner();
  if (cacheOwner !== owner) clearCacheForOwner(owner);

  if (!opts?.fresh) {
    const hit = peekFaceBlob(url);
    if (hit) return Promise.resolve(hit);
  } else {
    evictFaceBlob(url);
  }

  const key = `${owner}\0${url}`;
  let promise = !opts?.fresh ? inFlight.get(key) : undefined;
  if (!promise) {
    promise = fetchWithAuth(url)
      .then(async (res) => {
        if (!res || !res.ok || typeof res.blob !== "function") return null;
        const ct = (res.headers?.get?.("content-type") ?? "").toLowerCase();
        if (ct && !ct.startsWith("image/") && ct !== "application/octet-stream") return null;
        const blob = await res.blob();
        if (!blob || blob.size === 0) return null;
        if (!isAuthCurrent(owner, token)) return null;
        const blobURL = URL.createObjectURL(blob);
        return putCache(owner, url, blobURL) ? blobURL : null;
      })
      .catch(() => null)
      .finally(() => {
        if (inFlight.get(key) === promise) inFlight.delete(key);
      });
    if (!opts?.fresh) inFlight.set(key, promise);
  }

  return withSignal(promise, opts?.signal);
}
