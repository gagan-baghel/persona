// End-to-end verification in real Chromium MV3 (#19490):
//   1. Signed-in Persona Web session (served from web/dist)
//   2. Extension popup clicks "Authorize in Persona Web" -> opens <hub>/#/authorize-browser?request=<id>
//      (verifying private secret never leaves the extension)
//   3. Web page inspects and approves via POST /api/v1/auth/browser-login/approve, showing 2-digit number
//   4. Reopened extension popup restores pending challenge, enters 2-digit number, receives independent jd_ credential
//   5. On an article webpage, highlights text -> clicks Ask Persona -> sends comment to main chat without leaving page
//
// Run after `cd web && npm run build`:
//   node web/e2e/browser-extension-authorize.mjs
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { expect } from "@playwright/test";
import { chromium } from "playwright-core";

const waitUntil = (check) => expect.poll(check, { timeout: 20_000 }).toBe(true);

const e2eDir = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(e2eDir, "../..");
const webDist = path.join(repoRoot, "web/dist");
const extensionDir = path.join(repoRoot, "browser-extension");

if (!fs.existsSync(path.join(webDist, "index.html"))) {
  throw new Error(`Missing ${webDist}/index.html. Run "cd web && npm run build" first.`);
}

const MIME_TYPES = {
  ".html": "text/html; charset=utf-8",
  ".js": "application/javascript; charset=utf-8",
  ".mjs": "application/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".json": "application/json; charset=utf-8",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".woff2": "font/woff2",
  ".wasm": "application/wasm",
};

function sendJson(res, status, data) {
  const payload = JSON.stringify(data);
  res.writeHead(status, {
    "Content-Type": "application/json; charset=utf-8",
    "Cache-Control": "no-store",
    "Content-Length": Buffer.byteLength(payload),
  });
  res.end(payload);
}

function readBody(req) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    req.on("data", (c) => chunks.push(c));
    req.on("end", () => {
      try {
        const text = Buffer.concat(chunks).toString("utf8");
        resolve(text ? JSON.parse(text) : {});
      } catch (err) {
        reject(err);
      }
    });
    req.on("error", reject);
  });
}

function sendWsFrame(socket, text) {
  const payload = Buffer.from(text, "utf8");
  const header =
    payload.length < 126
      ? Buffer.from([0x81, payload.length])
      : Buffer.from([0x81, 126, (payload.length >> 8) & 0xff, payload.length & 0xff]);
  socket.write(Buffer.concat([header, payload]));
}

const FIXTURE_HTML = `<!doctype html>
<html lang="en">
  <head><meta charset="utf-8"><title>E2E Extension Article</title></head>
  <body>
    <article>
      <h1>Extension Authorization Story</h1>
      <p id="quote-target">Persona keeps each browser extension credential independent and revocable from Settings.</p>
    </article>
  </body>
</html>`;

function fixturePage(reqUrl, res) {
  if (reqUrl.pathname === "/article.html" || reqUrl.pathname === "/fixture/select.html") {
    res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
    res.end(FIXTURE_HTML);
    return true;
  }
  return false;
}

function createArticleServer() {
  return http.createServer((req, res) => {
    const reqUrl = new URL(req.url, "http://127.0.0.1");
    if (!fixturePage(reqUrl, res)) {
      res.writeHead(404, { "Content-Type": "text/plain" });
      res.end("not found");
    }
  });
}

