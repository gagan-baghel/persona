// The web client's service worker (docs/web/web.md "Install as an app"): built on its own to /sw.js (vite.config.ts) and
// registered by lib/pwa.ts. It makes the installed app start fast and still open when the hub can't be reached: the
// shell (index.html) comes from the hub when it answers in time, else from the cache (but anything a layer in front of
// the hub answers with, a redirect, 0/401/403/407/511, reaches the browser; a sign-in page is never cached); hashed assets from the cache.
// A persona.keep-shell message fetches and caches the current shell with its first-screen assets.
// The API is never touched (lib/sw-routes.ts). It also shows what the hub pushes while no page is open (Web Push, #7459,
// lib/sw-push.ts).
import { clickNotification, type ClickClients } from "./lib/sw-click";
import { pushedNotification } from "./lib/sw-push";
import { ASSET_CACHE, ASSET_LIMIT, assetsIn, SHELL_CACHE, SHELL_TIMEOUT_MS, strategy } from "./lib/sw-routes";
import { dropShellIfMissingAsset, isCacheableAsset, isShell, keepCompleteShell, onKeepShellMessage, shellKeeper, shellResponse, trimAssetCache, verifiedCachedShell } from "./lib/sw-shell";

// The tsconfig has the DOM's types, not the worker's: the few this file uses.
interface ExtendableEvent extends Event {
  waitUntil(p: Promise<unknown>): void;
}
interface NotificationEvent extends ExtendableEvent {
  notification: Notification;
  /** The button clicked; "" for the notification itself. */
  action: string;
}
interface FetchEvent extends ExtendableEvent {
  request: Request;
  respondWith(r: Promise<Response>): void;
}
interface PushEvent extends ExtendableEvent {
  data: { json(): unknown } | null;
}
const worker = self as unknown as {
  location: Location;
  registration: ServiceWorkerRegistration;
  skipWaiting(): Promise<void>;
  clients: ClickClients & { claim(): Promise<void> };
  addEventListener(type: "install" | "activate", f: (e: ExtendableEvent) => void): void;
  addEventListener(type: "notificationclick", f: (e: NotificationEvent) => void): void;
  addEventListener(type: "fetch", f: (e: FetchEvent) => void): void;
  addEventListener(type: "message", f: (e: MessageEvent<unknown> & ExtendableEvent) => void): void;
  addEventListener(type: "push", f: (e: PushEvent) => void): void;
};

// Keeps a fresh shell only after all startup assets it references are cached in ASSET_CACHE.
async function keepShell(res: Response) {
  const [shells, assets] = await Promise.all([caches.open(SHELL_CACHE), caches.open(ASSET_CACHE)]);
  return keepCompleteShell(res, shells, assets, (u) => fetch(u), ASSET_LIMIT, assetsIn);
}

// Give the hub the same response budget as a navigation so a stalled fetch cannot block later messages.
const keepNow = shellKeeper(
  () => fetch("/", { cache: "no-cache", signal: AbortSignal.timeout(SHELL_TIMEOUT_MS) }),
  keepShell,
);
worker.addEventListener("message", (e) => onKeepShellMessage(e, keepNow));

// Oldest first: Cache.keys() is in insertion order; never evict assets required by the kept shell.
async function trim(cache: Cache) {
  const keys = await cache.keys();
  if (keys.length <= ASSET_LIMIT) return;
  let keep: Set<string> | undefined;
  try {
    const saved = await (await caches.open(SHELL_CACHE)).match("/", { ignoreVary: true });
    if (saved) keep = new Set(assetsIn(await saved.clone().text()));
  } catch {
    // trim without protection if shell cache cannot be read
  }
  await trimAssetCache(cache, ASSET_LIMIT, keep);
}

worker.addEventListener("install", (e) => {
  e.waitUntil(
    fetch("/", { cache: "no-cache" })
      .then((r) => (isShell(r) ? keepShell(r) : undefined))
      .catch(() => {})
      .then(() => worker.skipWaiting()),
  );
});

worker.addEventListener("activate", (e) => {
  const mine = [SHELL_CACHE, ASSET_CACHE];
  e.waitUntil(
    caches
      .keys()
      .then((names) => Promise.all(names.filter((n) => n.startsWith("persona-") && !mine.includes(n)).map((n) => caches.delete(n))))
      .then(() => worker.clients.claim()),
  );
});

worker.addEventListener("fetch", (e) => {
  const req = e.request;
  switch (strategy(new URL(req.url), worker.location.origin, req.method, req.mode)) {
    case "shell":
      return e.respondWith(shell(e));
    case "asset":
      return e.respondWith(asset(req));
    case "static":
      return e.respondWith(fresh(req));
    // Pass-through requests, including recovery navigations, keep the browser's normal network and redirect handling.
    case "pass":
      return;
  }
});

