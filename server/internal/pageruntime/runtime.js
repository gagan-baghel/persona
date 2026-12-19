// Published-page browser runtime source (embedded as runtime.min.js via scripts/gen/page_runtime.mjs).
// Executes inline before page scripts to:
//   1. Namespace browser-local storage (localStorage, sessionStorage, storage events,
//      IndexedDB, Cache API) per page; preview pages route localStorage onto sessionStorage.
//   2. Expose window.persona.storage for __state/* and __persona/* with queued calls,
//      local OWNER_REQUIRED visitor guards, a neutral Shadow DOM sign-in icon, and a
//      4-second notice on the first public write; append() adds visitors' entries to the
//      opt-in "guest-append" scope.

export function initPageRuntime(win, cfg) {
  const ns = String(cfg?.n || "");
  let base = String(cfg?.b || "");
  if (base && !base.endsWith("/")) base += "/";
  const preview = Boolean(cfg?.p);
  const tMap = cfg?.t || null;

  if (preview) {
    try {
      const parent = win.parent;
      if (parent && parent !== win && typeof parent.postMessage === "function") {
        parent.postMessage({ type: "persona:artifact-preview-ready" }, "*");
      }
    } catch {}
  }

  const def = Object.defineProperty;
  const enc = encodeURIComponent;
  const R = Reflect;
  const OP = Object.prototype;
  const isFn = (v) => typeof v === "function";
  const isObj = (v) => v !== null && typeof v === "object";
  const isSym = (v) => typeof v === "symbol";
  const reqArgs = (a, n) => { if (a.length < n) throw new TypeError(); };

  const E_OWNER = "OWNER_REQUIRED";
  const E_LOCKED = "STATE_LOCKED";
  const E_CONFLICT = "CONFLICT";
  const E_QUOTA = "QUOTA_EXCEEDED";
  const E_TOO_LARGE = "VALUE_TOO_LARGE";
  const E_KEY = "INVALID_KEY";
  const E_VAL = "INVALID_VALUE";
  const E_RATE = "RATE_LIMITED";
  const E_NOT_FOUND = "NOT_FOUND";
  const E_UNAVAIL = "UNAVAILABLE";
  const E_APPEND_ONLY = "APPEND_ONLY";
  const E_GUEST_OFF = "GUEST_APPEND_DISABLED";
  const GUEST = "guest-append";

  const DEFAULT_STRINGS = [
    "Owner sign-in",
    "Saved to public data — anyone with the link can view it.",
    "Storage is temporarily unavailable. Please try again.",
  ];
  const KEY_RE = /^[A-Za-z0-9._:/-]{1,128}$/;
  const KNOWN_CODES = new Set([
    E_OWNER, E_LOCKED, E_CONFLICT, E_QUOTA, E_TOO_LARGE,
    E_KEY, E_VAL, E_RATE, E_NOT_FOUND, E_UNAVAIL, E_APPEND_ONLY, E_GUEST_OFF,
  ]);
  const STATUS_CODES = {
    400: E_VAL,
    401: E_OWNER,
    403: E_OWNER,
    404: E_NOT_FOUND,
    409: E_CONFLICT,
    413: E_TOO_LARGE,
    429: E_RATE,
  };

  const basePfx = `pg.${ns}.`;
  const lsPfx = preview ? `${basePfx}ls.` : basePfx;
  const ssPfx = preview ? `${basePfx}ss.` : basePfx;
  const noticeKey = `pg_rt.${ns}.pw`;

  function pickStrings() {
    if (!tMap) return DEFAULT_STRINGS;
    const nav = win.navigator;
    const langs = nav?.languages?.length ? nav.languages : nav?.language ? [nav.language] : [];
    let lang = "en";
    for (const raw of langs) {
      if (typeof raw !== "string") continue;
      const p = raw.trim().toLowerCase().split(/[-_]/)[0];
      if (p === "zh") { lang = "zh-Hans"; break; }
      if (p === "ja" || p === "en") { lang = p; break; }
    }
    const chosen = tMap[lang] || tMap.en;
    return Array.isArray(chosen) && chosen.length >= 3 ? chosen : DEFAULT_STRINGS;
  }

  // --- 1. Browser-local storage prefix wrappers ---

  let rawLS = null;
  let rawSS = null;
  try { rawLS = win.localStorage; } catch {}
  try { rawSS = win.sessionStorage; } catch {}

  function defGlobal(name, value) {
    try { def(win, name, { configurable: true, enumerable: true, get: () => value }); } catch {}
  }

  function wrapStorage(raw, pfx) {
    const sProto = win.Storage?.prototype || Object.getPrototypeOf(raw);
    const listKeys = () => {
      const out = [];
      for (let i = 0; i < raw.length; i++) {
        const k = raw.key(i);
        if (k !== null && k.startsWith(pfx)) out.push(k.slice(pfx.length));
      }
      return out;
    };
    const methods = {
      getItem(k) { reqArgs(arguments, 1); return raw.getItem(pfx + String(k)); },
      setItem(k, v) { reqArgs(arguments, 2); raw.setItem(pfx + String(k), String(v)); },
      removeItem(k) { reqArgs(arguments, 1); raw.removeItem(pfx + String(k)); },
      clear() {
        const keys = [];
        for (let i = 0; i < raw.length; i++) {
          const k = raw.key(i);
          if (k !== null && k.startsWith(pfx)) keys.push(k);
        }
        for (const k of keys) raw.removeItem(k);
      },
      key(index) {
        reqArgs(arguments, 1);
        const keys = listKeys();
        const i = Number(index) >>> 0;
        return i < keys.length ? keys[i] : null;
      },
    };
    return new Proxy(raw, {
      get(target, prop) {
        if (isSym(prop)) return R.get(target, prop, target);
        if (prop === "length") return listKeys().length;
        if (Object.hasOwn(methods, prop)) return methods[prop];
        if (prop in OP && prop !== "constructor") return R.get(OP, prop);
        if (sProto && prop in sProto) {
          const v = R.get(target, prop, target);
          return isFn(v) ? v.bind(target) : v;
        }
        const v = raw.getItem(pfx + prop);
        return v === null ? undefined : v;
      },
      set(target, prop, value) {
        if (isSym(prop)) return R.set(target, prop, value, target);
        if (prop === "length") return false;
        raw.setItem(pfx + prop, String(value));
        return true;
      },
      deleteProperty(target, prop) {
        if (isSym(prop)) return R.deleteProperty(target, prop);
        raw.removeItem(pfx + prop);
        return true;
      },
      has(target, prop) {
        if (isSym(prop)) return prop in target;
        if (prop === "length" || Object.hasOwn(methods, prop) || (sProto && prop in sProto) || prop in OP) {
          return true;
        }
        return raw.getItem(pfx + prop) !== null;
      },
      ownKeys(target) {
        const keys = listKeys();
        for (const k of R.ownKeys(target)) {
          const d = R.getOwnPropertyDescriptor(target, k);
          if (d && !d.configurable && !keys.includes(k)) keys.push(k);
        }
        return keys;
      },
      getOwnPropertyDescriptor(target, prop) {
        if (isSym(prop)) return R.getOwnPropertyDescriptor(target, prop);
        const d = R.getOwnPropertyDescriptor(target, prop);
        if (d && !d.configurable) return d;
        const v = raw.getItem(pfx + prop);
        return v === null ? undefined : { value: v, writable: true, enumerable: true, configurable: true };
      },
      defineProperty(target, prop, desc) {
        if (isSym(prop)) return R.defineProperty(target, prop, desc);
        if (desc && "value" in desc) { raw.setItem(pfx + prop, String(desc.value)); return true; }
        return false;
      },
    });
  }

  const lsBackend = preview ? rawSS : rawLS;
  const ssBackend = rawSS;
  const lsProxy = lsBackend ? wrapStorage(lsBackend, lsPfx) : null;
  const ssProxy = ssBackend ? wrapStorage(ssBackend, ssPfx) : null;
  if (lsProxy) defGlobal("localStorage", lsProxy);
  if (ssProxy) defGlobal("sessionStorage", ssProxy);

  if (isFn(win.addEventListener)) {
    const synthetic = new WeakSet();
    win.addEventListener("storage", (e) => {
      if (synthetic.has(e)) return;
      e.stopImmediatePropagation?.();
      if (typeof e.key !== "string") return;

      let stripped = null;
      let area = null;
      const isSS = ssBackend && (e.storageArea === ssBackend || e.storageArea === ssProxy);
      const isLS = lsBackend && (e.storageArea === lsBackend || e.storageArea === lsProxy || e.storageArea == null);
      if (preview) {
        if (isSS || (e.storageArea === lsProxy && lsProxy)) {
          if (e.key.startsWith(lsPfx)) { stripped = e.key.slice(lsPfx.length); area = lsProxy; }
          else if (e.key.startsWith(ssPfx)) { stripped = e.key.slice(ssPfx.length); area = ssProxy; }
        }
      } else if (isSS) {
        if (e.key.startsWith(ssPfx)) { stripped = e.key.slice(ssPfx.length); area = ssProxy; }
      } else if (isLS) {
        if (e.key.startsWith(lsPfx)) { stripped = e.key.slice(lsPfx.length); area = lsProxy; }
      }
      if (stripped === null || !isFn(win.StorageEvent)) return;

      const init = { key: stripped, oldValue: e.oldValue, newValue: e.newValue, url: e.url };
      let ev;
      try {
        ev = new win.StorageEvent("storage", { ...init, storageArea: area });
      } catch {
        ev = new win.StorageEvent("storage", { ...init, storageArea: null });
      }
      if (ev.storageArea !== area) {
        try { def(ev, "storageArea", { value: area, configurable: true }); } catch {}
      }
      synthetic.add(ev);
      win.dispatchEvent(ev);
    }, true);
  }

  let rawIDB = null;
  try { rawIDB = win.indexedDB; } catch {}
  if (rawIDB) {
    defGlobal("indexedDB", new Proxy(rawIDB, {
      get(target, prop) {
        if (prop === "open") {
          return function (name, ver) {
            const p = basePfx + String(name);
            return arguments.length > 1 && ver !== undefined ? target.open(p, ver) : target.open(p);
          };
        }
        if (prop === "deleteDatabase") return (name) => target.deleteDatabase(basePfx + String(name));
        if (prop === "databases") {
          return () => isFn(target.databases)
            ? target.databases().then((list) =>
                (list || [])
                  .filter((d) => typeof d?.name === "string" && d.name.startsWith(basePfx))
                  .map((d) => ({ ...d, name: d.name.slice(basePfx.length) }))
              )
            : Promise.resolve([]);
        }
        const v = R.get(target, prop, target);
        return isFn(v) ? v.bind(target) : v;
      },
    }));
  }

  let rawCaches = null;
  try { rawCaches = win.caches; } catch {}
  if (rawCaches) {
    defGlobal("caches", new Proxy(rawCaches, {
      get(target, prop) {
        if (prop === "open" || prop === "has" || prop === "delete") {
          return (name) => target[prop](basePfx + String(name));
        }
        if (prop === "keys") {
          return () => target.keys().then((ks) =>
            (ks || []).filter((k) => k.startsWith(basePfx)).map((k) => k.slice(basePfx.length))
          );
        }
        if (prop === "match") {
          return (req, opts) => {
            if (opts?.cacheName != null) {
              return target.match(req, { ...opts, cacheName: basePfx + String(opts.cacheName) });
            }
            return target.keys().then(async (ks) => {
              for (const k of ks || []) {
                if (!k.startsWith(basePfx)) continue;
                const hit = await (await target.open(k)).match(req, opts);
                if (hit !== undefined) return hit;
              }
              return undefined;
            });
          };
        }
        const v = R.get(target, prop, target);
        return isFn(v) ? v.bind(target) : v;
      },
    }));
  }

  // --- 2. window.persona.storage client ---

  class PersonaStorageError extends Error {
    constructor(code, message, status, extra) {
      super(message || code);
      this.name = "PersonaStorageError";
      this.code = code;
      this.status = status || 0;
      this.retryable = code === E_UNAVAIL || code === E_RATE;
      if (extra) {
        if ("current" in extra) this.current = extra.current;
        if (extra.retryAfter !== undefined) this.retryAfter = extra.retryAfter;
      }
    }
  }

  const fail = (code, msg, status, extra) => new PersonaStorageError(code, msg, status, extra);
  const utf8Bytes = (s) => new (win.TextEncoder || TextEncoder)().encode(s).byteLength;
  const itemPath = (scope, key) => `__state/${scope}/item?key=${enc(key)}`;
  const num = (a, b) => Number(a ?? b) || 0;

  function checkScope(scope) {
    if (scope !== "mine" && scope !== "public-read" && scope !== GUEST) throw fail(E_VAL, "Invalid scope", 0);
  }
  function checkKey(key) {
    if (typeof key !== "string" || !KEY_RE.test(key) || key.includes("..")) throw fail(E_KEY, "Invalid key", 0);
  }
  function ifMatchHeader(opts) {
    if (opts?.ifMatch === undefined) return null;
    if (typeof opts.ifMatch !== "number" || !Number.isSafeInteger(opts.ifMatch) || opts.ifMatch < 0) {
      throw fail(E_VAL, "Invalid ifMatch", 0);
    }
    return `"${opts.ifMatch}"`;
  }
  function normItem(d, scope) {
    const it = {
      key: d.key,
      scope: d.scope || scope,
      value: d.value,
      rev: d.rev,
      bytes: d.bytes,
      updatedAt: d.updatedAt ?? d.updated_at,
    };
    if (d.by) it.by = d.by;
    return it;
  }
  function parseErr(status, body, headers, scope) {
    const up = typeof body?.code === "string" ? body.code.trim().toUpperCase() : "";
    const code = KNOWN_CODES.has(up) ? up : (STATUS_CODES[status] || E_UNAVAIL);
    const rawMsg = typeof body?.error === "string" ? body.error : typeof body?.message === "string" ? body.message : "";
    const msg = code === E_UNAVAIL && (!rawMsg || /\bhub\b/i.test(rawMsg)) ? pickStrings()[2] : rawMsg || code;
    const extra = {};
    if (code === E_CONFLICT && isObj(body)) {
      const cur = "current" in body ? body.current : "item" in body ? body.item : "latest" in body ? body.latest : undefined;
      if (cur === null) extra.current = null;
      else if (isObj(cur)) extra.current = normItem(cur, scope);
    }
    if (code === E_RATE) {
      const n = body?.retryAfter ?? body?.retry_after ?? body?.retry_after_seconds;
      const hdr = headers?.get?.("retry-after");
      const ra = typeof n === "number" && Number.isFinite(n) && n >= 0
        ? n
        : (hdr != null && hdr.trim() !== "" ? Number(hdr) : NaN);
      if (Number.isFinite(ra) && ra >= 0) extra.retryAfter = ra;
    }
    return fail(code, msg, status, extra);
  }
  async function readJSON(res) {
    const ct = res.headers?.get?.("content-type") || "";
    if (!ct || ct.includes("json")) {
      try { return await res.json(); } catch {}
    }
    return null;
  }

  let mode = "initializing";
  let canWriteMine = false;
  let canWritePublic = false;
  let canAppend = false;
  let sessionPromise = null;
  let used = false;
  let badgeHost = null;
  let badgeQueued = false;
  let noticeShown = false;
  const listeners = new Set();

  const snap = () => ({ mode, canWriteMine, canWritePublic, canAppend });

  function setAuth(nextMode, nextMine, nextPub, nextAppend) {
    const prev = mode;
    mode = nextMode;
    canWriteMine = Boolean(nextMine);
    canWritePublic = Boolean(nextPub);
    canAppend = Boolean(nextAppend);
    if (prev !== mode) {
      for (const fn of [...listeners]) {
        try { fn({ mode }); } catch {}
      }
    }
    syncBadge();
  }

  function mountShadow(css) {
    const doc = win.document;
    const parent = doc && (doc.body || doc.documentElement);
    if (!parent || !isFn(doc.createElement)) return null;
    const host = doc.createElement("div");
    const root = isFn(host.attachShadow) ? host.attachShadow({ mode: "open" }) : host;
    const style = doc.createElement("style");
    style.textContent = css;
    root.appendChild(style);
    parent.appendChild(host);
    return { doc, host, root };
  }

  function badgeOptedOut() {
    const doc = win.document;
    if (!isFn(doc?.querySelectorAll)) return true;
    for (const m of doc.querySelectorAll('meta[name="persona-login-badge"]')) {
      if ((m.getAttribute("content") || "").trim().toLowerCase() === "off") return true;
    }
    return false;
  }

  function removeBadge() {
    try { badgeHost?.remove(); } catch {}
    badgeHost = null;
  }

  function mountBadge() {
    if (!used || preview || mode !== "visitor" || badgeOptedOut()) return removeBadge();
    if (badgeHost?.isConnected) return;
    const m = mountShadow(
      ":host{all:initial;position:fixed;right:12px;bottom:12px;z-index:2147483646}" +
      "button{all:unset;box-sizing:border-box;width:32px;height:32px;border-radius:99px;display:flex;align-items:center;justify-content:center;cursor:pointer;background:rgba(255,255,255,.88);color:#334155;border:1px solid rgba(15,23,42,.12);box-shadow:0 1px 4px rgba(15,23,42,.12);backdrop-filter:blur(8px);opacity:.74;transition:opacity .15s}" +
      "button:hover,button:focus-visible{opacity:1;outline:2px solid #2563eb;outline-offset:2px}" +
      "svg{width:15px;height:15px;display:block}" +
      "@media(prefers-color-scheme:dark){button{background:rgba(24,24,27,.86);color:#e4e4e7;border-color:rgba(255,255,255,.14)}}" +
      "@media(prefers-reduced-motion:reduce){button{transition:none}}"
    );
    if (!m) return;
    const label = pickStrings()[0];
    const btn = m.doc.createElement("button");
    btn.type = "button";
    btn.title = label;
    btn.setAttribute("aria-label", label);
    btn.innerHTML =
      '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
      '<circle cx="5.5" cy="8" r="3"/><path d="M8.5 8H14M12 8v2M14 8v1.5"/></svg>';
    btn.addEventListener("click", () => api.signIn());
    m.root.appendChild(btn);
    badgeHost = m.host;
  }

  function syncBadge() {
    if (!used || preview || mode !== "visitor") return removeBadge();
    const doc = win.document;
    if (!doc) return;
    if (doc.readyState === "loading") {
      if (!badgeQueued && isFn(doc.addEventListener)) {
        badgeQueued = true;
        doc.addEventListener("DOMContentLoaded", () => { badgeQueued = false; mountBadge(); }, { once: true });
      }
      return;
    }
    mountBadge();
  }

  function showPublicNoticeOnce() {
    if (preview || mode !== "owner" || noticeShown) return;
    try { if (rawLS?.getItem(noticeKey) === "1") { noticeShown = true; return; } } catch {}
    noticeShown = true;
    try { rawLS?.setItem(noticeKey, "1"); } catch {}
    const m = mountShadow(
      ":host{all:initial;position:fixed;left:50%;bottom:16px;transform:translateX(-50%);z-index:2147483647;pointer-events:none;max-width:min(calc(100vw - 32px),420px)}" +
      "div{font:13px/1.4 system-ui,sans-serif;padding:8px 14px;border-radius:99px;background:rgba(15,23,42,.88);color:#f8fafc;box-shadow:0 4px 14px rgba(0,0,0,.22);text-align:center}" +
      "@media(prefers-color-scheme:dark){div{background:rgba(39,39,42,.94);color:#fafafa;border:1px solid rgba(255,255,255,.12)}}"
    );
    if (!m) return;
    const pill = m.doc.createElement("div");
    pill.setAttribute("role", "status");
    pill.setAttribute("aria-live", "polite");
    pill.textContent = pickStrings()[1];
    m.root.appendChild(pill);
    win.setTimeout(() => { try { m.host.remove(); } catch {} }, 4000);
  }

  async function send(path, init) {
    try {
      return await win.fetch(base + path, {
        credentials: "same-origin",
        cache: "no-store",
        ...init,
        headers: { "X-Persona-State": "1", Accept: "application/json", ...init?.headers },
      });
    } catch {
      throw fail(E_UNAVAIL, pickStrings()[2], 0);
    }
  }

  // setAppend records what the hub last said about guest entries, so ready reports it.
  function setAppend(on) {
    canAppend = on;
    sessionPromise = Promise.resolve(snap());
  }

  function throwParsed(res, data, scope) {
    const err = parseErr(res.status, data, res.headers, scope);
    if (err.code === E_OWNER && mode === "owner") {
      setAuth("visitor", false, false, canAppend);
      sessionPromise = Promise.resolve(snap());
    }
    if (err.code === E_GUEST_OFF) setAppend(false);
    throw err;
  }

  async function callJSON(path, init, scope) {
    const res = await send(path, init);
    const data = await readJSON(res);
    if (!res.ok) throwParsed(res, data, scope);
    return data;
  }

  function ensureSession() {
    if (sessionPromise) return sessionPromise;
    const p = (async () => {
      const res = await send("__state/_session", { method: "GET" });
      const d = await readJSON(res);
      if (!res.ok) throw parseErr(res.status, d, res.headers);
      setAuth(d?.mode || (preview ? "preview" : "visitor"), d?.canWriteMine ?? d?.can_write_mine,
        d?.canWritePublic ?? d?.can_write_public, d?.canAppend ?? d?.can_append);
      return snap();
    })();
    sessionPromise = p;
    p.catch(() => { if (sessionPromise === p) sessionPromise = null; });
    return p;
  }

  function requireOwner(scope, write) {
    if (mode === "visitor" && (scope === "mine" || write)) {
      throw fail(E_OWNER, "Owner sign-in is required", 403);
    }
  }

  const isMiss404 = (d) =>
    (typeof d?.code === "string" && d.code.trim().toUpperCase() === "KEY_NOT_FOUND") || d?.found === false;

  const api = {
    get ready() { used = true; return ensureSession(); },
    get mode() { return mode; },
    signIn(opts) {
      if (preview) return;
      const loc = win.location;
      const ret = typeof opts?.returnTo === "string" && opts.returnTo
        ? opts.returnTo
        : loc ? loc.pathname + loc.search + loc.hash : base || "/";
      const url = `${base}__persona/login?return_to=${enc(ret)}`;
      if (isFn(loc?.assign)) loc.assign(url);
      else if (loc) loc.href = url;
    },
    async signOut() {
      if (preview) return;
      await ensureSession();
      const res = await send("__persona/logout", { method: "POST" });
      if (!res.ok && res.status !== 204 && res.status !== 401) {
        throw parseErr(res.status, await readJSON(res), res.headers);
      }
      setAuth("visitor", false, false, canAppend);
      sessionPromise = Promise.resolve(snap());
    },
    async get(scope, key) {
      checkScope(scope);
      checkKey(key);
      await ensureSession();
      requireOwner(scope, false);
      const res = await send(itemPath(scope, key), { method: "GET" });
      if (res.status === 204) return null;
      const d = await readJSON(res);
      if (res.status === 404) {
        if (isMiss404(d)) return null;
        throwParsed(res, d, scope);
      }
      if (!res.ok) throwParsed(res, d, scope);
      if (d === null || d.found === false || d.item === null) return null;
      return normItem(isObj(d.item) ? d.item : d, scope);
    },
    async getMany(scope, keys) {
      checkScope(scope);
      if (!Array.isArray(keys)) throw fail(E_KEY, "Invalid keys", 0);
      if (keys.length > 50) throw fail(E_VAL, "At most 50 keys", 0);
      for (const k of keys) checkKey(k);
      await ensureSession();
      requireOwner(scope, false);
      if (!keys.length) return {};
      const d = await callJSON(`__state/${scope}/batch-get`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ keys }),
      }, scope);
      const out = {};
      if (Array.isArray(d?.items)) {
        for (const it of d.items) if (isObj(it) && typeof it.key === "string") out[it.key] = normItem(it, scope);
      } else if (isObj(d?.items)) {
        for (const k of Object.keys(d.items)) if (isObj(d.items[k])) out[k] = normItem(d.items[k], scope);
      } else if (isObj(d)) {
        for (const k of Object.keys(d)) if (isObj(d[k]) && "rev" in d[k]) out[k] = normItem(d[k], scope);
      }
      return out;
    },
    async set(scope, key, value, opts) {
      checkScope(scope);
      if (scope === GUEST) throw fail(E_APPEND_ONLY, "Use append() to add a guest-append entry", 0);
      checkKey(key);
      const im = ifMatchHeader(opts);
      let json;
      try { json = JSON.stringify(value); } catch { throw fail(E_VAL, "Value must be JSON", 0); }
      if (json === undefined) throw fail(E_VAL, "Value must be JSON", 0);
      if (utf8Bytes(json) > 262144) throw fail(E_TOO_LARGE, "Value exceeds 256 KiB", 413);
      await ensureSession();
      requireOwner(scope, true);
      const headers = { "Content-Type": "application/json" };
      if (im !== null) headers["If-Match"] = im;
      const d = await callJSON(itemPath(scope, key), {
        method: "PUT",
        headers,
        body: `{"value":${json}}`,
      }, scope);
      if (scope === "public-read") showPublicNoticeOnce();
      return normItem(d, scope);
    },
    // append adds one entry to the page's "guest-append" scope, when the owner has turned it on (ready's
    // canAppend): anyone may call it, the hub picks a time-ordered key, and nobody can change the entry later.
    async append(scope, value, opts) {
      if (scope !== GUEST) throw fail(E_VAL, "append() adds to the guest-append scope", 0);
      const prefix = opts?.prefix ?? "";
      if (prefix !== "" && (typeof prefix !== "string" || prefix.length > 102 || prefix.includes("..") || !KEY_RE.test(prefix))) {
        throw fail(E_KEY, "Invalid prefix", 0);
      }
      let json;
      try { json = JSON.stringify(value); } catch { throw fail(E_VAL, "Value must be JSON", 0); }
      if (json === undefined) throw fail(E_VAL, "Value must be JSON", 0);
      if (utf8Bytes(json) > 4096) throw fail(E_TOO_LARGE, "Value exceeds 4 KiB", 413);
      await ensureSession();
      const d = await callJSON(`__state/${GUEST}/append`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: `{"value":${json}${prefix ? `,"prefix":${JSON.stringify(prefix)}` : ""}}`,
      }, scope);
      if (!canAppend) setAppend(true);
      return normItem(d, scope);
    },
    async delete(scope, key, opts) {
      checkScope(scope);
      checkKey(key);
      const im = ifMatchHeader(opts);
      await ensureSession();
      requireOwner(scope, true);
      const headers = im !== null ? { "If-Match": im } : {};
      const res = await send(itemPath(scope, key), { method: "DELETE", headers });
      if (res.status === 204) return { deleted: true };
      const d = await readJSON(res);
      if (res.status === 404) {
        if (isMiss404(d)) return { deleted: false };
        throwParsed(res, d, scope);
      }
      if (!res.ok) throwParsed(res, d, scope);
      return { deleted: Boolean(d?.deleted ?? true) };
    },
    async list(scope, opts) {
      checkScope(scope);
      const params = new URLSearchParams();
      if (opts) {
        if (opts.prefix !== undefined && opts.prefix !== "") {
          if (typeof opts.prefix !== "string") throw fail(E_VAL, "Invalid prefix", 0);
          params.set("prefix", opts.prefix);
        }
        if (opts.limit !== undefined) {
          if (typeof opts.limit !== "number" || !Number.isInteger(opts.limit) || opts.limit < 1) {
            throw fail(E_VAL, "Invalid limit", 0);
          }
          params.set("limit", String(opts.limit));
        }
        if (opts.cursor !== undefined && opts.cursor !== "") {
          if (typeof opts.cursor !== "string") throw fail(E_VAL, "Invalid cursor", 0);
          params.set("cursor", opts.cursor);
        }
        if (opts.includeValues === true) params.set("include_values", "1");
      }
      await ensureSession();
      requireOwner(scope, false);
      const qs = params.toString();
      const d = await callJSON(`__state/${scope}/list${qs ? "?" + qs : ""}`, { method: "GET" }, scope);
      const items = (Array.isArray(d?.items) ? d.items : []).map((it) => {
        const row = { key: it.key, rev: it.rev, bytes: it.bytes, updatedAt: it.updatedAt ?? it.updated_at };
        if ("value" in it) row.value = it.value;
        if (it.by) row.by = it.by;
        return row;
      });
      return { items, nextCursor: (d?.nextCursor ?? d?.next_cursor) || null };
    },
    async quota() {
      await ensureSession();
      if (mode === "visitor") throw fail(E_OWNER, "Owner sign-in is required", 403);
      const d = await callJSON("__state/_quota", { method: "GET" });
      return {
        usedBytes: num(d.usedBytes, d.used_bytes),
        maxBytes: num(d.maxBytes, d.max_bytes),
        usedKeys: num(d.usedKeys, d.used_keys),
        maxKeys: num(d.maxKeys, d.max_keys),
        maxValueBytes: num(d.maxValueBytes, d.max_value_bytes),
      };
    },
    onAuthChange(listener) {
      if (!isFn(listener)) throw new TypeError("Listener must be a function");
      listeners.add(listener);
      return () => { listeners.delete(listener); };
    },
  };

  const personaObj = isObj(win.persona) ? win.persona : {};
  def(personaObj, "storage", {
    configurable: true,
    enumerable: true,
    get() {
      if (!used) {
        used = true;
        ensureSession().catch(() => {});
      }
      return api;
    },
  });
  win.persona = personaObj;
}