function createTestHubServer() {
  const hubId = "hub_e2e_authorize_19490";
  const webToken = "jd_web_existing_token";
  const webDeviceId = "dev_web_1";
  const extToken = "jd_ext_independent_token";
  const extDeviceId = "dev_ext_1";
  const flows = new Map();
  const receivedMessages = [];
  const annotationRequests = [];
  const annotationReceipts = new Map();
  const target = {
    machine_id: "hub-machine", session_id: "review-session", title: "Review conversation", assistant: true, status: "idle",
  };
  const agent = {
    machine_id: "agent-machine", session_id: "agent-session", title: "Review agent", agent: "claude", status: "done", capabilities: { send: true },
  };
  const agentMessages = [];
  let rejectAnnotation = true;

  const server = http.createServer(async (req, res) => {
    const reqUrl = new URL(req.url, "http://127.0.0.1");
    const hubOrigin = `http://${req.headers.host}`;
    const origin = req.headers.origin || "";
    const auth = req.headers.authorization || "";

    // Extension and Web callers send JSON / custom headers, so answer preflight and expose CORS headers.
    res.setHeader("Vary", "Origin");
    if (origin) res.setHeader("Access-Control-Allow-Origin", origin);
    res.setHeader("Access-Control-Allow-Methods", "GET,POST,DELETE,OPTIONS");
    res.setHeader(
      "Access-Control-Allow-Headers",
      "authorization, content-type, x-persona-client, x-persona-op-id",
    );
    if (req.method === "OPTIONS") {
      res.writeHead(204);
      res.end();
      return;
    }

    if (fixturePage(reqUrl, res)) return;

    if (reqUrl.pathname === "/api/v1/health") {
      sendJson(res, 200, {
        ok: true,
        hub_id: hubId,
        hub_name: "E2E Test Hub",
        features: ["browser_qr_login", "browser_qr_match"],
        protocol: 1,
      });
      return;
    }

    if (reqUrl.pathname === "/api/v1/auth/browser-login/start" && req.method === "POST") {
      if (!origin.startsWith("chrome-extension://") && origin !== hubOrigin) {
        sendJson(res, 403, { code: "csrf", error: "cross-origin request" });
        return;
      }
      const body = await readBody(req);
      const id = "req_e2e_" + crypto.randomBytes(6).toString("hex");
      const secret = "sec_e2e_" + crypto.randomBytes(8).toString("hex");
      flows.set(id, {
        id,
        secret,
        name: body.name || "Persona Browser Extension",
        state: "pending",
        number: "57",
        source: "127.0.0.1",
        network: "lan",
        expiresAt: new Date(Date.now() + 300_000).toISOString(),
      });
      sendJson(res, 200, {
        id,
        secret,
        expires_at: flows.get(id).expiresAt,
        qr: { size: 3, rows: ["101", "010", "101"] },
        url: `persona://browser-login?hub=${hubId}&request=${id}`,
      });
      return;
    }

    if (reqUrl.pathname === "/api/v1/auth/browser-login/poll" && req.method === "POST") {
      if (!origin.startsWith("chrome-extension://") && origin !== hubOrigin) {
        sendJson(res, 403, { code: "csrf", error: "cross-origin request" });
        return;
      }
      const body = await readBody(req);
      const flow = flows.get(body.id);
      if (!flow || flow.secret !== body.secret) {
        sendJson(res, 410, { code: "expired", error: "expired" });
        return;
      }
      if (flow.state === "approved") {
        sendJson(res, 200, { state: "approved", token: extToken, id: extDeviceId });
        return;
      }
      sendJson(res, 200, { state: flow.state });
      return;
    }

    if (reqUrl.pathname === "/api/v1/auth/browser-login/approve" && req.method === "POST") {
      // Strictly same-origin (must refuse extension origins just like server/internal/hub/browser_login.go).
      if (origin && origin !== hubOrigin) {
        sendJson(res, 403, { code: "csrf", error: "cross-origin request" });
        return;
      }
      if (auth !== `Bearer ${webToken}`) {
        sendJson(res, 401, { code: "unauthorized", error: "unauthorized" });
        return;
      }
      const body = await readBody(req);
      if (body.hub !== hubId) {
        sendJson(res, 400, { code: "other_hub", error: "other hub" });
        return;
      }
      const flow = flows.get(body.id);
      if (!flow) {
        sendJson(res, 410, { code: "expired", error: "expired" });
        return;
      }
      if (body.allow === undefined) {
        if (flow.state === "pending") flow.state = "scanned";
      } else if (body.allow === true) {
        if (!body.show_number) {
          sendJson(res, 400, { code: "update_required", error: "update_required" });
          return;
        }
        flow.state = "confirm";
      } else {
        flow.state = "denied";
      }
      sendJson(res, 200, {
        name: flow.name,
        state: flow.state,
        expires_at: flow.expiresAt,
        source: flow.source,
        network: flow.network,
        age_seconds: 1,
        ...(flow.state === "confirm" ? { number: flow.number } : {}),
      });
      return;
    }

    if (reqUrl.pathname === "/api/v1/auth/browser-login/confirm" && req.method === "POST") {
      if (!origin.startsWith("chrome-extension://") && origin !== hubOrigin) {
        sendJson(res, 403, { code: "csrf", error: "cross-origin request" });
        return;
      }
      const body = await readBody(req);
      const flow = flows.get(body.id);
      if (!flow || flow.secret !== body.secret) {
        sendJson(res, 410, { code: "expired", error: "expired" });
        return;
      }
      if (body.number !== flow.number) {
        flow.state = "voided";
        sendJson(res, 409, { code: "number_mismatch", state: "voided", error: "number_mismatch" });
        return;
      }
      flow.state = "approved";
      sendJson(res, 200, { state: "approved", token: extToken, id: extDeviceId });
      return;
    }

    if (reqUrl.pathname === "/api/v1/assistant" && req.method === "GET") {
      if (auth !== `Bearer ${extToken}` && auth !== `Bearer ${webToken}`) {
        sendJson(res, 401, { code: "unauthorized", error: "unauthorized" });
        return;
      }
      sendJson(res, 200, { machine_id: "hub-machine", main: "main-conv-1", conversations: [target] });
      return;
    }

    if (reqUrl.pathname === "/api/v1/sessions/hub-machine/review-session/annotation-messages" && req.method === "POST") {
      assert.equal(auth, `Bearer ${extToken}`);
      const body = await readBody(req);
      const id = req.headers["x-persona-op-id"];
      assert.equal(id, body.client_msg_id);
      annotationRequests.push(body);
      if (rejectAnnotation) {
        rejectAnnotation = false;
        sendJson(res, 404, { code: "annotation_target_unavailable" });
      } else if (!annotationReceipts.has(id)) {
        annotationReceipts.set(id, body);
        // Send an incomplete response after the write. Chromium can retry a stale
        // keep-alive connection itself if the peer closes before any headers.
        res.writeHead(200, { "Content-Type": "application/json", "Content-Length": 128 });
        res.write("{", () => res.destroy());
      } else {
        assert.deepEqual(body, annotationReceipts.get(id));
        sendJson(res, 200, { delivered: "yes", machine_id: target.machine_id, session_id: target.session_id });
      }
      return;
    }

    if (reqUrl.pathname === "/api/v1/sessions/agent-machine/agent-session/annotation-messages" && req.method === "POST") {
      assert.equal(auth, `Bearer ${extToken}`);
      const body = await readBody(req);
      assert.equal(req.headers["x-persona-op-id"], body.client_msg_id);
      agentMessages.push(body);
      sendJson(res, 200, { delivered: "yes", machine_id: agent.machine_id, session_id: agent.session_id });
      return;
    }

    if (reqUrl.pathname === "/api/v1/sessions/hub-machine/main-conv-1/messages" && req.method === "POST") {
      if (auth !== `Bearer ${extToken}`) {
        sendJson(res, 401, { code: "unauthorized", error: "expected independent extension token" });
        return;
      }
      const body = await readBody(req);
      // Mirror server/internal/hub/clientops.go: X-Persona-Op-Id must be a bare UUID;
      // the earlier mock accepted "bext-<uuid>" and missed the real-hub 400 bug.
      const opIdHeader = req.headers["x-persona-op-id"] || "";
      if (opIdHeader && !/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(opIdHeader)) {
        sendJson(res, 400, { code: "invalid_op_id", error: "operation id must be a UUID" });
        return;
      }
      receivedMessages.push({
        text: body.text,
        clientMsgId: body.client_msg_id,
        opId: opIdHeader,
        client: req.headers["x-persona-client"] || "",
        token: auth.replace(/^Bearer /, ""),
      });
      sendJson(res, 200, { ok: true, id: body.client_msg_id || "msg_1" });
      return;
    }

    if (reqUrl.pathname.startsWith("/api/v1/")) {
      if (reqUrl.pathname === "/api/v1/machines") {
        sendJson(res, 200, { machines: [] });
        return;
      }
      if (reqUrl.pathname === "/api/v1/sessions") {
        sendJson(res, 200, { sessions: [target, agent] });
        return;
      }
      if (reqUrl.pathname === "/api/v1/auth/tokens") {
        sendJson(res, 200, { tokens: [{ id: webDeviceId, kind: "web", role: "full" }], current: webDeviceId });
        return;
      }
      sendJson(res, 200, {});
      return;
    }

    // Serve built Persona Web assets from web/dist with SPA fallback.
    const safeRel = path.posix.normalize(reqUrl.pathname).replace(/^\/+/, "");
    let filePath = path.join(webDist, safeRel || "index.html");
    if (!filePath.startsWith(webDist) || !fs.existsSync(filePath) || fs.statSync(filePath).isDirectory()) {
      filePath = path.join(webDist, "index.html");
    }
    const ext = path.extname(filePath);
    res.writeHead(200, { "Content-Type": MIME_TYPES[ext] || "application/octet-stream" });
    fs.createReadStream(filePath).pipe(res);
  });

  server.on("upgrade", (req, socket) => {
    const key = req.headers["sec-websocket-key"];
    if (!key) {
      socket.destroy();
      return;
    }
    const accept = crypto
      .createHash("sha1")
      .update(`${key}258EAFA5-E914-47DA-95CA-C5AB0DC85B11`)
      .digest("base64");
    socket.write(
      "HTTP/1.1 101 Switching Protocols\r\n" +
        "Upgrade: websocket\r\n" +
        "Connection: Upgrade\r\n" +
        `Sec-WebSocket-Accept: ${accept}\r\n\r\n`,
    );
    sendWsFrame(
      socket,
      JSON.stringify({
        type: "hello",
        hub_id: hubId,
        hub_name: "E2E Test Hub",
        features: ["browser_qr_login", "browser_qr_match"],
      }),
    );
    socket.on("error", () => {});
  });

  return {
    server,
    hubId,
    webToken,
    webDeviceId,
    extToken,
    extDeviceId,
    flows,
    receivedMessages,
    annotationRequests,
    annotationReceipts,
    agentMessages,
  };
}

