// Hub HTTP client for Browser QR Sign-in and annotation delivery.
// Uses only revocable web device credentials issued by /api/v1/auth/browser-login/*.

export const EXTENSION_CLIENT_HEADER = "browser-extension/1";
export const REQUEST_TIMEOUT_MS = 15_000;

function upgradeMessageKey(status, code) {
  if (status !== 409) return "";
  if (code === "app_too_old") return "errorUpdateExtension";
  if (code === "hub_too_old") return "errorUpdateServer";
  return "";
}

export class HubRequestError extends Error {
  constructor(message, { status = 0, code = "", state = "", needsAuth = false, preserveOpId = false } = {}) {
    super(message);
    this.name = "HubRequestError";
    this.status = status;
    this.code = code;
    this.state = state;
    this.needsAuth = needsAuth;
    this.upgradeMessageKey = upgradeMessageKey(status, code);
    this.preserveOpId = !this.upgradeMessageKey && preserveOpId;
  }
}

/** Validates and normalizes a user-supplied Persona server URL (http:// or https://, no trailing slash). */
export function normalizeHubUrl(raw) {
  const input = String(raw ?? "").trim();
  if (!input) return "";
  let parsed;
  try {
    parsed = new URL(input);
  } catch {
    return "";
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return "";
  if (!parsed.host || parsed.username || parsed.password) return "";
  const pathname = parsed.pathname.replace(/\/+$/, "");
  return `${parsed.origin}${pathname}`;
}

async function fetchJson(url, { method = "GET", headers = {}, body, timeoutMs = REQUEST_TIMEOUT_MS, fetchFn = fetch, metadata = false } = {}) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  try {
    const res = await fetchFn(url, {
      method,
      headers: {
        ...(body !== undefined ? { "Content-Type": "application/json" } : {}),
        ...headers,
      },
      body: body !== undefined ? JSON.stringify(body) : undefined,
      cache: "no-store",
      credentials: "omit",
      redirect: "error",
      signal: controller.signal,
    });
    const text = await res.text();
    let data = null;
    if (text) {
      try {
        data = JSON.parse(text);
      } catch {
        // Legacy routes may have no JSON; a delivery request requires a known receipt shape below.
      }
    }
    if (!res.ok) {
      const msg = (typeof data?.error === "string" && data.error) || (typeof data?.message === "string" && data.message) || `HTTP ${res.status}`;
      const code = typeof data?.code === "string" ? data.code : "";
      const state = typeof data?.state === "string" ? data.state : "";
      const needsAuth = res.status === 401;
      const preserveOpId = data?.delivered !== "none" && (res.status >= 500 || res.status === 408 || res.status === 429 || data?.delivered === "unknown" || state === "unknown");
      throw new HubRequestError(msg, { status: res.status, code, state, needsAuth, preserveOpId });
    }
    return metadata ? { data, status: res.status } : data ?? {};
  } catch (err) {
    if (err instanceof HubRequestError) throw err;
    const msg = err?.name === "AbortError" ? "Request timed out" : (err?.message || "Network error");
    throw new HubRequestError(msg, { status: 0, preserveOpId: true });
  } finally {
    clearTimeout(timer);
  }
}

export async function checkHubHealth(hubUrl, { fetchFn = fetch, timeoutMs = REQUEST_TIMEOUT_MS } = {}) {
  const base = normalizeHubUrl(hubUrl);
  if (!base) throw new HubRequestError("Invalid server address", { status: 400 });
  const data = await fetchJson(`${base}/api/v1/health`, { fetchFn, timeoutMs });
  if (data.ok !== true) {
    throw new HubRequestError("Server did not report healthy", { status: 503 });
  }
  // The hub's public /health (sourcePublic: direct internet, forwarded proxy or
  // an untrusted container gateway) deliberately omits `features`; only trusted
  // sources receive it (server/internal/hub/hello.go healthWithSource). Treat an
  // absent list as "unknown", not "unsupported": proceed to start, and a genuinely
  // old hub answers 404. Only an explicit features array lacking the flag means no.
  const hasFeatureList = Array.isArray(data.features);
  const features = hasFeatureList ? data.features : [];
  const browserQrLogin = !hasFeatureList
    ? "unknown"
    : features.includes("browser_qr_login") ? "yes" : "no";
  return {
    hubUrl: base,
    hubName: typeof data.hub_name === "string" && data.hub_name.trim() ? data.hub_name.trim() : new URL(base).host,
    hubId: typeof data.hub_id === "string" ? data.hub_id : "",
    features,
    hasFeatureList,
    browserQrLogin,
    // Compatibility boolean: unknown stays optimistic (true); only an explicit "no" is false.
    supportsBrowserQrLogin: browserQrLogin !== "no",
  };
}

