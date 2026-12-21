// How the service worker (src/sw.ts) answers a page load, kept apart so every branch can be tested without a worker.
// The hub's index.html when it answers in time (kept for next time); the cached shell when the hub is slow, unreachable
// or fails. But when the server deliberately answers the page load with a redirect or "not signed in" (an expired
// sign-in in front of the hub sending the browser to its login page), that answer goes to the browser as is: serving the
// cached shell there would swallow the redirect, and the shell's API calls would then all fail with 401.

export const KEEP_SHELL_MESSAGE = "persona.keep-shell";

/** True when a page load's response is the server sending the browser somewhere else or refusing it. A navigation
 * fetch uses redirect: "manual", so a redirect arrives as an "opaqueredirect" (status 0); `redirected` and a plain 3xx
 * cover a fetch that followed it or a server that answers without one. */
export function mustFollow(r: Response): boolean {
  // 0 / 407 / 511: how a gateway or captive portal in front of the hub answers when it will not pass the request on
  return r.type === "opaqueredirect" || r.redirected || r.status === 0 || (r.status >= 300 && r.status < 400) || [401, 403, 407, 511].includes(r.status);
}

/** True when the hub answered with a custom web_shell extension rather than the built-in shell. */
export function isCustomShell(r: Response): boolean {
  return r.headers.has("X-Persona-Web-Shell");
}

/** Only a fresh, successful, unredirected built-in index.html becomes the cached shell (never a login page or a custom web_shell). */
export function isShell(r: Response): boolean {
  return r.ok && !r.redirected && !isCustomShell(r) && (r.headers.get("Content-Type") ?? "").startsWith("text/html");
}

/** Shares one fetch and cache update among tabs asking at the same time. */
export function shellKeeper(fetchShell: () => Promise<Response>, keep: (r: Response) => Promise<boolean>): () => Promise<boolean> {
  let pending: Promise<boolean> | undefined;
  return () => {
    pending ??= Promise.resolve()
      .then(fetchShell)
      .then((r) => (isShell(r) ? keep(r) : false))
      .catch(() => false)
      .finally(() => { pending = undefined; });
    return pending;
  };
}

/** Handles a keep-shell message, holding the worker open and replying if a port was supplied. */
export function onKeepShellMessage(
  e: { data: unknown; ports: readonly MessagePort[]; waitUntil(p: Promise<unknown>): void },
  run: () => Promise<boolean>,
): void {
  const { data } = e;
  if (typeof data !== "object" || data === null || !("type" in data) || data.type !== KEEP_SHELL_MESSAGE) return;
  e.waitUntil(run().then((ok) => e.ports[0]?.postMessage({ ok })));
}

/** A file worth keeping: a real, unredirected answer that is not a page or a custom web_shell asset. */
export function isCacheableAsset(r: Response): boolean {
  return r.ok && !r.redirected && !isCustomShell(r) && !(r.headers.get("Content-Type") ?? "").startsWith("text/html");
}

export interface CacheLike {
  match(req: RequestInfo | URL, opts?: CacheQueryOptions): Promise<Response | undefined>;
  put(req: RequestInfo | URL, res: Response): Promise<void>;
  delete(req: RequestInfo | URL, opts?: CacheQueryOptions): Promise<boolean>;
  keys(): Promise<readonly Request[]>;
}

/** Evicts the oldest cached assets beyond `limit`, never dropping assets required by the kept shell. */
export async function trimAssetCache(cache: CacheLike, limit: number, keep?: ReadonlySet<string>): Promise<void> {
  const keys = await cache.keys();
  let excess = keys.length - limit;
  if (excess <= 0) return;
  const doomed: Request[] = [];
  for (const key of keys) {
    if (excess <= 0) break;
    if (keep?.has(new URL(key.url, "http://x").pathname)) continue;
    doomed.push(key);
    excess--;
  }
  await Promise.all(doomed.map((k) => cache.delete(k)));
}

/**
 * Keeps a fresh shell only after every startup asset it references is present in `assetCache`.
 * Prevents committing a half-cached shell whose dynamic startup imports would 404 or fail offline.
 */
