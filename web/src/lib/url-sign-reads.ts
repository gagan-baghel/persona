// Short-lived, single-resource-scoped signed URLs and WebSocket auth helpers.
// Browser elements that cannot send an Authorization header (<img>, <video>, <audio>, <iframe>, streaming downloads,
// and relayed WebSockets) obtain a short-lived `?sig=` URL from `POST /api/v1/auth/url-sign` instead of embedding the
// long-lived device token in any URL.
// This file is what the first screen reads (the sign cache and batching, signURL / useSignedURL, the file route, auth
// headers and signSocketURL); lib/url-sign.ts re-exports it and adds what only lazy chunks call.
import { setClientHeaders } from "./early-contract";
import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { api, ApiError, credentialOwner, getToken, onCredentialChange, subscribeCredentialOwner } from "./api";
import { BASE } from "./base";
import { compatibilityFeatures, onCompatibilityFeaturesChange, URL_SIGN_FEATURE } from "./compatibility";
import { wsAuthProtocols as encodeWSAuthProtocols } from "./ws-auth";

const MAX_BATCH = 64;
const FALLBACK_TTL_MS = 5 * 60_000;
const MIN_CACHE_MS = 10_000;
const MAX_CACHE_ENTRIES = 1024;

interface CacheEntry {
  resolved: string; // `${BASE}/api/v1/...&sig=...` or `blob:...` (older-hub Authorization fallback)
  refreshAt: number;
  expiresAt: number;
  isBlob?: boolean;
}

interface PendingSign {
  owner: string;
  token: string;
  apiPath: string;
  resolve: (signed: string) => void;
  reject: (err: unknown) => void;
}

let cacheOwner = "";
let urlSignUnsupportedOwner = "";
const cache = new Map<string, CacheEntry>();
export const inFlight = new Map<string, Promise<string>>();
export let queued: PendingSign[] = [];
let flushScheduled = false;

export function revokeBlobURL(url: string | undefined) {
  if (url?.startsWith("blob:") && typeof URL !== "undefined" && typeof URL.revokeObjectURL === "function") {
    URL.revokeObjectURL(url);
  }
}

function clearCacheForOwner(nextOwner: string) {
  cacheOwner = nextOwner;
  urlSignUnsupportedOwner = "";
  for (const entry of cache.values()) {
    if (entry.isBlob) revokeBlobURL(entry.resolved);
  }
  cache.clear();
  inFlight.clear();
}

if (typeof onCredentialChange === "function") {
  onCredentialChange((nextOwner) => {
    clearCacheForOwner(nextOwner);
  });
}

if (typeof onCompatibilityFeaturesChange === "function") {
  onCompatibilityFeaturesChange((features) => {
    if (features.includes(URL_SIGN_FEATURE)) {
      urlSignUnsupportedOwner = "";
      for (const [k, entry] of cache) {
        if (entry.isBlob) {
          revokeBlobURL(entry.resolved);
          cache.delete(k);
        }
      }
    }
  });
}

function hubURLSignState(owner: string): "supported" | "unsupported" | "unknown" {
  const features = typeof compatibilityFeatures === "function" ? compatibilityFeatures() : [];
  if (features.includes(URL_SIGN_FEATURE)) return "supported";
  if (features.length > 0) return "unsupported";
  if (owner && urlSignUnsupportedOwner === owner) return "unsupported";
  return "unknown";
}