export async function startBrowserLogin(hubUrl, { name = "Persona Browser Extension", replaces = "" } = {}, { fetchFn = fetch, timeoutMs = REQUEST_TIMEOUT_MS } = {}) {
  const base = normalizeHubUrl(hubUrl);
  const payload = { name: String(name).trim().slice(0, 80) || "Persona Browser Extension" };
  if (replaces) payload.replaces = replaces;
  return fetchJson(`${base}/api/v1/auth/browser-login/start`, {
    method: "POST",
    body: payload,
    fetchFn,
    timeoutMs,
  });
}

/** Builds the Persona Web authorization URL carrying only the public request id (never the extension secret). */
export function buildAuthorizeBrowserUrl(hubUrl, requestId) {
  const base = normalizeHubUrl(hubUrl);
  const id = String(requestId ?? "").trim();
  if (!base || !id) return "";
  return `${base}/#/authorize-browser?request=${encodeURIComponent(id)}`;
}

export async function pollBrowserLogin(hubUrl, { id, secret }, { fetchFn = fetch, timeoutMs = REQUEST_TIMEOUT_MS } = {}) {
  const base = normalizeHubUrl(hubUrl);
  return fetchJson(`${base}/api/v1/auth/browser-login/poll`, {
    method: "POST",
    body: { id, secret },
    fetchFn,
    timeoutMs,
  });
}

export async function confirmBrowserLogin(hubUrl, { id, secret, number }, { fetchFn = fetch, timeoutMs = REQUEST_TIMEOUT_MS } = {}) {
  const base = normalizeHubUrl(hubUrl);
  return fetchJson(`${base}/api/v1/auth/browser-login/confirm`, {
    method: "POST",
    body: { id, secret, number },
    fetchFn,
    timeoutMs,
  });
}

/**
 * Revokes the extension's own device credential on the hub.
 * 401 and 404 mean the credential is already invalid/revoked and count as revoked.
 */
export async function revokeDeviceCredential(hubUrl, token, deviceId, { fetchFn = fetch, timeoutMs = REQUEST_TIMEOUT_MS } = {}) {
  const base = normalizeHubUrl(hubUrl);
  if (!base || !token || !deviceId) return { ok: true };
  try {
    await fetchJson(`${base}/api/v1/auth/tokens/${encodeURIComponent(deviceId)}`, {
      method: "DELETE",
      headers: deviceHeaders(token),
      fetchFn,
      timeoutMs,
    });
    return { ok: true };
  } catch (err) {
    if (err instanceof HubRequestError && (err.status === 401 || err.status === 404)) {
      return { ok: true };
    }
    if (err.upgradeMessageKey) return { ok: false, upgradeMessageKey: err.upgradeMessageKey };
    return { ok: false, error: err?.message || "Revoke failed" };
  }
}

export function createClientMsgId(randomUuidFn = () => globalThis.crypto.randomUUID()) {
  // The hub's X-Persona-Op-Id receipt key must be a bare UUID
  // (server/internal/hub/clientops.go clientOpUUID), and its message middleware
  // rewrites client_msg_id to that same UUID. A "bext-" prefix belongs only to
  // UI-side attempt ids; the wire id is the UUID itself.
  return randomUuidFn();
}

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/**
 * Resolves the bare UUID to send as X-Persona-Op-Id from a caller id.
 * Accepts a bare UUID or the "bext-<uuid>" attempt id so an in-flight retry keeps
 * the same receipt key; mints a UUID only for non-UUID legacy/test ids.
 */
