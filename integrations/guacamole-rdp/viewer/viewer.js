import { viewerMessages } from "./messages.js";

const location = new URL(window.location.href);
const { locale, text } = viewerMessages(location.searchParams.get("lang"), navigator.language);
const machine = location.searchParams.get("machine") ?? "";
const manager = location.searchParams.get("manager");
const validMachine = /^[a-z0-9][a-z0-9._-]{0,62}$/.test(machine);
const secure = location.protocol === "https:";
const clientLibrary = window.Guacamole;
const canConnect = validMachine && secure && Boolean(clientLibrary?.WebSocketTunnel && clientLibrary.Client);
const api = new URL("../v1/extensions/guacamole-rdp/", location);
const back = document.getElementById("back");
const desktop = document.getElementById("desktop");
const status = document.getElementById("status");
const control = document.getElementById("control");
const disconnect = document.getElementById("disconnect");
const reconnect = document.getElementById("reconnect");
const keyboardHelp = document.getElementById("keyboard-help");

document.documentElement.lang = locale;
document.title = `${text.title} · Persona`;
document.getElementById("title").textContent = text.title;
back.textContent = validMachine ? text.back : text.home;
back.href = new URL(validMachine ? `../../machines/${encodeURIComponent(machine)}/management` : "../../", location).href;
reconnect.textContent = text.reconnect;
keyboardHelp.textContent = text.keyboardHelp;

let launch;
let session;
let resizeTimer;
let resumeAfterHistory = false;

function browserToken() {
  // The Persona web app restores any legacy sign-in before it opens the viewer.
  try {
    return localStorage.getItem("persona.token") || "";
  } catch {
    return "";
  }
}

function viewport() {
  const width = desktop.clientWidth;
  const height = desktop.clientHeight;
  const scale = Math.min(window.devicePixelRatio || 1, 2, 4096 / Math.max(width, height, 1));
  return {
    width: Math.max(2, Math.round(width * scale / 2) * 2),
    height: Math.max(2, Math.round(height * scale / 2) * 2),
    dpi: Math.max(48, Math.round(96 * scale)),
  };
}

function fit(current) {
  const width = current.display.getWidth();
  const height = current.display.getHeight();
  if (width && height && desktop.clientWidth && desktop.clientHeight) {
    current.display.scale(Math.min(desktop.clientWidth / width, desktop.clientHeight / height));
  }
}

function resize(current) {
  if (session !== current || !current.live) return;
  const { width, height } = viewport();
  if (width === current.width && height === current.height) return;
  current.width = width;
  current.height = height;
  current.client.sendSize(width, height);
}

function showDesktop(current) {
  if (session !== current) return;
  fit(current);
  if (current.live || !current.connected || !current.display.getWidth() || !current.display.getHeight()) return;
  clearTimeout(current.timer);
  current.live = true;
  setControl(current, false);
  control.hidden = false;
  disconnect.textContent = text.disconnect;
  resize(current);
}

function releasePointer(current) {
  if (!current.pointer) return;
  current.client.sendMouseState(new clientLibrary.Mouse.State(current.pointer), true);
  current.pointer = null;
}

function setControl(current, enabled) {
  if (current.controlling && !enabled) {
    current.keyboard.reset();
    releasePointer(current);
    current.display.showCursor(false);
  }
  current.controlling = enabled;
  desktop.toggleAttribute("data-active", enabled);
  control.toggleAttribute("data-active", enabled);
  control.textContent = enabled ? text.stopControl : text.takeControl;
  control.title = enabled ? text.keyboardHelp : "";
  keyboardHelp.hidden = !enabled;
  status.textContent = enabled ? text.controlling : text.viewing;
  if (enabled) current.view.focus({ preventScroll: true });
}

function end(message, mayRetry = canConnect) {
  const active = document.activeElement;
  const restoreFocus = active === control || active === disconnect || desktop.contains(active);
  if (launch) {
    const previous = launch;
    launch = undefined;
    previous.abort();
  }
  if (session) {
    const previous = session;
    session = undefined;
    clearTimeout(previous.timer);
    previous.view.remove();
    previous.keyboard.reset();
    try {
      previous.client.disconnect();
    } catch {
      // The browser may have closed the socket while the client was still disconnecting.
      previous.tunnel.disconnect();
    }
  }
  clearTimeout(resizeTimer);
  desktop.removeAttribute("data-active");
  control.removeAttribute("data-active");
  keyboardHelp.hidden = true;
  control.hidden = true;
  disconnect.hidden = true;
  reconnect.hidden = !mayRetry;
  status.textContent = message;
  if (restoreFocus) (mayRetry ? reconnect : back).focus();
}

function bindInput(current) {
  const { client, display, keyboard, view } = current;

  function sendPointer(event) {
    if (session !== current || !current.controlling) return;
    if (event.type === "mousedown") view.focus({ preventScroll: true });
    current.pointer = { x: event.state.x, y: event.state.y };
    display.showCursor(true);
    client.sendMouseState(event.state, true);
  }

  const mouse = new clientLibrary.Mouse(view);
  mouse.onEach(["mousedown", "mousemove", "mouseup"], sendPointer);
  mouse.on("mouseout", () => {
    if (current.controlling) releasePointer(current);
    display.showCursor(false);
  });
  const touch = new clientLibrary.Mouse.Touchscreen(view);
  touch.onEach(["mousedown", "mousemove", "mouseup"], sendPointer);

  keyboard.onkeydown = (keysym) => {
    if (session !== current || !current.controlling) return true;
    client.sendKeyEvent(1, keysym);
    return false;
  };
  keyboard.onkeyup = (keysym) => {
    if (session === current && current.controlling) client.sendKeyEvent(0, keysym);
  };
  view.addEventListener("blur", () => {
    if (session !== current || !current.controlling) return;
    keyboard.reset();
    releasePointer(current);
  });
  view.addEventListener("keydown", (event) => {
    if (!current.controlling || !(event.key === "Escape" && event.altKey && event.shiftKey)) return;
    event.preventDefault();
    event.stopImmediatePropagation();
    setControl(current, false);
    control.focus();
  }, true);
}