function isURLSignUnsupportedError(err: unknown): boolean {
  return err instanceof ApiError && (err.status === 404 || err.status === 405 || err.status === 501);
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

/** Fetches a hub media/file resource using `Authorization: Bearer` into a local blob URL for older hubs without `url_sign`. */
async function fetchAsBlobURL(apiPath: string, token: string, signal?: AbortSignal): Promise<string> {
  const res = await fetch(`${BASE}${apiPath}`, { headers: authHeaders(undefined, token), signal });
  if (!res.ok) throw new ApiError(res.status, res.statusText || `HTTP ${res.status}`, {}, false);
  const blob = await res.blob();
  if (signal?.aborted) throw signal.reason ?? new DOMException("Aborted", "AbortError");
  return URL.createObjectURL(blob);
}

/** Test helper to clear cached signed URLs between test cases. */
export function resetSignedURLCache() {
  clearCacheForOwner("");
  queued = [];
  flushScheduled = false;
}

function apiPrefix(): string {
  return `${BASE}/api/v1/`;
}

/** Whether `url` points at a hub `/api/v1/...` route (with or without the deployment's `BASE` sub-path). */
export function isHubApiURL(url: string | undefined): url is string {
  if (!url) return false;
  return url.startsWith("/api/v1/") || (BASE !== "" && url.startsWith(apiPrefix()));
}

/** Normalizes a hub URL (with optional `BASE` prefix) to a relative `/api/v1/...` path+query. */
export function toHubApiPath(url: string): string {
  if (BASE !== "" && url.startsWith(apiPrefix())) return url.slice(BASE.length);
  return url;
}

export function hasSigParam(url: string): boolean {
  return /[?&]sig=/.test(url);
}

function stripSigParam(apiPath: string): string {
  const q = apiPath.indexOf("?");
  if (q < 0) return apiPath;
  const params = new URLSearchParams(apiPath.slice(q + 1));
  if (!params.has("sig")) return apiPath;
  params.delete("sig");
  const rest = params.toString();
  return rest ? `${apiPath.slice(0, q)}?${rest}` : apiPath.slice(0, q);
}

function isAuthCurrent(owner: string, token: string): boolean {
  return credentialOwner() === owner && getToken() === token;
}

function putCache(owner: string, apiPath: string, resolved: string, expiresAtMs: number, isBlob = false): boolean {
  if (owner !== credentialOwner()) {
    if (isBlob) revokeBlobURL(resolved);
    return false;
  }
  if (cacheOwner !== owner) clearCacheForOwner(owner);
  const existing = cache.get(apiPath);
  if (existing?.isBlob && existing.resolved !== resolved) revokeBlobURL(existing.resolved);
  const now = Date.now();
  const ttl = Math.max(MIN_CACHE_MS, expiresAtMs - now);
  const refreshAt = now + Math.max(MIN_CACHE_MS, Math.floor(ttl / 2));
  if (cache.size >= MAX_CACHE_ENTRIES) {
    for (const [k, v] of cache) {
      if (now >= v.refreshAt) {
        if (v.isBlob) revokeBlobURL(v.resolved);
        cache.delete(k);
      }
    }
    if (cache.size >= MAX_CACHE_ENTRIES) {
      for (const v of cache.values()) {
        if (v.isBlob) revokeBlobURL(v.resolved);
      }
      cache.clear();
    }
  }
  cache.set(apiPath, { resolved, refreshAt, expiresAt: expiresAtMs, isBlob });
  return true;
}

/** Returns a cached signed URL synchronously when warm, or the input unchanged for non-hub URLs. */
export function peekSignedURL(url: string | undefined): string | undefined {
  if (!url) return undefined;
  if (!isHubApiURL(url)) return url;
  if (hasSigParam(url)) return url;
  const owner = credentialOwner();
  if (cacheOwner !== owner) return undefined;
  const entry = cache.get(toHubApiPath(url));
  if (!entry || Date.now() >= entry.refreshAt) return undefined;
  return entry.resolved;
}

async function requestSignBatch(owner: string, token: string, apiPaths: string[], explicitToken?: boolean): Promise<{ urls: string[]; expiresAtMs: number }> {
  const res = await api<{ urls?: string[]; expires_at?: string }>("/auth/url-sign", {
    method: "POST",
    json: { urls: apiPaths },
    token,
    ...(explicitToken
      ? {}
      : {
          tokenOwner: owner,
          isAuthContextCurrent: () => credentialOwner() === owner && getToken() === token,
        }),
  });
  if (!Array.isArray(res?.urls) || res.urls.length !== apiPaths.length) {
    throw new Error("Invalid URL sign response");
  }
  const parsedExp = res.expires_at ? Date.parse(res.expires_at) : NaN;
  const expiresAtMs = Number.isFinite(parsedExp) ? parsedExp : Date.now() + FALLBACK_TTL_MS;
  return { urls: res.urls, expiresAtMs };
}

async function runBatch(items: PendingSign[]) {
  if (!items.length) return;
  const { owner, token } = items[0];
  if (!isAuthCurrent(owner, token)) {
    for (const item of items) item.resolve("");
    return;
  }
  const uniquePaths: string[] = [];
  const waitersByPath = new Map<string, PendingSign[]>();
  for (const item of items) {
    const list = waitersByPath.get(item.apiPath);
    if (list) list.push(item);
    else {
      uniquePaths.push(item.apiPath);
      waitersByPath.set(item.apiPath, [item]);
    }
  }
  try {
    const { urls, expiresAtMs } = await requestSignBatch(owner, token, uniquePaths);
    if (!isAuthCurrent(owner, token)) {
      for (const item of items) item.resolve("");
      return;
    }
    uniquePaths.forEach((p, i) => {
      const signed = urls[i];
      const out = signed ? `${BASE}${signed}` : "";
      if (out) putCache(owner, p, out, expiresAtMs);
      for (const w of waitersByPath.get(p) ?? []) w.resolve(out);
    });
  } catch (err) {
    if (!isAuthCurrent(owner, token)) {
      for (const item of items) item.resolve("");
      return;
    }
    // Older hubs that do not advertise or implement `/auth/url-sign` fall back to Authorization-header fetching.
    if (isURLSignUnsupportedError(err)) {
      urlSignUnsupportedOwner = owner;
      await Promise.all(
        uniquePaths.map(async (p) => {
          try {
            const blobURL = await fetchAsBlobURL(p, token);
            if (!isAuthCurrent(owner, token)) {
              revokeBlobURL(blobURL);
              for (const w of waitersByPath.get(p) ?? []) w.resolve("");
              return;
            }
            putCache(owner, p, blobURL, Date.now() + FALLBACK_TTL_MS, true);
            for (const w of waitersByPath.get(p) ?? []) w.resolve(blobURL);
          } catch (fetchErr) {
            if (!isAuthCurrent(owner, token)) {
              for (const w of waitersByPath.get(p) ?? []) w.resolve("");
              return;
            }
            for (const w of waitersByPath.get(p) ?? []) w.reject(fetchErr);
          }
        }),
      );
      return;
    }
    // If one forbidden URL poisoned a multi-URL batch (e.g. under a read-only view link), retry each URL alone.
    if (uniquePaths.length > 1 && err instanceof ApiError && (err.status === 400 || err.status === 403)) {
      await Promise.all(
        uniquePaths.map(async (p) => {
          if (!isAuthCurrent(owner, token)) {
            for (const w of waitersByPath.get(p) ?? []) w.resolve("");
            return;
          }
          try {
            const { urls, expiresAtMs } = await requestSignBatch(owner, token, [p]);
            if (!isAuthCurrent(owner, token)) {
              for (const w of waitersByPath.get(p) ?? []) w.resolve("");
              return;
            }
            const signed = urls[0];
            const out = signed ? `${BASE}${signed}` : "";
            if (out) putCache(owner, p, out, expiresAtMs);
            for (const w of waitersByPath.get(p) ?? []) w.resolve(out);
          } catch (singleErr) {
            if (!isAuthCurrent(owner, token)) {
              for (const w of waitersByPath.get(p) ?? []) w.resolve("");
              return;
            }
            for (const w of waitersByPath.get(p) ?? []) w.reject(singleErr);
          }
        }),
      );
      return;
    }
    for (const item of items) item.reject(err);
  }
}

function flushQueue() {
  flushScheduled = false;
  const pending = queued;
  queued = [];
  if (!pending.length) return;
  // Partition by (owner, token) and MAX_BATCH, dropping already-stale entries.
  const groups = new Map<string, PendingSign[]>();
  for (const item of pending) {
    if (!isAuthCurrent(item.owner, item.token)) {
      item.resolve("");
      continue;
    }
    const key = `${item.owner}\0${item.token}`;
    const list = groups.get(key);
    if (list) list.push(item);
    else groups.set(key, [item]);
  }
  for (const list of groups.values()) {
    for (let i = 0; i < list.length; i += MAX_BATCH) {
      void runBatch(list.slice(i, i + MAX_BATCH));
    }
  }
}

/** Mints (or returns a cached) short-lived single-resource signed URL for a hub `/api/v1/...` target.
 *  When paired with an older hub that does not advertise/support `url_sign`, falls back to fetching with
 *  `Authorization: Bearer` into a local blob URL so long-lived tokens still stay out of URLs. */
export function signURL(
  url: string,
  opts?: { fresh?: boolean; signal?: AbortSignal; token?: string; noCache?: boolean },
): Promise<string> {
  if (!url) return Promise.resolve("");
  if (!isHubApiURL(url)) return Promise.resolve(url);
  if (!opts?.fresh && hasSigParam(url)) return Promise.resolve(url);
  const explicitToken = opts?.token !== undefined && opts.token !== getToken();
  const token = opts?.token ?? getToken();
  if (!token) return Promise.resolve("");
  const apiPath = stripSigParam(toHubApiPath(url));
  const owner = explicitToken ? "" : credentialOwner();
  if (!explicitToken && cacheOwner !== owner) clearCacheForOwner(owner);

  const unsupported = hubURLSignState(owner) === "unsupported";

  if (explicitToken || opts?.noCache) {
    if (unsupported) return fetchAsBlobURL(apiPath, token, opts?.signal);
    const p = requestSignBatch(owner, token, [apiPath], explicitToken).then(
      ({ urls }) => {
        if (!explicitToken && !isAuthCurrent(owner, token)) return "";
        return urls[0] ? `${BASE}${urls[0]}` : "";
      },
      (err) => {
        if (isURLSignUnsupportedError(err)) {
          if (!explicitToken) {
            if (!isAuthCurrent(owner, token)) return "";
            urlSignUnsupportedOwner = owner;
          }
          return fetchAsBlobURL(apiPath, token, opts?.signal);
        }
        throw err;
      },
    );
    return withSignal(p, opts?.signal);
  }

  if (!opts?.fresh) {
    const hit = cache.get(apiPath);
    if (hit && Date.now() < hit.refreshAt) return Promise.resolve(hit.resolved);
  }

  const key = `${owner}\0${apiPath}`;
  let promise = !opts?.fresh ? inFlight.get(key) : undefined;
  if (!promise) {
    if (unsupported) {
      promise = fetchAsBlobURL(apiPath, token)
        .then((blobURL) => {
          if (!isAuthCurrent(owner, token)) {
            revokeBlobURL(blobURL);
            return "";
          }
          putCache(owner, apiPath, blobURL, Date.now() + FALLBACK_TTL_MS, true);
          return blobURL;
        })
        .finally(() => {
          if (inFlight.get(key) === promise) inFlight.delete(key);
        });
    } else {
      promise = new Promise<string>((resolve, reject) => {
        queued.push({ owner, token, apiPath, resolve, reject });
        if (!flushScheduled) {
          flushScheduled = true;
          queueMicrotask(flushQueue);
        }
      }).finally(() => {
        if (inFlight.get(key) === promise) inFlight.delete(key);
      });
    }
    if (!opts?.fresh) inFlight.set(key, promise);
  }

  return withSignal(promise, opts?.signal);
}

/**
 * React hook that resolves a hub `/api/v1/...` URL to a short-lived signed URL (non-hub URLs pass through synchronously).
 * It takes the shared cache's URL while that is fresh, and past the cache's refresh point keeps the newest one it has shown
 * (#29512): going back to the first one it signed would put an expired URL into `src`, and since signed answers are
 * no-store the browser would fetch it again and get 401 (a picture on screen for minutes, such as the assistant's face
 * in the sidebar, then fell back to its placeholder until the page reloaded).
 */
export function useSignedURL(url: string | undefined): string | undefined {
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, () => "");
  const immediate = peekSignedURL(url);
  const [resolved, setResolved] = useState<{ key: string; signed: string } | null>(null);
  const shown = useRef<{ key: string; signed: string } | null>(null);
  const key = url ? `${owner}\0${url}` : "";

  useEffect(() => {
    if (!url || !isHubApiURL(url) || hasSigParam(url)) return;
    if (peekSignedURL(url)) return;
    const ac = new AbortController();
    void signURL(url, { signal: ac.signal })
      .then((signed) => {
        if (!ac.signal.aborted && signed) setResolved({ key, signed });
      })
      .catch(() => {
        // Callers handle missing/failed loads cleanly; never fall back to device tokens in URLs.
      });
    return () => ac.abort();
  }, [url, owner, key]);

  const kept = shown.current?.key === key ? shown.current.signed : resolved?.key === key ? resolved.signed : undefined;
  const out = !url ? undefined : immediate ?? kept;
  // What this element shows, once it is on screen (a render React drops does not count).
  useEffect(() => {
    if (out && key) shown.current = { key, signed: out };
  });
  return out;
}