// Drops the built-in shell and asset caches and unregisters this worker when the hub starts serving a custom web_shell,
// so built-in cached /assets/ never bleed across shells or interfere with custom shell recovery (#15396).
async function dropBuiltInCaches() {
  await Promise.allSettled([caches.delete(SHELL_CACHE), caches.delete(ASSET_CACHE), worker.registration.unregister()]);
}

// When Cookie Store API is available and a custom web_shell cookie is active, skip the cached built-in shell fallback so
// a slow first bundle RPC cannot lose the race to a stale cached built-in page.
async function hasActiveCustomShellCookie(): Promise<boolean> {
  const store = (worker as unknown as {
    cookieStore?: {
      get?: (name: string) => Promise<{ value?: string } | null>;
      getAll?: (name: string) => Promise<Array<{ value?: string }>>;
    };
  }).cookieStore;
  const name = worker.location.protocol === "https:" ? "__Host-persona_web_shell" : "persona_web_shell";
  try {
    let value = "";
    if (store?.getAll) {
      const all = await store.getAll(name);
      if (all.length !== 1) return false;
      value = all[0]?.value ?? "";
    } else if (store?.get) {
      const c = await store.get(name);
      value = c?.value ?? "";
    } else {
      return false;
    }
    const raw = value ? decodeURIComponent(value).trim() : "";
    return Boolean(raw) && raw !== "builtin" && raw !== "default" && raw.includes("/");
  } catch {
    return false;
  }
}

// The hub's shell when it answers within SHELL_TIMEOUT_MS (and it's kept for next time); the cached one when it's slow,
// unreachable or fails; a redirect or 401/403 (an expired sign-in) goes to the browser so it follows it
// (lib/sw-shell.ts). Without a verified bootable cached shell, whatever the hub does.
function shell(e: FetchEvent): Promise<Response> {
  return shellResponse({
    fetch: () => fetch(e.request),
    cached: async () => {
      if (await hasActiveCustomShellCookie()) return undefined;
      const [shells, assets] = await Promise.all([caches.open(SHELL_CACHE), caches.open(ASSET_CACHE)]);
      return verifiedCachedShell(shells, assets, assetsIn);
    },
    keep: keepShell,
    onCustomShell: () => dropBuiltInCaches(),
    waitUntil: (p) => e.waitUntil(p),
    timeoutMs: SHELL_TIMEOUT_MS,
  });
}

async function asset(req: Request): Promise<Response> {
  const cache = await caches.open(ASSET_CACHE);
  // A hashed file is the same whoever asks: keepShell kept it with a plain fetch, the page asks for its module script
  // with an Origin, and a server answering `Vary: Origin` or `Vary: Cookie` would make that a miss.
  // Never serve cached /assets/ when a custom web_shell response arrives.
  const hit = await cache.match(req, { ignoreVary: true });
  if (hit) return hit;
  const r = await fetch(req);
  if (isCacheableAsset(r)) await cache.put(req, r.clone()).then(() => trim(cache)).catch(() => {});
  else if (r.status === 404) {
    await caches.open(SHELL_CACHE).then((shells) => dropShellIfMissingAsset(shells, new URL(req.url).pathname, assetsIn)).catch(() => {});
  }
  return r;
}

// The icons and the manifest: the hub's, kept with the shell; the kept copy when the hub can't be reached.
async function fresh(req: Request): Promise<Response> {
  const cache = await caches.open(SHELL_CACHE);
  try {
    const r = await fetch(req);
    if (isCacheableAsset(r)) await cache.put(req, r.clone()).catch(() => {});
    return r;
  } catch {
    return (await cache.match(req, { ignoreVary: true })) ?? Response.error();
  }
}

// A notification the page had the worker show (lib/notify.ts postNotification: where the page can't make one itself, or
// a permission card's, with Allow / Deny): clicking it brings an open window of the app forward on the agent's
// conversation, or opens one; a button is answered by an open window without bringing it forward (lib/sw-click.ts).
worker.addEventListener("notificationclick", (e) => {
  e.notification.close();
  e.waitUntil(clickNotification(worker.clients, e.notification.data as { url?: string; ix?: string } | null, e.action));
});

// What the hub pushed while no page of the app was open (Web Push, #7459): always shown, as the browser asks of a push
// (userVisibleOnly), under the tag the page gives the same event, so the page takes it back once the event is over.
// Its click is the notificationclick above: the conversation, the card or the to-do it is about.
worker.addEventListener("push", (e) => {
  let raw: unknown;
  try {
    raw = e.data?.json();
  } catch {
    raw = undefined; // not JSON: still a notification, the app's name
  }
  const n = pushedNotification(raw, worker.registration.scope);
  e.waitUntil(worker.registration.showNotification(n.title, n.options));
});