function connect(token, grant) {
  const url = new URL("tunnel", api);
  url.protocol = "wss:";
  const tunnel = new clientLibrary.WebSocketTunnel(url.href);
  const client = new clientLibrary.Client(tunnel);
  const display = client.getDisplay();
  const view = display.getElement();
  const size = viewport();
  const current = {
    client, tunnel, display, view, keyboard: new clientLibrary.Keyboard(view),
    pointer: null, controlling: false, connected: false, live: false, width: size.width, height: size.height,
  };
  view.tabIndex = -1;
  view.setAttribute("role", "region");
  view.setAttribute("aria-label", text.title);
  view.setAttribute("aria-describedby", keyboardHelp.id);
  desktop.append(view);
  session = current;
  bindInput(current);

  // Guacamole reports errors before marking the tunnel closed. Let it finish that transition first.
  const ended = () => queueMicrotask(() => {
    if (session === current) end(current.live ? text.lost : text.failed);
  });
  current.timer = setTimeout(ended, 30_000);
  client.onerror = ended;
  tunnel.onerror = ended;
  tunnel.onstatechange = (state) => {
    if (state === clientLibrary.Tunnel.State.CLOSED) ended();
  };
  display.onresize = () => showDesktop(current);
  client.onstatechange = (state) => {
    if (session !== current) return;
    if (state === clientLibrary.Client.State.WAITING) status.textContent = text.waiting;
    if (state === clientLibrary.Client.State.CONNECTED) {
      current.connected = true;
      showDesktop(current);
    }
    if (state === clientLibrary.Client.State.DISCONNECTED) ended();
  };

  // Hub authenticates the tunnel using its normal browser WebSocket contract. Only the grant and
  // viewport identify the requested connection to the extension. Guacamole's token stays server-side.
  const params = new URLSearchParams({
    token,
    grant,
    GUAC_WIDTH: String(size.width),
    GUAC_HEIGHT: String(size.height),
    GUAC_DPI: String(size.dpi),
  });
  if (manager) params.set("manager", manager);
  client.connect(params.toString());
}

async function launchError(response) {
  const payload = await response.json().catch(() => null);
  switch (payload?.code) {
    case "sign_in_required": return text.signIn;
    case "machine_unavailable": return text.unavailable;
    case "temporarily_unavailable": return text.retryLater;
    case "invalid_request": return text.invalid;
  }
  switch (response.status) {
    case 401: return text.signIn;
    case 403: return text.denied;
    case 404: return text.unavailable;
    case 409:
    case 429:
    case 503: return text.retryLater;
    default: return text.failed;
  }
}

async function start() {
  if (!canConnect || launch || session) return;
  const token = browserToken();
  if (!token) {
    end(text.signIn);
    return;
  }
  status.textContent = text.connecting;
  disconnect.textContent = text.cancel;
  disconnect.hidden = false;
  if (document.activeElement === reconnect) disconnect.focus();
  reconnect.hidden = true;

  const controller = new AbortController();
  launch = controller;
  const timer = setTimeout(() => controller.abort(), 15_000);
  try {
    const url = new URL("launch", api);
    if (manager) url.searchParams.set("manager", manager);
    const response = await fetch(url, {
      method: "POST",
      headers: {
        Authorization: `Bearer ${token}`,
        Accept: "application/json",
        "Content-Type": "application/json",
      },
      body: JSON.stringify({ machine }),
      cache: "no-store",
      credentials: "omit",
      redirect: "error",
      signal: controller.signal,
    });
    if (!response.ok) {
      const message = await launchError(response);
      if (launch === controller) end(message);
      return;
    }
    const result = await response.json();
    if (launch !== controller) return;
    if (typeof result?.grant !== "string" || !result.grant || result.grant.length > 512) {
      end(text.failed);
      return;
    }
    connect(token, result.grant);
  } catch {
    if (launch === controller) end(text.failed);
  } finally {
    clearTimeout(timer);
    if (launch === controller) launch = undefined;
  }
}

control.addEventListener("click", () => {
  if (session?.live) setControl(session, !session.controlling);
});
disconnect.addEventListener("click", () => end(text.disconnected));
reconnect.addEventListener("click", start);
window.addEventListener("blur", () => {
  if (session?.controlling) setControl(session, false);
});
window.addEventListener("storage", (event) => {
  if ((event.key === "persona.token" || event.key === null) && (session || launch)) end(text.disconnected);
});
window.addEventListener("pagehide", () => {
  resumeAfterHistory = Boolean(session || launch);
  if (resumeAfterHistory) end(text.disconnected);
});
window.addEventListener("pageshow", (event) => {
  if (event.persisted && resumeAfterHistory) start();
});
new ResizeObserver(() => {
  if (!session) return;
  const current = session;
  fit(current);
  clearTimeout(resizeTimer);
  resizeTimer = setTimeout(() => resize(current), 250);
}).observe(desktop);

if (!validMachine) end(text.invalid);
else if (!secure) end(text.secure);
else if (!canConnect) end(text.missingClient);
else start();