export function resolveOpId(clientMsgId, randomUuidFn = () => globalThis.crypto.randomUUID()) {
  const raw = String(clientMsgId ?? "").trim();
  if (UUID_RE.test(raw)) return raw;
  const prefixed = /([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$/i.exec(raw);
  if (prefixed && UUID_RE.test(prefixed[1])) return prefixed[1];
  return randomUuidFn();
}

function deviceHeaders(token) {
  return {
    Authorization: `Bearer ${token}`,
    "X-Persona-Client": EXTENSION_CLIENT_HEADER,
    "X-Persona-Client-Protocol": "2",
    "X-Persona-Min-Hub-Protocol": "1",
  };
}

function deliveryAuth(hubUrl, token) {
  const base = normalizeHubUrl(hubUrl);
  if (!base || !token) throw new HubRequestError("Not signed in", { status: 401, needsAuth: true });
  return { base, headers: deviceHeaders(token) };
}

function isRouteId(id) {
  return typeof id === "string" && id.length > 0 && id.length <= 512 && id !== "." && id !== ".." && !/[\s/\\]/.test(id);
}

function mainTarget(info) {
  return { machineId: info.main_machine_id || info.machine_id || "", sessionId: info.main || "" };
}

export async function listAnnotationDestinations({ hubUrl, token, fetchFn = fetch, timeoutMs = REQUEST_TIMEOUT_MS }) {
  const { base, headers } = deliveryAuth(hubUrl, token);
  const options = { headers, fetchFn, timeoutMs };
  // Read display metadata opportunistically so older hubs can still list destinations.
  const optional = (path) => fetchJson(base + path, options).catch((err) => {
    if (err.upgradeMessageKey) throw err;
    return {};
  });
  const [info, sessions, pins, machines] = await Promise.all([
    fetchJson(`${base}/api/v1/assistant`, options),
    fetchJson(`${base}/api/v1/sessions`, options),
    optional("/api/v1/pins"),
    optional("/api/v1/machines"),
  ]);
  const main = mainTarget(info);
  const routeKey = (machine, session) => JSON.stringify([machine, session]);
  const conversations = new Map((info.conversations || []).map((row) => [routeKey(row.machine_id, row.session_id), row]));
  const directions = new Set(info.leaders || []);
  const pinnedSessions = new Set(pins.sessions || []);
  const machineNames = new Map((machines.machines || []).map((row) => [row.id, row.name]));
  const background = routeKey(info.background_supervisor_machine_id || info.machine_id, info.background_supervisor);
  const seen = new Set();
  const targets = (Array.isArray(sessions) ? sessions : sessions.sessions || []).flatMap((row) => {
    const { machine_id: machineId, session_id: sessionId } = row;
    if (!isRouteId(machineId) || !isRouteId(sessionId) || row.archived || row.starting || row.awaiting_first_message || row.deleted || row.hidden_by_directory ||
        row.read_only_reason || row.capabilities?.send === false || !["idle", "working", "blocked", "done"].includes(row.status) ||
        machineId === main.machineId && sessionId === main.sessionId) return [];
    const key = routeKey(machineId, sessionId);
    const conversation = conversations.get(key);
    if (seen.has(key) || conversation?.archived) return [];
    seen.add(key);
    const kind = conversation || row.assistant ? "conversation" : "agent";
    const pinned = row.pinned === true || conversation?.pinned === true || pinnedSessions.has(`${machineId}/${sessionId}`);
    const direction = kind === "conversation" && directions.has(sessionId);
    const origin = conversation?.origin || row.origin || "";
    const automated = kind === "conversation" && (key === background || row.automated === true ||
      conversation?.automated === true || !["", "user", "channel"].includes(origin));
    const updatedAt = [row.updated_at, conversation?.updated_at].find((value) => typeof value === "string" && Date.parse(value) > 0) || "";
    return [{
      machineId, sessionId, hubUrl: base, kind, pinned, direction, origin, automated, updatedAt,
      label: conversation?.title || row.title || "",
      group: pinned || direction ? "pinned" : kind === "conversation" ? "recent" : "agents",
      status: row.status,
      state: row.state || conversation?.state || "",
      machineName: machineNames.get(machineId) || row.machine_name || "",
      spaceName: row.space_name || conversation?.space_name || "",
    }];
  });
  const groups = ["pinned", "recent", "agents"];
  return targets.sort((a, b) => groups.indexOf(a.group) - groups.indexOf(b.group) ||
    (Date.parse(b.updatedAt) || 0) - (Date.parse(a.updatedAt) || 0));
}

/** Freeze the request while it is still safe to read main, before any POST. */
export async function prepareDelivery({ hubUrl, token, deviceId = "", target, text, clientMsgId, images,
  fetchFn = fetch, timeoutMs = REQUEST_TIMEOUT_MS }) {
  const { base, headers } = deliveryAuth(hubUrl, token);
  let kind = "explicit";
  let machineId, sessionId;
  if (target == null) {
    const { data: info } = await fetchJson(`${base}/api/v1/assistant`, { headers, fetchFn, timeoutMs, metadata: true });
    if (!info || (!info.machine_id && !info.main_machine_id && !Array.isArray(info.conversations)) ||
        (info.main != null && info.main !== "" && !isRouteId(info.main))) {
      throw new HubRequestError("Cannot resolve the main conversation", { status: 400 });
    }
    ({ machineId, sessionId } = mainTarget(info));
    if (sessionId && !isRouteId(machineId)) throw new HubRequestError("Cannot resolve the main conversation", { status: 400 });
    kind = sessionId ? "main" : "create";
  } else {
    ({ machineId, sessionId } = target);
    if (target.hubUrl !== base || !isRouteId(machineId) || !isRouteId(sessionId)) {
      throw new HubRequestError("Selected destination is unavailable", { status: 404, code: "annotation_target_unavailable" });
    }
  }
  const opId = resolveOpId(clientMsgId);
  const body = kind === "create" ? { prompt: text, main: true, client_msg_id: opId } : { text, client_msg_id: opId };
  if (Array.isArray(images) && images.length) body.images = images.slice(0, 4).map((im) => ({ mime: im.mime || "image/png", data: im.data }));
  return { hubUrl: base, deviceId, kind, machineId, sessionId, opId, body, preparedAt: Date.now() };
}

/** A retry can use only the bound route, operation ID, payload and pairing. */
export async function submitDelivery(attempt, { hubUrl, token, deviceId = "", retry = false,
  fetchFn = fetch, timeoutMs = REQUEST_TIMEOUT_MS }) {
  const { base, headers } = deliveryAuth(hubUrl, token);
  const { kind, machineId, sessionId, opId, body, preparedAt } = attempt;
  if (attempt.hubUrl !== base || attempt.deviceId !== deviceId || !UUID_RE.test(opId) || opId !== body?.client_msg_id ||
      !["create", "main", "explicit"].includes(kind) || (kind !== "create" && (!isRouteId(machineId) || !isRouteId(sessionId)))) {
    throw new HubRequestError("Destination or pairing changed", { status: 409, code: "annotation_target_unavailable", preserveOpId: retry });
  }
  const options = { headers, fetchFn, timeoutMs, metadata: true };
  // Do not POST a retry after a document has been held longer than a receipt can safely be assumed to exist.
  if (!Number.isFinite(preparedAt) || Date.now() - preparedAt > 15 * 60_000) {
    throw new HubRequestError("Delivery was not confirmed", { preserveOpId: retry });
  }
  const path = kind === "create" ? "/api/v1/assistant/conversations" :
    `/api/v1/sessions/${encodeURIComponent(machineId)}/${encodeURIComponent(sessionId)}/${kind === "explicit" ? "annotation-messages" : "messages"}`;
  const { data, status } = await fetchJson(base + path, { ...options, method: "POST", body,
    headers: { ...headers, "X-Persona-Op-Id": opId } });
  if (status !== 200 && !(kind === "create" && status === 201) || !data || typeof data !== "object" || Array.isArray(data) ||
      data.state || data.error || data.ok === false || data.queued || data.delivered && data.delivered !== "yes" ||
      (kind === "create" && !isRouteId(data.session?.session_id)) ||
      (kind === "main" && data.ok !== true && data.delivered !== "yes") ||
      (kind === "explicit" && (data.delivered !== "yes" || data.machine_id !== machineId || data.session_id !== sessionId))) {
    throw new HubRequestError("Delivery was not confirmed", { preserveOpId: true });
  }
  return { ok: true, machineId: data.session?.machine_id || machineId, sessionId: data.session?.session_id || sessionId, clientMsgId: opId, response: data };
}

export async function sendToMainConversation(options) {
  return submitDelivery(await prepareDelivery({ ...options, target: null }), options);
}
