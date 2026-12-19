import test from "node:test";
import assert from "node:assert/strict";
import {
  buildAuthorizeBrowserUrl,
  checkHubHealth,
  confirmBrowserLogin,
  createClientMsgId,
  HubRequestError,
  listAnnotationDestinations,
  normalizeHubUrl,
  pollBrowserLogin,
  resolveOpId,
  revokeDeviceCredential,
  sendToMainConversation,
  startBrowserLogin,
} from "../lib/hub-client.js";

function jsonResponse(body, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

for (const [code, upgradeMessageKey] of [["app_too_old", "errorUpdateExtension"], ["hub_too_old", "errorUpdateServer"]]) {
  test(`HTTP 409 ${code} takes precedence over uncertain delivery and survives credential revocation`, async () => {
    const url = "https://hub.example.com";
    const fetchFn = async (path) => path.endsWith("/assistant")
      ? jsonResponse({ machine_id: "box", main: "chat" })
      : jsonResponse({ code, state: "unknown" }, 409);
    await assert.rejects(sendToMainConversation({ hubUrl: url, token: "tok", text: "a note", fetchFn }), {
      name: "HubRequestError", status: 409, code, upgradeMessageKey, preserveOpId: false, needsAuth: false,
    });
    assert.deepEqual(await revokeDeviceCredential(url, "tok", "dev", { fetchFn }), { ok: false, upgradeMessageKey });
  });

  test(`optional destination metadata cannot hide ${code}`, async () => {
    const fetchFn = async (url) => url.endsWith("/pins") ? jsonResponse({ code }, 409) : jsonResponse({});
    await assert.rejects(listAnnotationDestinations({ hubUrl: "https://hub.example.com", token: "tok", fetchFn }),
      { code, upgradeMessageKey, preserveOpId: false });
  });
}

test("other conflicts and matching codes outside HTTP 409 keep their existing handling", async () => {
  for (const [status, code, preserveOpId] of [
    [409, "annotation_target_unavailable", false], [401, "app_too_old", false], [503, "hub_too_old", true],
  ]) {
    await assert.rejects(sendToMainConversation({
      hubUrl: "https://hub.example.com", token: "tok", text: "a note",
      fetchFn: async () => jsonResponse({ code }, status),
    }), { status, code, upgradeMessageKey: "", preserveOpId, needsAuth: status === 401 });
  }
});

test("annotation destinations use Hub directions, pins, machine names and activity to order sendable rows", async () => {
  const row = (session_id, day, extra = {}) => ({
    machine_id: "computer", session_id, title: session_id, status: "idle",
    updated_at: `2026-11-${day}T12:00:00Z`, ...extra,
  });
  const direction = row("direction", "02", { assistant: true });
  const routine = row("routine", "01", { assistant: true, state: "unread" });
  const fetchFn = async (url, options) => {
    assert.equal(options.method, "GET");
    assert.equal(options.headers["X-Persona-Client-Protocol"], "2");
    assert.equal(options.headers["X-Persona-Min-Hub-Protocol"], "1");
    assert.equal(options.headers.Authorization, "Bearer fixture-token");
    const path = new URL(url).pathname;
    if (path === "/api/v1/assistant") return jsonResponse({
      machine_id: "computer", main: "main", leaders: ["direction"],
      conversations: [{ ...direction, title: "Team direction" }, { ...routine, origin: "task" }],
    });
    if (path === "/api/v1/pins") return jsonResponse({ sessions: ["computer/pinned-agent"] });
    if (path === "/api/v1/machines") return jsonResponse({ machines: [{ id: "computer", name: "Studio PC" }] });
    assert.equal(path, "/api/v1/sessions");
    return jsonResponse({ sessions: [
      row("older-agent", "05"), routine, direction,
      row("pinned-chat", "03", { pinned: true, assistant: true }),
      row("newer-agent", "06"), row("main", "04", { assistant: true }),
      row("recent", "06", { assistant: true, origin: "user", status: "working" }),
      row("pinned-agent", "04", { status: "blocked", state: "needs_you", space_name: "Website" }),
    ] });
  };
  const targets = await listAnnotationDestinations({ hubUrl: "https://persona.example.com/", token: "fixture-token", fetchFn });
  assert.deepEqual(targets.map(({ group, sessionId }) => [group, sessionId]), [
    ["pinned", "pinned-agent"], ["pinned", "pinned-chat"], ["pinned", "direction"],
    ["recent", "recent"], ["recent", "routine"], ["agents", "newer-agent"], ["agents", "older-agent"],
  ]);
  assert.deepEqual(targets[0], {
    hubUrl: "https://persona.example.com", machineId: "computer", sessionId: "pinned-agent",
    label: "pinned-agent", kind: "agent", pinned: true, direction: false,
    group: "pinned", status: "blocked", state: "needs_you", origin: "", automated: false,
    machineName: "Studio PC", spaceName: "Website", updatedAt: "2026-11-04T12:00:00Z",
  });
  assert.equal(targets[2].direction, true);
  assert.equal(targets[2].label, "Team direction");
  assert.equal(targets[3].automated, false);
  assert.equal(targets[4].origin, "task");
  assert.equal(targets[4].automated, true);
});

test("legacy destination reads survive absent metadata and identify the background conversation by route", async () => {
  const fetchFn = async (url) => {
    if (url.endsWith("/assistant")) return jsonResponse({
      machine_id: "default", background_supervisor: "background", background_supervisor_machine_id: "other",
    });
    if (url.endsWith("/sessions")) return jsonResponse(["default", "other"].map((machine_id) => ({
      machine_id, session_id: "background", title: "Background", assistant: true, status: "idle",
      updated_at: "0001-01-01T00:00:00Z",
    })));
    return jsonResponse({ error: "unavailable" }, 403);
  };
  const targets = await listAnnotationDestinations({ hubUrl: "https://persona.example.com", token: "fixture-token", fetchFn });
  assert.deepEqual(targets.map(({ machineId, automated, updatedAt, machineName }) => [machineId, automated, updatedAt, machineName]), [
    ["default", false, "", ""], ["other", true, "", ""],
  ]);
});

test("normalizeHubUrl validates http/https and strips trailing slash", () => {
  assert.equal(normalizeHubUrl("https://persona.example.com/"), "https://persona.example.com");
  assert.equal(normalizeHubUrl("  http://127.0.0.1:18660/// "), "http://127.0.0.1:18660");
  assert.equal(normalizeHubUrl("https://persona.example.com/sub/"), "https://persona.example.com/sub");
  assert.equal(normalizeHubUrl("ftp://example.com"), "");
  assert.equal(normalizeHubUrl("https://user:pass@example.com"), "");
  assert.equal(normalizeHubUrl("not-a-url"), "");
});

test("checkHubHealth reads hub metadata and browser_qr_login capability", async () => {
  const fetchFn = async (url) => {
    assert.equal(url, "https://hub.example.com/api/v1/health");
    return jsonResponse({
      ok: true,
      hub_name: "Home Hub",
      hub_id: "hub-123",
      features: ["browser_qr_login", "browser_qr_match"],
    });
  };
  const info = await checkHubHealth("https://hub.example.com/", { fetchFn });
  assert.equal(info.hubUrl, "https://hub.example.com");
  assert.equal(info.hubName, "Home Hub");
  assert.equal(info.supportsBrowserQrLogin, true);
});

test("checkHubHealth treats omitted features (public /health) as unknown and stays optimistic", async () => {
  // Regression for the ma-review P1: over the public internet / a proxy / a
  // container gateway the hub's healthWithSource omits `features`, which must
  // not be read as "unsupported" and hard-block pairing.
  const fetchFn = async () => jsonResponse({ ok: true, hub_name: "Public Hub", hub_id: "h1" });
  const info = await checkHubHealth("https://persona.example.com", { fetchFn });
  assert.equal(info.hasFeatureList, false);
  assert.equal(info.browserQrLogin, "unknown");
  assert.equal(info.supportsBrowserQrLogin, true);
});

test("checkHubHealth only reports unsupported when an explicit features list lacks the flag", async () => {
  const fetchFn = async () => jsonResponse({ ok: true, features: ["some_other_feature"] });
  const info = await checkHubHealth("https://lan-hub:18660", { fetchFn });
  assert.equal(info.hasFeatureList, true);
  assert.equal(info.browserQrLogin, "no");
  assert.equal(info.supportsBrowserQrLogin, false);
});

test("Browser QR sign-in start, poll, confirm lifecycle with replaces", async () => {
  const seen = [];
  const fetchFn = async (url, init) => {
    seen.push({ url, method: init.method, body: JSON.parse(init.body) });
    if (url.endsWith("/start")) {
      return jsonResponse({ id: "req1", secret: "sec1", qr: { rows: ["10", "01"] }, url: "persona://browser-login?..." });
    }
    if (url.endsWith("/poll")) {
      return jsonResponse({ state: "confirm" });
    }
    if (url.endsWith("/confirm")) {
      return jsonResponse({ state: "approved", token: "tok_web_1", id: "dev_1", replaced: "old_dev" });
    }
    throw new Error(`unexpected ${url}`);
  };

  const challenge = await startBrowserLogin("http://127.0.0.1:18660", { name: "Persona Ext", replaces: "old_dev" }, { fetchFn });
  assert.equal(challenge.id, "req1");
  const poll = await pollBrowserLogin("http://127.0.0.1:18660", { id: challenge.id, secret: challenge.secret }, { fetchFn });
  assert.equal(poll.state, "confirm");
  const confirmed = await confirmBrowserLogin(
    "http://127.0.0.1:18660",
    { id: challenge.id, secret: challenge.secret, number: "42" },
    { fetchFn },
  );
  assert.equal(confirmed.token, "tok_web_1");
  assert.equal(confirmed.id, "dev_1");
  assert.equal(seen[0].body.replaces, "old_dev");
  assert.equal(seen[2].body.number, "42");
});

test("sendToMainConversation sends to existing main session with UUID idempotency headers", async () => {
  const calls = [];
  const fetchFn = async (url, init) => {
    calls.push({ url, method: init.method, headers: init.headers, body: init.body ? JSON.parse(init.body) : null });
    if (url.endsWith("/api/v1/assistant")) {
      return jsonResponse({ machine_id: "box-1", main_machine_id: "box-main", main: "sess-main" });
    }
    if (url.endsWith("/api/v1/sessions/box-main/sess-main/messages")) {
      return jsonResponse({ ok: true });
    }
    throw new Error(`unexpected ${url}`);
  };

  const uuid = "11111111-2222-4333-8444-555555555555";
  const res = await sendToMainConversation({
    hubUrl: "https://hub.example.com",
    token: "web-tok",
    text: '<persona-context kind="context" title="T" url="https://a.test">\nhello\n</persona-context>\n\ncomment',
    clientMsgId: `bext-${uuid}`,
    fetchFn,
  });

  assert.equal(res.ok, true);
  assert.equal(res.machineId, "box-main");
  assert.equal(res.sessionId, "sess-main");
  assert.equal(calls.length, 2);
  for (const { headers } of calls) {
    assert.equal(headers["X-Persona-Client-Protocol"], "2");
    assert.equal(headers["X-Persona-Min-Hub-Protocol"], "1");
  }
  assert.equal(calls[0].headers.Authorization, "Bearer web-tok");
  // The hub requires X-Persona-Op-Id to be a bare UUID (deployment real-hub 400 regression).
  assert.equal(calls[1].headers["X-Persona-Op-Id"], uuid);
  assert.equal(calls[1].body.client_msg_id, uuid);
});

test("operation id is always a bare UUID the hub accepts (real-hub 400 regression)", () => {
  const uuid = "0f8e2a1c-7b9d-4e6a-9c21-3f5a7d8b90e1";
  assert.equal(resolveOpId(uuid), uuid);
  // The content script mints "bext-<uuid>" attempt ids; retry unwraps to the same UUID.
  assert.equal(resolveOpId(`bext-${uuid}`), uuid);
  // Non-UUID legacy/test ids get a fresh UUID rather than reaching X-Persona-Op-Id verbatim.
  assert.equal(resolveOpId("bext-1234", () => uuid), uuid);
  assert.equal(createClientMsgId(() => uuid), uuid);
  assert.match(createClientMsgId(), /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i);
});

test("sendToMainConversation creates main conversation when assistant has no main session yet", async () => {
  const calls = [];
  const fetchFn = async (url, init) => {
    calls.push({ url, method: init.method, body: init.body ? JSON.parse(init.body) : null });
    if (url.endsWith("/api/v1/assistant")) {
      return jsonResponse({ machine_id: "box-1", main: "" });
    }
    if (url.endsWith("/api/v1/assistant/conversations")) {
      return jsonResponse({ session: { machine_id: "box-1", session_id: "new-main" } });
    }
    throw new Error(`unexpected ${url}`);
  };

  const res = await sendToMainConversation({
    hubUrl: "https://hub.example.com",
    token: "web-tok",
    text: "hello",
    clientMsgId: "bext-new",
    fetchFn,
  });
  assert.equal(res.sessionId, "new-main");
  assert.equal(calls[1].url, "https://hub.example.com/api/v1/assistant/conversations");
  assert.deepEqual(calls[1].body, { prompt: "hello", main: true, client_msg_id: res.clientMsgId });
});

test("sendToMainConversation classifies 401 as needsAuth, 5xx/network as preserveOpId, 400 as non-preserveOpId", async () => {
  await assert.rejects(
    () =>
      sendToMainConversation({
        hubUrl: "https://hub.example.com",
        token: "revoked-tok",
        text: "hi",
        fetchFn: async () => jsonResponse({ error: "unauthorized" }, 401),
      }),
    (err) => err instanceof HubRequestError && err.needsAuth === true && err.preserveOpId === false,
  );

  await assert.rejects(
    () =>
      sendToMainConversation({
        hubUrl: "https://hub.example.com",
        token: "tok",
        text: "hi",
        fetchFn: async (url) => (url.endsWith("/assistant") ? jsonResponse({ machine_id: "m", main: "s" }) : jsonResponse({ error: "busy" }, 503)),
      }),
    (err) => err instanceof HubRequestError && err.needsAuth === false && err.preserveOpId === true,
  );

  await assert.rejects(
    () =>
      sendToMainConversation({
        hubUrl: "https://hub.example.com",
        token: "tok",
        text: "hi",
        fetchFn: async (url) => (url.endsWith("/assistant") ? jsonResponse({ machine_id: "m", main: "s" }) : jsonResponse({ error: "bad" }, 400)),
      }),
    (err) => err instanceof HubRequestError && err.needsAuth === false && err.preserveOpId === false,
  );

  await assert.rejects(
    () =>
      sendToMainConversation({
        hubUrl: "https://hub.example.com",
        token: "tok",
        text: "hi",
        fetchFn: async () => {
          throw new Error("ECONNREFUSED");
        },
      }),
    (err) => err instanceof HubRequestError && err.preserveOpId === true,
  );
});

test("revokeDeviceCredential treats 200, 401, 404 as revoked and surfaces 500/network errors", async () => {
  assert.deepEqual(
    await revokeDeviceCredential("https://hub.example.com", "tok", "dev1", { fetchFn: async () => jsonResponse({}, 200) }),
    { ok: true },
  );
  assert.deepEqual(
    await revokeDeviceCredential("https://hub.example.com", "tok", "dev1", { fetchFn: async () => jsonResponse({}, 404) }),
    { ok: true },
  );
  assert.deepEqual(
    await revokeDeviceCredential("https://hub.example.com", "tok", "dev1", { fetchFn: async () => jsonResponse({}, 401) }),
    { ok: true },
  );
  const failed = await revokeDeviceCredential("https://hub.example.com", "tok", "dev1", {
    fetchFn: async () => {
      throw new Error("offline");
    },
  });
  assert.equal(failed.ok, false);
  assert.match(failed.error, /offline/);
});

test("buildAuthorizeBrowserUrl formats fragment route with only the public request id", () => {
  assert.equal(
    buildAuthorizeBrowserUrl("https://hub.example.com/", "req/a+b"),
    "https://hub.example.com/#/authorize-browser?request=req%2Fa%2Bb",
  );
  assert.equal(buildAuthorizeBrowserUrl("ftp://invalid", "req-1"), "");
  assert.equal(buildAuthorizeBrowserUrl("https://hub.example.com", " "), "");
});
