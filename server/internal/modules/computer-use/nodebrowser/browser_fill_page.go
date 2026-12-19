package nodebrowser

// browserSecretModeJS is prepended to a browser call that fills secrets (browser_fill.go), or that runs while an earlier
// call's fields are not cleared yet. __personaSecretModeInit(sock, refs, frames) gives the assistant's script a task, a
// page and a taskSpace of its own:
//
//   - page.fill(target, {secret: "<reference>", otp?: true}) focuses the target, marks it (fillTargetAttr) and asks
//     the node on sock to fill it; the node fills it from a process of its own, so the value never enters this one.
//     Only references in refs, the string literals the manager read in the script and the user approved, are asked.
//     When the focus is inside a frame this process cannot read (another origin), it marks that frame's element
//     instead and asks with frame: true, only when frames (the manager sent the items' websites); the node reads the
//     frame's origin and fills inside it itself (browser_fill_frame.go). This process never reaches into the frame.
//   - Navigation, waits, clicks, plain typing and snapshots go through as they are; page JavaScript (evaluate,
//     waitForFunction), CDP, fetch, events, screenshots, drag and drop, files, clipboard paste and key chords with a
//     modifier are refused, on every page the task gives.
//
// It is plain JS in the node's wrapper, written before the script runs: what it captures, the script cannot change.
// It is no sandbox (the script can import node:child_process); it keeps the direct and accidental paths shut.
const browserSecretModeJS = `
function __personaSecretModeInit(sockPath, refs, frames) {
  const nativeApply = Reflect.apply;
  const nativeArrayIsArray = Array.isArray;
  const nativeArrayMap = Array.prototype.map;
  const nativeCreate = Object.create;
  const nativeError = Error;
  const nativeFreeze = Object.freeze;
  const nativeIndexOf = String.prototype.indexOf;
  const nativeJSONParse = JSON.parse;
  const nativeJSONStringify = JSON.stringify;
  const nativeKeys = Object.keys;
  const nativePromise = Promise;
  const nativeRegExpTest = RegExp.prototype.test;
  const nativeSet = Set;
  const nativeSetHas = Set.prototype.has;
  const nativeSlice = String.prototype.slice;
  const nativeString = String;
  const nativeWeakMap = WeakMap;
  const nativeWeakMapGet = WeakMap.prototype.get;
  const nativeWeakMapHas = WeakMap.prototype.has;
  const nativeWeakMapSet = WeakMap.prototype.set;
  const allowed = new nativeSet(nativeArrayIsArray(refs) ? refs : []);
  const framesAsked = frames === true;
  const toSafe = new nativeWeakMap();
  const toRaw = new nativeWeakMap();
  const chord = /(^|\+)\s*(control|ctrl|meta|command|cmd|alt|option|controlormeta)\s*\+/i;
  const targetAttr = "data-persona-fill-target";
  let modules = null;

  const refused = (what) => {
    const e = new nativeError("browser_secret_mode: " + what + " is off in a browser_run call that fills secrets" +
      (allowed.size ? "" : " (fields filled by an earlier call are not cleared yet)") + "; do it in another call");
    e.code = "browser_secret_mode";
    return e;
  };
  const deny = (what) => async () => { throw refused(what); };
  const isPage = (v) => v !== null && typeof v === "object" && typeof v.goto === "function" && typeof v.snapshot === "function";
  const has = (map, key) => nativeApply(nativeWeakMapHas, map, [key]);
  const get = (map, key) => nativeApply(nativeWeakMapGet, map, [key]);
  const unwrap = (v) => (v !== null && typeof v === "object" && has(toRaw, v)) ? get(toRaw, v) : v;

  function wrapResult(v) {
    if (isPage(v)) return safePage(v);
    if (nativeArrayIsArray(v)) return nativeApply(nativeArrayMap, v, [wrapResult]);
    if (v !== null && typeof v === "object" && isPage(v.page)) {
      const copy = {};
      for (const k of nativeKeys(v)) copy[k] = k === "page" ? safePage(v.page) : v[k];
      return copy;
    }
    return v;
  }

  // through calls fn on raw with the script's own objects swapped back, and wraps what it gives.
  function through(raw, fn) {
    return (...args) => {
      const out = nativeApply(fn, raw, nativeApply(nativeArrayMap, args, [unwrap]));
      return out !== null && typeof out === "object" && typeof out.then === "function" ? out.then(wrapResult) : wrapResult(out);
    };
  }

  const noChord = (args, what) => {
    for (const a of args) {
      if (typeof a === "string" && nativeApply(nativeRegExpTest, chord, [a])) throw refused(what + " with a modifier key (" + a + ")");
    }
  };

  function ask(request) {
    return new nativePromise((resolve, reject) => {
      const go = async () => {
        if (!modules) modules = { net: await import("node:net"), crypto: await import("node:crypto") };
        const socket = modules.net.createConnection(sockPath);
        let buf = "";
        let settled = false;
        const settle = (f, v) => { if (!settled) { settled = true; f(v); } };
        socket.setEncoding("utf8");
        socket.on("data", (chunk) => {
          buf += chunk;
          const i = nativeApply(nativeIndexOf, buf, ["\n"]);
          if (i < 0) return;
          socket.end();
          try { settle(resolve, nativeJSONParse(nativeApply(nativeSlice, buf, [0, i]))); } catch (e) { settle(reject, e); }
        });
        socket.on("error", (e) => settle(reject, new nativeError("secret: the node's fill channel failed: " + nativeString(e && e.message || e))));
        socket.on("close", () => settle(reject, new nativeError("secret: the node closed the fill channel without an answer")));
        socket.write(nativeJSONStringify(request) + "\n");
      };
      go().catch(reject);
    });
  }

  async function secretFill(raw, rawFocus, rawEvaluate, target, opts) {
    const ref = opts.secret;
    if (typeof ref !== "string" || !nativeApply(nativeSetHas, allowed, [ref])) {
      throw new nativeError("secret: only a reference written as a string literal in this script can be filled, as approved (op://vault/item/field)");
    }
    if ("otp" in opts && typeof opts.otp !== "boolean") throw new nativeError("secret: otp is true or false");
    const label = raw.label;
    if (typeof label !== "string" || label === "") throw new nativeError("secret: adopt the page first (task.adopt), then fill it");
    if (!modules) modules = { net: await import("node:net"), crypto: await import("node:crypto") };
    const nonce = "f" + modules.crypto.randomBytes(16).toString("hex");
    await nativeApply(rawFocus, raw, [target]);
    // Focus is followed into open shadow roots and same-origin frames. A frame of another origin is marked for the
    // node to fill inside when the manager sent the items' websites (frames); otherwise it is refused, its origin,
    // read from its src, only a hint for the message.
    const tagged = await nativeApply(rawEvaluate, raw, [(a) => {
      let doc = document, el = doc.activeElement;
      for (;;) {
        if (el && el.shadowRoot && el.shadowRoot.activeElement) { el = el.shadowRoot.activeElement; continue; }
        if (!el || (el.tagName !== "IFRAME" && el.tagName !== "FRAME")) break;
        let inner = null;
        try { inner = el.contentDocument; } catch (e) {}
        if (!inner) {
          if (a.frames) {
            el.setAttribute(a.attr, a.nonce); // the frame that holds the focus: the node fills inside it, or refuses
            return { code: "inframe" };
          }
          let origin = "";
          try { origin = new URL(el.src, location.href).origin; } catch (e) {}
          return { code: "frame", origin: origin === location.origin || origin === "null" ? "" : String(origin).slice(0, 200) };
        }
        doc = inner;
        el = doc.activeElement;
      }
      if (!el || el === doc.body || el === doc.documentElement) return { code: "none" };
      el.setAttribute(a.attr, a.nonce);
      return { code: "ok" };
    }, { attr: targetAttr, nonce, frames: framesAsked }]);
    const code = tagged && tagged.code;
    if (code === "frame") {
      const origin = typeof tagged.origin === "string" && tagged.origin !== "" ? " (" + tagged.origin + ")" : "";
      throw new nativeError("secret: the field is inside a frame of another origin" + origin + "; Persona fills only frames of the page's own origin");
    }
    if (code !== "ok" && code !== "inframe") throw new nativeError("secret: that target could not be focused");
    const answer = await ask({ label, nonce, ref, otp: opts.otp === true, frame: code === "inframe" });
    if (!answer || answer.ok !== true) {
      const e = new nativeError("secret: " + nativeString(answer && answer.error || "not filled"));
      e.code = answer && answer.code || "secret_fill_failed";
      throw e;
    }
    return { filled: true };
  }

  const pageThrough = ["url", "title", "info", "snapshot", "goto", "reload", "waitForURL", "waitForSelector", "waitForLoadState",
    "waitForTimeout", "waitForEvent", "click", "dblclick", "hover", "selectOption", "focus", "close", "acceptDialog", "dismissDialog"];
  const pageDenied = ["evaluate", "evaluateHandle", "waitForFunction", "cdp", "fetch", "events", "screenshot", "dragAndDrop",
    "setInputFiles", "waitForFileChooser", "content", "exposeFunction", "addInitScript", "pdf", "route", "$", "$$", "$eval", "$$eval"];

  function safePage(raw) {
    if (has(toSafe, raw)) return get(toSafe, raw);
    const out = nativeCreate(null);
    for (const k of pageThrough) if (typeof raw[k] === "function") out[k] = through(raw, raw[k]);
    for (const k of pageDenied) out[k] = deny("page." + k);
    const rawFill = raw.fill, rawPress = raw.press, rawFocus = raw.focus, rawEvaluate = raw.evaluate;
    out.fill = async (target, value, ...rest) => {
      if (value !== null && typeof value === "object") return secretFill(raw, rawFocus, rawEvaluate, target, value);
      return nativeApply(rawFill, raw, [target, value, ...rest]);
    };
    out.press = async (...args) => { noChord(args, "page.press"); return nativeApply(rawPress, raw, args); };
    const kb = raw.keyboard || {};
    const kbPress = kb.press, kbType = kb.type, kbInsert = kb.insertText;
    out.keyboard = nativeFreeze({
      press: async (...args) => { noChord(args, "keyboard.press"); return nativeApply(kbPress, kb, args); },
      type: async (...args) => nativeApply(kbType, kb, args),
      insertText: async (...args) => nativeApply(kbInsert, kb, args),
      down: deny("keyboard.down"),
      up: deny("keyboard.up"),
      paste: deny("keyboard.paste"),
    });
    const mouse = raw.mouse || {};
    const m = nativeCreate(null);
    for (const k of ["click", "dblclick", "move", "wheel", "down", "up"]) if (typeof mouse[k] === "function") m[k] = through(mouse, mouse[k]);
    out.mouse = nativeFreeze(m);
    for (const k of ["label", "spaceId", "openedBy", "targetId"]) out[k] = raw[k];
    nativeFreeze(out);
    nativeApply(nativeWeakMapSet, toSafe, [raw, out]);
    nativeApply(nativeWeakMapSet, toRaw, [out, raw]);
    return out;
  }

  function safeTask(raw) {
    if (raw === null || typeof raw !== "object") return raw;
    if (has(toSafe, raw)) return get(toSafe, raw);
    const out = nativeCreate(null);
    for (const k of ["page", "userPage", "pages", "tabs", "newPage", "adopt", "release", "waitForControl", "handOff", "finish"]) {
      if (typeof raw[k] === "function") out[k] = through(raw, raw[k]);
    }
    out.cdp = deny("task.cdp");
    for (const k of ["spaceId", "name", "ownership"]) out[k] = raw[k];
    nativeFreeze(out);
    nativeApply(nativeWeakMapSet, toSafe, [raw, out]);
    nativeApply(nativeWeakMapSet, toRaw, [out, raw]);
    return out;
  }

  return nativeFreeze({
    page: safePage,
    task: safeTask,
    taskSpace: (open) => (...args) => nativeApply(open, undefined, args).then(safeTask),
  });
}
`