/** Returns Authorization headers for same-origin hub `fetch()` calls without placing credentials in URLs. */
export function authHeaders(extra?: HeadersInit, token = getToken()): Headers {
  const headers = new Headers(extra);
  setClientHeaders(headers);
  if (token && !headers.has("Authorization")) headers.set("Authorization", `Bearer ${token}`);
  return headers;
}

/** `fetch()` wrapper that attaches `Authorization: Bearer` only for hub `/api/v1/...` URLs. */
export function fetchWithAuth(url: string, init?: RequestInit): Promise<Response> {
  if (!isHubApiURL(url)) return init === undefined ? fetch(url) : fetch(url, init);
  return fetch(url, { ...init, headers: authHeaders(init?.headers) });
}

/** WebSocket subprotocols carrying auth off the URL for `/api/v1/ws` (`Sec-WebSocket-Protocol`). */
export function wsAuthProtocols(token = getToken()): string[] | undefined {
  return encodeWSAuthProtocols(token);
}

function hubSocketOrigin(): { host: string; requireTLS: boolean } | null {
  if (typeof location === "undefined" || !location.host) return null;
  try {
    const loc = new URL(location.href);
    if (!loc.host) return null;
    return { host: loc.host, requireTLS: loc.protocol === "https:" };
  } catch {
    return { host: location.host.toLowerCase(), requireTLS: location.protocol === "https:" };
  }
}

