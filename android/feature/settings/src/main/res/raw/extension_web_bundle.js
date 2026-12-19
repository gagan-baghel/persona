(function (config) {
  "use strict";
  const {nonce, theme, modules} = config;
  const script = document.currentScript;
  const bridge = window.personaBundleTransport;
  const send = bridge.postMessage.bind(bridge);
  Reflect.deleteProperty(window, "personaBundleTransport");
  const stringify = JSON.stringify;
  const parse = JSON.parse;
  const freeze = Object.freeze;
  const envelope = '{"nonce":' + stringify(nonce) + ',';
  const pending = new Map();
  const themes = new Set();
  const changes = new Set();
  const eventPhase = Function.prototype.call.bind(Object.getOwnPropertyDescriptor(Event.prototype, "eventPhase").get);
  const snapshot = value => freeze({dark: value.dark, tokens: freeze(value.tokens), vars: value.tokens});
  let current = snapshot(theme);
  let click;
  let sequence = 0;

  const imports = Object.create(null);
  for (const [name, source] of Object.entries(modules)) {
    const type = name.startsWith("json:") ? "application/json" : "text/javascript";
    imports[name] = URL.createObjectURL(new Blob([source], {type}));
  }
  if (Object.keys(imports).length) {
    const map = document.createElement("script");
    map.type = "importmap";
    map.nonce = script.nonce;
    map.textContent = stringify({imports});
    document.head.appendChild(map);
  }
  script.remove();
  const revoke = URL.revokeObjectURL.bind(URL);
  addEventListener("pagehide", () => {
    for (const url of Object.values(imports)) revoke(url);
    send(envelope + '"kind":"closed"}');
  }, {once: true});
  for (const name of ["RTCPeerConnection", "webkitRTCPeerConnection", "open"]) {
    Object.defineProperty(window, name, {value: undefined, configurable: false, writable: false});
  }
  for (const name of ["copy", "cut"]) addEventListener(name, event => event.preventDefault(), true);
  addEventListener("click", event => {
    click = event.isTrusted && navigator.userActivation?.isActive ? event : null;
  }, true);
  function request(kind, name, params) {
    return new Promise((resolve, reject) => {
      if (typeof name !== "string") throw new TypeError("Name required");
      const gesture = kind !== "query";
      if (gesture) {
        if (!click || !click.isTrusted || !eventPhase(click)) throw new Error("User gesture required");
        click = null;
      }
      const input = stringify(params);
      const id = ++sequence;
      const message = '"id":' + id + ',"kind":' + stringify(kind) + ',"name":' + stringify(name) +
        ',"gesture":' + gesture + (input === undefined ? "" : ',"params":' + input) + '}';
      if (message.length > (gesture ? 16384 : 65536)) throw new Error("Request too large");
      send(envelope + message);
      pending.set(id, {resolve, reject});
    });
  }
  function subscribe(listeners, callback) {
    if (typeof callback !== "function") throw new TypeError("Callback required");
    listeners.add(callback);
    return () => listeners.delete(callback);
  }
  bridge.onmessage = event => {
    const message = parse(event.data);
    if (message.nonce !== nonce) return;
    if (message.kind === "theme") {
      current = snapshot(message.theme);
      const root = document.documentElement.style;
      root.colorScheme = current.dark ? "dark" : "light";
      for (const [key, value] of Object.entries(current.tokens)) root.setProperty(key, value);
      for (const listener of themes) listener(current);
    } else if (message.kind === "ui.invalidate") {
      for (const listener of changes) listener(freeze({topic: message.kind}));
    } else {
      const call = pending.get(message.id);
      if (!call) return;
      pending.delete(message.id);
      if (message.ok) call.resolve(message.value);
      else call.reject(new Error("Request declined"));
    }
  };
  Object.defineProperty(window, "persona", {value: freeze({
    data: freeze({query: (name, params) => request("query", name, params)}),
    actions: freeze({invoke: (name, params) => request("action", name, params)}),
    invokeAction: (name, payload = {}) => request("legacy", name, payload),
    clipboard: freeze({copy: (text, opts) => request("copy", "", {
      text, sensitive: opts?.sensitive, clearAfterSeconds: opts?.clearAfterSeconds
    })}),
    events: freeze({subscribe(topic, callback) {
      if (topic !== "ui.invalidate") throw new TypeError("Unknown topic");
      return subscribe(changes, callback);
    }}),
    theme: freeze({
      get dark() { return current.dark; },
      get tokens() { return current.tokens; },
      get vars() { return current.vars; },
      subscribe: callback => subscribe(themes, callback)
    })
  })});
  send(envelope + '"kind":"ready"}');
})