function findChromiumExecutable() {
  // Prefer a Playwright-bundled revision compatible with the installed playwright-core,
  // then fall back to a system Chromium and an explicit env override.
  const home = process.env.HOME || "";
  const candidates = [
    process.env.CHROME,
    process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE,
    `${home}/.cache/ms-playwright/chromium-1254/chrome-linux64/chrome`,
    "/usr/bin/chromium",
    "/usr/bin/chromium-browser",
    "/usr/bin/google-chrome",
  ].filter(Boolean);
  for (const p of candidates) {
    if (fs.existsSync(p)) return p;
  }
  return undefined;
}

const hub = createTestHubServer();
await new Promise((resolve) => hub.server.listen(0, "127.0.0.1", resolve));
const { port } = hub.server.address();
const hubOrigin = `http://127.0.0.1:${port}`;

// The article site MUST be a different origin from the hub: the extension always hides
// Ask Persona on the connected Persona Web origin (its own selection comments overlap).
const articleServer = createArticleServer();
await new Promise((resolve) => articleServer.listen(0, "127.0.0.1", resolve));
const articleOrigin = `http://127.0.0.1:${articleServer.address().port}`;
const articleUrl = `${articleOrigin}/article.html`;

const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "persona-ext-e2e-"));
let context;

// Runs inside the page: selects the fixture paragraph and fires the mouseup the
// content script listens for. Defined as a standalone function so it can be passed to evaluate.
function selectQuoteInPage() {
  const p = document.getElementById("quote-target");
  const range = document.createRange();
  range.selectNodeContents(p);
  const sel = window.getSelection();
  sel.removeAllRanges();
  sel.addRange(range);
  document.dispatchEvent(new MouseEvent("mouseup", { bubbles: true, clientX: 160, clientY: 120 }));
}

