(function (config) {
  "use strict";
  const { nonce, desktop, dark, vars, modules } = config;
  document.currentScript.remove();
  const { port1, port2 } = new MessageChannel();
  const send = port1.postMessage.bind(port1);
  const close = port1.close.bind(port1);
  const host = desktop ? parent : parent.parent;
  host.postMessage({ type: "persona.web-bundle", nonce }, "*", [port2]);

  const imports = Object.create(null);
  for (const [key, code] of modules) {
    const type = key.startsWith("json:") ? "application/json" : "text/javascript";
    imports[key] = URL.createObjectURL(new Blob([code], { type }));
  }
  if (modules.length) {
    const map = document.createElement("script");
    map.type = "importmap";
    map.textContent = JSON.stringify({ imports });
    document.head.append(map);
  }
  const urls = Object.values(imports);
  const revoke = URL.revokeObjectURL.bind(URL);
  addEventListener("pagehide", () => {
    for (const url of urls) revoke(url);
    send({ nonce, kind: "closed" });
    close();
  }, { once: true });

  const freeze = Object.freeze;
  const stringify = JSON.stringify;
  const themeListeners = new Set();
  const invalidations = new Set();
  const pending = new Map();
  let snapshot = freeze({ dark, vars: freeze(vars) });
  let sequence = 0;
  let click;
  const eventPhase = Function.prototype.call.bind(Object.getOwnPropertyDescriptor(Event.prototype, "eventPhase").get);
  const messageData = Function.prototype.call.bind(Object.getOwnPropertyDescriptor(MessageEvent.prototype, "data").get);
  addEventListener("click", event => {
    click = event.isTrusted && navigator.userActivation?.isActive ? event : null;
  }, true);
  function request(kind, name, params) {
    return new Promise((resolve, reject) => {
      if (typeof name !== "string") throw new TypeError("Name required");
      const input = stringify(params);
      const id = ++sequence;
      let gesture = false;
      if (kind !== "query") {
        if (!click || !click.isTrusted || !eventPhase(click)) throw new Error("User gesture required");
        click = null;
        gesture = true;
      }
      send({ nonce, kind, id, name, input, gesture });
      pending.set(id, { resolve, reject });
    });
  }
  function subscribe(listeners, callback) {
    if (typeof callback !== "function") throw new TypeError("Callback required");
    listeners.add(callback);
    return () => listeners.delete(callback);
  }
  port1.onmessage = event => {
    const data = messageData(event);
    if (data.nonce !== nonce) return;
    if (data.kind === "theme") {
      const root = document.documentElement.style;
      root.colorScheme = data.dark ? "dark" : "light";
      for (const key of Object.keys(snapshot.vars)) if (!(key in data.vars)) root.removeProperty(key);
      for (const [key, value] of Object.entries(data.vars)) root.setProperty(key, value);
      snapshot = freeze({ dark: data.dark, vars: freeze(data.vars) });
      for (const callback of themeListeners) callback(snapshot);
    } else if (data.kind === "ui.invalidate") {
      for (const callback of invalidations) callback(freeze({ topic: data.kind }));
    } else {
      const call = pending.get(data.id);
      if (!call) return;
      pending.delete(data.id);
      if (data.ok) call.resolve(data.value);
      else if (data.code === "web_bundle_biometric_required") call.reject(Object.assign(new Error("Biometrics required"), { code: data.code }));
      else call.reject(new Error("Request declined"));
    }
  };
  const theme = freeze({
    get dark() { return snapshot.dark; },
    get vars() { return snapshot.vars; },
    get tokens() { return snapshot.vars; },
    subscribe: callback => subscribe(themeListeners, callback),
  });
  Object.defineProperty(window, "persona", { value: freeze({
    theme,
    data: freeze({ query: (name, params) => request("query", name, params) }),
    actions: freeze({ invoke: (name, params) => request("action", name, params) }),
    invokeAction: (name, payload = {}) => request("legacy", name, payload).catch(() => false),
    clipboard: freeze({ copy: (text, opts) => request("copy", "", { text, clearAfterSeconds: opts?.clearAfterSeconds }) }),
    events: freeze({ subscribe(topic, callback) {
      if (topic !== "ui.invalidate") throw new TypeError("Unknown topic");
      return subscribe(invalidations, callback);
    } }),
  }) });
  addEventListener("error", () => send({ nonce, kind: "error" }), { once: true });
  addEventListener("DOMContentLoaded", () => send({ nonce, kind: "ready" }), { once: true });
})