function isHubSocketURL(u: URL): boolean {
  if (u.protocol !== "ws:" && u.protocol !== "wss:") return false;
  if (u.username || u.password) return false;
  const hub = hubSocketOrigin();
  if (!hub) return false;
  if (hub.requireTLS && u.protocol !== "wss:") return false;
  return u.host === hub.host;
}

function appendLegacySocketToken(u: URL, token: string): string {
  const next = new URL(u.toString());
  next.searchParams.delete("sig");
  next.searchParams.set("token", token);
  return next.toString();
}

/** Signs a `ws://` or `wss://` hub WebSocket URL with a fresh short-lived `?sig=` parameter.
 *  Refuses to sign when the target host does not match the hub origin (`location.host`), and falls back to the legacy
 *  `?token=` parameter only when the hub explicitly does not support `url_sign`. */
export async function signSocketURL(wsURL: string, opts?: AbortSignal | { signal?: AbortSignal; token?: string }): Promise<string> {
  const u = new URL(wsURL);
  if (!isHubSocketURL(u)) {
    throw new Error("Refusing to sign WebSocket URL for non-hub origin");
  }
  const pathWithQuery = `${u.pathname}${u.search}`;
  if (!isHubApiURL(pathWithQuery)) return wsURL;
  const signal = opts instanceof AbortSignal ? opts : opts?.signal;
  const optToken = opts instanceof AbortSignal ? undefined : opts?.token;
  const explicitToken = optToken !== undefined && optToken !== getToken();
  const token = optToken ?? getToken();
  if (!token) return "";
  const owner = explicitToken ? "" : credentialOwner();
  if (!explicitToken && cacheOwner !== owner) clearCacheForOwner(owner);
  if (hubURLSignState(owner) === "unsupported") {
    return appendLegacySocketToken(u, token);
  }
  const apiPath = stripSigParam(toHubApiPath(pathWithQuery));
  try {
    const { urls } = await withSignal(requestSignBatch(owner, token, [apiPath], explicitToken), signal);
    if (!explicitToken && !isAuthCurrent(owner, token)) return "";
    return urls[0] ? `${u.protocol}//${u.host}${BASE}${urls[0]}` : "";
  } catch (err) {
    if (isURLSignUnsupportedError(err)) {
      if (!explicitToken) {
        if (!isAuthCurrent(owner, token)) return "";
        urlSignUnsupportedOwner = owner;
      }
      return appendLegacySocketToken(u, token);
    }
    throw err;
  }
}

/** Tokenless SPA route (`/file?...`) for plain links, copied links, and open-in-new-tab without any credential in the URL. */
export function fileOpenRoutePath(apiURL: string, opts?: { download?: boolean; name?: string }): string {
  if (!isHubApiURL(apiURL)) return apiURL;
  const apiPath = stripSigParam(toHubApiPath(apiURL));
  const m = /^\/api\/v1\/machines\/([^/?#]+)\/file\/download\?(.+)$/.exec(apiPath);
  if (m && !opts?.download) {
    const mid = decodeURIComponent(m[1]);
    const q = new URLSearchParams(m[2]);
    const path = q.get("path");
    const cwd = q.get("cwd") ?? "";
    const inline = q.get("inline") === "1";
    if (path) {
      const out = new URLSearchParams({ machine: mid, path });
      if (cwd) out.set("cwd", cwd);
      if (inline) out.set("inline", "1");
      if (opts?.name) out.set("name", opts.name);
      return `${BASE}/file?${out}`;
    }
  }
  const out = new URLSearchParams({ target: apiPath });
  if (opts?.download) out.set("download", "1");
  if (opts?.name) out.set("name", opts.name);
  return `${BASE}/file?${out}`;
}