async function selectQuoteAndWaitForButton(page) {
  await page.locator("#quote-target").waitFor({ state: "visible", timeout: 10_000 });
  await page.evaluate(selectQuoteInPage);
  await page.waitForFunction(
    () => {
      const host = document.querySelector("#persona-selection-ext-host");
      const btn = host?.shadowRoot?.querySelector(".floating-btn");
      return Boolean(btn && !btn.hidden);
    },
    null,
    { timeout: 10_000 },
  );
}

try {
  const executablePath = findChromiumExecutable();
  context = await chromium.launchPersistentContext(userDataDir, {
    executablePath,
    headless: false,
    args: [
      "--headless=new",
      "--no-sandbox",
      "--disable-gpu",
      `--disable-extensions-except=${extensionDir}`,
      `--load-extension=${extensionDir}`,
    ],
  });

  let [sw] = context.serviceWorkers();
  if (!sw) {
    sw = await context.waitForEvent("serviceworker", { timeout: 15_000 });
  }
  const extId = new URL(sw.url()).host;
  assert.ok(extId, "Extension service worker loaded");

  // 1. Sign into Persona Web in a browser tab (simulating an already-logged-in browser).
  const webTab = await context.newPage();
  await webTab.goto(hubOrigin, { waitUntil: "domcontentloaded" });
  await webTab.evaluate(
    ({ token, tokenId }) => {
      localStorage.setItem("persona.token", token);
      localStorage.setItem("persona.tokenId", tokenId);
    },
    { token: hub.webToken, tokenId: hub.webDeviceId },
  );
  await webTab.reload({ waitUntil: "domcontentloaded" });
  await webTab.waitForFunction(() => Boolean(document.querySelector("[data-app-shell]")), null, { timeout: 15_000 });

  // 2. Open extension popup, enter hub URL, and click "Authorize in Persona Web".
  const popupUrl = `chrome-extension://${extId}/popup.html`;
  const popupPage = await context.newPage();
  await popupPage.goto(popupUrl, { waitUntil: "domcontentloaded" });
  await popupPage.fill("#hub-url-input", hubOrigin);

  const [authTab] = await Promise.all([
    context.waitForEvent("page", { timeout: 15_000 }),
    popupPage.click("#web-auth-setup-btn"),
  ]);

  await authTab.waitForLoadState("domcontentloaded");
  const openedAuthUrl = authTab.url();
  assert.match(openedAuthUrl, new RegExp(`^${hubOrigin.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}/#/authorize-browser\\?request=req_e2e_`));
  assert.equal(openedAuthUrl.includes("sec_e2e_"), false, "private secret must never appear in Web URL");

  // Simulate Chrome/Dia closing the extension popup when focus moves to the opened tab.
  await popupPage.close();

  // 3. Approve in Persona Web and read the 2-digit anti-phishing number.
  await authTab.locator('[data-testid="authorize-browser-allow"]').waitFor({ state: "visible", timeout: 15_000 });
  const authHtml = await authTab.content();
  assert.equal(authHtml.includes("sec_e2e_"), false, "private secret must never appear in Web DOM");
  await authTab.click('[data-testid="authorize-browser-allow"]');
  const numberEl = authTab.locator('[data-testid="authorize-browser-number"]');
  await numberEl.waitFor({ state: "visible", timeout: 15_000 });
  const digits = (await numberEl.innerText()).trim();
  assert.equal(digits, "57");

  // 4. Reopen extension popup: confirm-form restores automatically, submit 2 digits -> Connected!
  const popupReopened = await context.newPage();
  await popupReopened.goto(popupUrl, { waitUntil: "domcontentloaded" });
  await popupReopened.locator("#confirm-form").waitFor({ state: "visible", timeout: 15_000 });
  await popupReopened.fill("#confirm-number", digits);
  await popupReopened.click("#confirm-btn");
  await popupReopened.locator("#view-connected").waitFor({ state: "visible", timeout: 15_000 });
  assert.equal((await popupReopened.locator("#hub-url-display").innerText()).trim(), hubOrigin);

  // Verify stored credential is independent from Persona Web's token and pendingPairing was cleared.
  const stored = await popupReopened.evaluate(() => chrome.storage.local.get(null));
  assert.equal(stored["persona.deviceToken"], hub.extToken);
  assert.notEqual(stored["persona.deviceToken"], hub.webToken);
  assert.equal(stored["persona.deviceId"], hub.extDeviceId);
  assert.equal(stored["persona.pendingPairing"], undefined);

  // 5a. URL rules: on the connected Persona Web (hub) origin the button must never appear,
  //     because Persona Web already shows its own selection comments there.
  await webTab.bringToFront();
  await webTab.evaluate(() => {
    const p = document.body;
    const range = document.createRange();
    range.selectNodeContents(p);
    const sel = window.getSelection();
    sel.removeAllRanges();
    sel.addRange(range);
    document.dispatchEvent(new MouseEvent("mouseup", { bubbles: true, clientX: 200, clientY: 200 }));
  });
  await webTab.waitForTimeout(350);
  const hubHostCount = await webTab.locator("#persona-selection-ext-host").count();
  assert.equal(hubHostCount, 0, "Ask Persona must not inject its button on the connected hub origin");

  // 5b. Open an article webpage on a DIFFERENT origin, highlight text -> Ask Persona -> comment.
  const articlePage = await context.newPage();
  await articlePage.goto(articleUrl, { waitUntil: "domcontentloaded" });
  await selectQuoteAndWaitForButton(articlePage);
  const composer = articlePage.locator("#persona-selection-ext-host");
  await composer.locator(".floating-btn").click();
  await composer.locator("textarea").fill("Summarize this security guarantee");
  await composer.locator(".send-btn").click();

  await articlePage.waitForFunction(() => {
    const host = document.querySelector("#persona-selection-ext-host");
    const txt = host?.shadowRoot?.textContent || "";
    return /Sent to Persona|已发送到 Persona|Personaに送信しました/.test(txt);
  }, null, { timeout: 15_000 });

  // Stayed on the same webpage without navigating away.
  assert.equal(articlePage.url(), articleUrl);

  // Verify hub received the exact <persona-context> payload under the extension's independent credential.
  assert.equal(hub.receivedMessages.length, 1);
  const delivered = hub.receivedMessages[0];
  assert.equal(delivered.token, hub.extToken);
  assert.equal(delivered.client, "browser-extension/1");
  assert.ok(delivered.clientMsgId);
  assert.equal(delivered.opId, delivered.clientMsgId);
  assert.equal(
    delivered.text,
    `<persona-context kind="context" title="E2E Extension Article" url="${articleUrl}">\nPersona keeps each browser extension credential independent and revocable from Settings.\n</persona-context>\n\nSummarize this security guarantee`,
  );

  // The draft bar is in a closed shadow root. Exercise it with trusted pointer
  // events at the rendered accessibility node, not page-script click events.
  const cdp = await context.newCDPSession(articlePage);
  const axNode = async (name, role) => {
    const { nodes } = await cdp.send("Accessibility.getFullAXTree");
    return nodes.find((node) => !node.ignored && node.name?.value === name && node.role?.value === role);
  };
  async function clickDraft(name) {
    const node = await axNode(name, "button");
    assert.ok(node?.backendDOMNodeId, `Missing draft action: ${name}`);
    const { model: { border } } = await cdp.send("DOM.getBoxModel", { backendNodeId: node.backendDOMNodeId });
    await articlePage.mouse.click((border[0] + border[4]) / 2, (border[1] + border[5]) / 2);
  }
  async function openQuote() {
    await selectQuoteAndWaitForButton(articlePage);
    await composer.locator(".floating-btn").click();
  }
  await openQuote();
  await composer.locator("textarea").fill("First note");
  await composer.locator(".draft-btn").click();
  await openQuote();
  await composer.locator(".pick-element-btn").click();
  const picker = articlePage.locator("#persona-annotation-host");
  await picker.locator(".mode-toggle").waitFor();
  const heading = await articlePage.locator("article h1").boundingBox();
  await articlePage.mouse.click(heading.x + 20, heading.y + 14);
  await picker.locator("textarea").fill("Second note");
  await picker.locator(".draft").click();
  await openQuote();
  await composer.locator(".pick-element-btn").click();
  await picker.locator(".mode-toggle").click();
  await articlePage.mouse.move(350, 240);
  await articlePage.mouse.down();
  await articlePage.mouse.move(500, 340);
  await articlePage.mouse.up();
  await picker.locator("textarea").fill("Third note");
  const destination = picker.locator("select");
  await destination.focus();
  await destination.locator('option:has-text("Review conversation")').waitFor({ state: "attached" });
  await destination.press("ArrowDown");
  assert.equal(await destination.locator("option:checked").textContent(), "Review conversation");
  await picker.locator(".draft").click();
  await clickDraft("Review annotation 2");
  await articlePage.keyboard.press("End");
  await articlePage.keyboard.insertText(" revised");
  await clickDraft("Save note");
  await clickDraft("Review annotation 1");
  await clickDraft("Remove draft");
  await clickDraft("Undo");
  assert.ok(await axNode("Annotation drafts (3)", "StaticText"));

  await clickDraft("Send all");
  await waitUntil(async () => Boolean(await axNode("This destination is not available. Nothing was sent to another conversation.", "StaticText")));
  assert.equal(hub.receivedMessages.length, 1, "a refused explicit destination must not fall back to main");
  assert.ok(await axNode("Annotation drafts (3)", "StaticText"));
  await clickDraft("Send all");
  await waitUntil(async () => Boolean(await axNode("Retry", "button")));
  assert.ok(await axNode("Annotation drafts (3)", "StaticText"));
  await clickDraft("Retry");
  await waitUntil(async () => !(await axNode("Send all", "button")) && !(await axNode("Retry", "button")) && !(await axNode("Annotation drafts (3)", "StaticText")));
  assert.equal(hub.annotationRequests.length, 3);
  assert.equal(hub.annotationReceipts.size, 1);
  assert.deepEqual(hub.annotationRequests[1], hub.annotationRequests[2]);
  const batch = hub.annotationRequests[1].text;
  assert.deepEqual([...batch.matchAll(/<annotation n="(\d+)" kind="(\w+)">/g)].map((match) => match.slice(1)),
    [["1", "selection"], ["2", "element"], ["3", "region"]]);
  assert.match(batch, /First note[\s\S]+Second note revised[\s\S]+Third note/);
  assert.equal(hub.receivedMessages.length, 1);

  // The element and region pickers still send a single note without the draft bar.
  await openQuote();
  await composer.locator(".pick-element-btn").click();
  await picker.locator(".mode-toggle").waitFor();
  await articlePage.mouse.click(heading.x + 20, heading.y + 14);
  await picker.locator("textarea").fill("Send this element to the Agent");
  await destination.focus();
  await destination.locator('option:has-text("Review agent")').waitFor({ state: "attached" });
  await destination.press("End");
  await destination.locator('option:checked:has-text("Review agent")').waitFor({ state: "attached" });
  await picker.locator(".send").click();
  await picker.waitFor({ state: "detached" });
  assert.equal(hub.agentMessages.length, 1);
  assert.match(hub.agentMessages[0].text, /Send this element to the Agent/);
  assert.doesNotMatch(hub.agentMessages[0].text, /<annotation n=/);

  await openQuote();
  await composer.locator(".pick-element-btn").click();
  await picker.locator(".mode-toggle").click();
  await articlePage.mouse.move(350, 240);
  await articlePage.mouse.down();
  await articlePage.mouse.move(500, 340);
  await articlePage.mouse.up();
  await picker.locator("textarea").fill("Send this region to the main conversation");
  await destination.focus();
  await destination.locator('option:has-text("Review conversation")').waitFor({ state: "attached" });
  await destination.press("Home");
  assert.equal(await destination.inputValue(), "");
  await picker.locator(".send").click();
  await picker.waitFor({ state: "detached" });
  assert.equal(hub.receivedMessages.length, 2);
  assert.match(hub.receivedMessages[1].text, /<persona-context kind="annotation"[\s\S]+Send this region to the main conversation/);
  assert.doesNotMatch(hub.receivedMessages[1].text, /<annotation n=/);
  await cdp.detach();

  // 6. URL rules in the popup: blacklist hides a matching site; whitelist shows only matches.
  await popupReopened.bringToFront();
  await popupReopened.fill("#url-rules-list", "127.0.0.1");
  await popupReopened.waitForTimeout(500); // debounced save
  const blockedPage = await context.newPage();
  await blockedPage.goto(articleUrl, { waitUntil: "domcontentloaded" });
  await blockedPage.evaluate(selectQuoteInPage);
  await blockedPage.waitForTimeout(350);
  assert.equal(
    await blockedPage.locator("#persona-selection-ext-host .floating-btn").count(),
    0,
    "blacklisted host must not show Ask Persona",
  );

  // Switch to whitelist with a rule that does NOT match the article origin -> still hidden.
  await popupReopened.selectOption("#url-rules-mode", "whitelist");
  await popupReopened.fill("#url-rules-list", "docs.example.com/*");
  await popupReopened.waitForTimeout(500); // debounced save
  await blockedPage.reload({ waitUntil: "domcontentloaded" });
  await blockedPage.evaluate(selectQuoteInPage);
  await blockedPage.waitForTimeout(350);
  assert.equal(
    await blockedPage.locator("#persona-selection-ext-host .floating-btn").count(),
    0,
    "whitelist must hide non-matching sites",
  );

  // Add a matching whitelist rule -> the button appears again.
  await popupReopened.fill("#url-rules-list", "127.0.0.1/*");
  await popupReopened.waitForTimeout(500);
  await blockedPage.reload({ waitUntil: "domcontentloaded" });
  await selectQuoteAndWaitForButton(blockedPage);

  console.log("VERDICT PASS: Chromium MV3 Web authorization -> independent pairing -> URL rules -> selection comment to main chat");
} finally {
  if (context) await context.close();
  hub.server.close();
  articleServer.close();
  fs.rmSync(userDataDir, { recursive: true, force: true });
}