export async function keepCompleteShell(
  res: Response,
  shellCache: CacheLike,
  assetCache: CacheLike,
  fetcher: (url: string) => Promise<Response>,
  limit: number,
  extractAssets: (html: string) => string[],
): Promise<boolean> {
  const html = await res.clone().text();
  const urls = extractAssets(html);
  if (urls.length === 0) return false;
  let complete = true;
  await Promise.all(
    urls.map(async (u) => {
      if (await assetCache.match(u, { ignoreVary: true })) return;
      try {
        const r = await fetcher(u);
        if (isCacheableAsset(r)) await assetCache.put(u, r);
        else complete = false;
      } catch {
        complete = false;
      }
    }),
  );
  if (complete) await shellCache.put("/", res);
  let keep: ReadonlySet<string> | undefined;
  if (complete) {
    keep = new Set(urls);
  } else {
    try {
      const saved = await shellCache.match("/", { ignoreVary: true });
      if (saved) keep = new Set(extractAssets(await saved.clone().text()));
    } catch {
      // trim without protection if the kept shell cannot be read
    }
  }
  await trimAssetCache(assetCache, limit, keep);
  return complete;
}

/**
 * Returns the cached shell only when every startup asset it needs is still present in `assetCache`.
 * An incomplete cached shell (e.g. written before startup-preload caching or after eviction) is dropped
 * so navigation waits for a fresh shell from the hub instead of booting into a blank page.
 */
export async function verifiedCachedShell(
  shellCache: CacheLike,
  assetCache: CacheLike,
  extractAssets: (html: string) => string[],
): Promise<Response | undefined> {
  const saved = await shellCache.match("/", { ignoreVary: true });
  if (!saved) return undefined;
  const urls = extractAssets(await saved.clone().text());
  if (urls.length === 0) {
    await shellCache.delete("/", { ignoreVary: true }).catch(() => {});
    return undefined;
  }
  const present = await Promise.all(urls.map((u) => assetCache.match(u, { ignoreVary: true })));
  if (present.every(Boolean)) return saved;
  await shellCache.delete("/", { ignoreVary: true }).catch(() => {});
  return undefined;
}

/** Drops the cached shell when a hashed asset it depends on is confirmed missing (404) on the hub. */
export async function dropShellIfMissingAsset(
  shellCache: CacheLike,
  pathname: string,
  extractAssets: (html: string) => string[],
): Promise<boolean> {
  const saved = await shellCache.match("/", { ignoreVary: true });
  if (!saved) return false;
  const urls = extractAssets(await saved.clone().text());
  if (!urls.includes(pathname)) return false;
  return shellCache.delete("/", { ignoreVary: true });
}

/** What to hand the browser for a response mustFollow accepted. A followed redirect can't answer a navigation (its
 * redirect mode is "manual"), so the browser is sent to where it ended up instead. */
export function toBrowser(r: Response): Response {
  return r.redirected && r.url ? Response.redirect(r.url, 302) : r;
}

export interface ShellDeps {
  /** The page load itself (fetch(event.request)). */
  fetch: () => Promise<Response>;
  /** The cached shell, if any. */
  cached: () => Promise<Response | undefined>;
  /** Keeps a fresh shell (and its assets). */
  keep: (r: Response) => Promise<unknown>;
  /** Called when the hub serves a custom web_shell so the worker drops built-in caches and unregisters itself. */
  onCustomShell?: (r: Response) => Promise<unknown>;
  waitUntil: (p: Promise<unknown>) => void;
  timeoutMs: number;
}

export async function shellResponse(d: ShellDeps): Promise<Response> {
  const net = d.fetch().then((r) => {
    if (isCustomShell(r)) {
      if (d.onCustomShell) d.waitUntil(d.onCustomShell(r).catch(() => {}));
    } else if (isShell(r)) {
      d.waitUntil(d.keep(r.clone()).catch(() => {}));
    }
    return r;
  });
  d.waitUntil(net.catch(() => {}));
  const saved = await d.cached();
  if (!saved) return net.then(toBrowser);
  let timer: ReturnType<typeof setTimeout> | undefined;
  const late = new Promise<Response>((resolve) => (timer = setTimeout(() => resolve(saved), d.timeoutMs)));
  try {
    return await Promise.race([
      net.then(
        (r) => (isCustomShell(r) ? toBrowser(r) : r.ok && !r.redirected ? r : mustFollow(r) ? toBrowser(r) : saved),
        () => saved,
      ),
      late,
    ]);
  } finally {
    clearTimeout(timer);
  }
}
