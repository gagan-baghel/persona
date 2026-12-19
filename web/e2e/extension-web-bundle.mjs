// node web/e2e/extension-web-bundle.mjs <loopback Web origin> <screenshot directory> [chromium|webkit|electron]
import assert from "node:assert/strict";
import { mkdir, mkdtemp, readFile, rm } from "node:fs/promises";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium, webkit, _electron } from "playwright-core";

const [base, directory, engine = "chromium"] = process.argv.slice(2);
const { origin, hostname } = new URL(base);
assert.ok(["127.0.0.1", "localhost", "[::1]"].includes(hostname), "use a local Web server");
assert.ok(["chromium", "webkit", "electron"].includes(engine));
await mkdir(directory, { recursive: true });

const extension = "example-workbench";
const page = "custom";
const digest = "a".repeat(64);
const backend = "b".repeat(64);
const activation = "workbench-activation";
const appPath = `/extension/${extension}`;
const apiPath = `/api/v1/extensions/${extension}`;
const ownerPath = `${apiPath}/-/web-bundles/${page}`;
const runtimePath = `${apiPath}/web-bundles/${page}`;
const html = `<link rel="stylesheet" href="assets/styles.css"><main>
  <h1>Example workbench</h1>
  <button id="solve">Calculate</button> <button id="reset">Reset record</button> <button id="other">Other action</button>
  <button id="unlock">Unlock</button> <button id="copy">Copy code</button>
  <p id="result">Ready</p><p id="isolated"></p>
  <p id="rows"></p><img src="./assets/icon.png" width="32" alt="">
  </main><script type="module" src="./assets/workbench.js"></script>`;
const script = `
  import { title } from "./title.js";
  export function format(label) { return label + " activity"; }
  document.querySelector("h1").textContent = title();
  const result = document.getElementById("result");
  fetch("https://example.com").catch(() => document.getElementById("isolated").textContent = "Offline content");
  const refresh = async () => {
    const data = await persona.data.query("read", { range: [0, 2] });
    document.getElementById("rows").textContent = data.version + ": " + data.content.length;
  };
  persona.events.subscribe("ui.invalidate", event => {
    if (JSON.stringify(event) !== '{"topic":"ui.invalidate"}') throw new Error("Unexpected event data");
    refresh();
  });
  persona.theme.subscribe(theme => document.body.dataset.accent = theme.vars["--p-accent"]);
  refresh();
  persona.data.query("unlisted").catch(() => {});
  persona.actions.invoke("solve", {input: "startup"}).catch(() => {});
  document.getElementById("unlock").onclick = () => persona.actions.invoke("unlock", { verification_method: "biometric" })
    .catch(error => { result.textContent = error.code === "web_bundle_biometric_required" ? "Unlock declined" : "Unexpected error"; });
  document.getElementById("copy").onclick = () => persona.actions.invoke("copy").then(receipt => {
    result.dataset.receipt = JSON.stringify(receipt);
    result.textContent = "Copy complete";
  }).catch(() => { result.textContent = "Copy declined"; });
  for (const [id, action] of [["solve", "solve"], ["reset", "reset"], ["other", "unlisted"]]) {
    const button = document.getElementById(id);
    button.onclick = () => {
      const call = id === "solve" ? persona.invokeAction(action, {input: "fixture"}) : persona.actions.invoke(action, { rows: [1, 2] });
      call.catch(() => false).then(value => { result.textContent = value ? value.data?.title ?? value.state : "Action declined"; });
      setTimeout(() => persona.invokeAction("solve", {input: "timer"}), 50);
    };
  }`;
const styles = `@import "./type.css";main { padding: 1rem; font-family: Local; } button { font-weight: 700; padding: 0.5rem; }`;
const resources = {
  scripts: {
    "assets/workbench.js": script,
    "assets/title.js": `import { format } from "./workbench.js"; import labels from "./labels.json"; export const title = () => format(labels.title);`,
  },
  styles: { "assets/styles.css": styles, "assets/type.css": "@font-face{font-family: Local;src:url(./local.woff2)}" } };
const assets = {
  "assets/labels.json": `data:application/json;base64,${Buffer.from('{"title":"Monthly"}').toString("base64")}`,
  "assets/icon.png": `data:image/png;base64,${await readFile(new URL("../public/app-icon-64.png", import.meta.url), "base64")}`,
  "assets/local.woff2": `data:font/woff2;base64,${await readFile(new URL("../src/ui/font-assets/inter-latin-wght-normal.woff2", import.meta.url), "base64")}`,
};
const empty = { machines: [], sessions: [], agents: [], groups: [], items: [], interactions: [], todos: [], workflows: [],
  extensions: [], conversations: [], providers: [], channels: [], personas: [], count: 0, total: 0 };

async function verify(browser, width, theme, textSize, provenance) {
  const electron = engine === "electron";
  const context = electron ? browser.context() : await browser.newContext({ viewport: { width, height: 900 }, colorScheme: theme,
    locale: "en-US", reducedMotion: "reduce", serviceWorkers: "block" });
  await context.addInitScript(({ theme, textSize }) => {
    if (window.top !== window) return;
    localStorage.setItem("persona.token", "fixture-token");
    localStorage.setItem("persona.language", "en");
    localStorage.setItem("persona.theme", theme);
    localStorage.setItem("persona.text-size", textSize);
  }, { theme, textSize });

  let revision = "initial";
  let phase = provenance === "official_signed" ? "enabled" : "reviewed_pending_owner";
  let grant = "active-grant";
  const decisions = [];
  let statusReads = 0;
  const startedAt = "2026-01-01T12:00:00Z";
  const attempts = [];
  const consumptions = [];
  const queries = [];
  const blocked = [];
  const errors = [];
  const outside = [];
  const bundleReads = [];
  let push;
  const status = () => ({
    identity: { extension_id: extension, page_id: page }, extension_name: "Example extension", page_title: "Workbench",
    activation_id: activation, digest, page_revision: revision, entry: "index.html",
    tier: "privileged", backend_artifact_digest: backend, state: phase, provenance,
    publisher: provenance !== "unsigned" ? "fixture-key" : "unsigned",
    files: Object.entries({ "index.html": html, ...resources.scripts, ...resources.styles, ...assets }).map(([path, value]) => ({ path, sha256: digest, bytes: value.length })),
    static_scan_summary: { findings: [] }, allowed_queries: ["read"],
    action_contract: { allowed_actions: ["solve", "reset", "unlock", "copy"], confirm_actions: ["reset"], destructive_actions: ["reset"],
      biometric_actions: ["unlock"], biometric_or_confirm_actions: ["copy"] },
    revoked: phase !== "enabled" && revision === "after-revocation",
    ...(phase === "enabled" ? { grant: { id: grant, digest, page_revision: revision, granted_at: startedAt } } : {}),
  });
  await context.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (url.origin !== origin) { outside.push(url.href); return route.abort(); }
    if (!url.pathname.startsWith("/api/v1/")) return route.continue();
    const send = (json, status = 200) => route.fulfill({ status, json });
    const path = url.pathname.replace("/api/v1/plugins", "/api/v1/extensions");
    if (path === "/api/v1/managers") return send({ default: "assistant", managers: [{ id: "assistant", name: "Persona", online: true, builtin: true }] });
    if (path === "/api/v1/extensions/-/ui") {
      assert.equal(request.headers()["x-persona-ui-capabilities"], "web_bundle");
      return send({ ui: [
      { id: page, extension, placement: "nav_page", title: "Workbench", fallback_ui: "standard", web_bundle: { tier: "privileged", entry: "index.html" } },
      { id: "standard", extension, placement: "extension_page", title: "Standard page" },
      ] });
    }
    if (path === `${apiPath}/-/ui/standard`) return send({ view: { title: "Standard page", sections: [{ items: [{ type: "text", text: "Standard declarative view" }] }] } });
    if (path === `${apiPath}/-/ui/${page}`) return send({ view: { sections: [] } });
    if (path === ownerPath) { statusReads++; return send(status()); }
    if (path === `${ownerPath}/authorize` || path === `${ownerPath}/revoke`) {
      assert.deepEqual(request.postDataJSON(), { digest, page_revision: revision });
      decisions.push(path);
      phase = path.endsWith("/authorize") ? "enabled" : "reviewed_pending_owner";
      if (phase === "enabled") grant = `grant-${decisions.length}`;
      else revision = "after-revocation";
      return send(status());
    }
    if (path.startsWith(`${ownerPath}/`) || path.endsWith("/models")) errors.push(path);
    if (path === `${runtimePath}/payload`) {
      bundleReads.push(phase);
      assert.equal(phase, "enabled");
      assert.equal(url.searchParams.get("digest"), digest);
      return send({ digest, revision, entry: "index.html", html, assets, resources });
    }
    if (path.startsWith(`${runtimePath}/queries/`)) {
      assert.equal(path, `${runtimePath}/queries/read`);
      assert.equal(request.method(), "POST");
      assert.deepEqual(request.postDataJSON(), { digest, page_revision: revision, activation_id: activation,
        grant_id: grant, backend_artifact_digest: backend, params: { range: [0, 2] } });
      queries.push(path);
      return send({ data: { version: queries.length, content: "x".repeat(32768) } });
    }
    if (path === `${runtimePath}/copy-refs/test-reference/consume`) {
      assert.equal(request.method(), "POST");
      consumptions.push(request.postDataJSON());
      return send({ text: "fixture-private-value", sensitive: true, clear_after_seconds: 5, label: "Code", toast: "Code copied" });
    }
    if (path.startsWith(`${runtimePath}/actions/`)) {
      const action = path.split("/").at(-1);
      const body = request.postDataJSON();
      attempts.push({ action, body });
      if (action === "copy") return send({ protected_copy: { ref: "test-reference", expires_at: new Date(Date.now() + 30000).toISOString(), clear_after_seconds: 5 } });
      return send(action === "solve" ? { state: "Calculation complete" } : { data: { title: "Record reset" } });
    }
    return send(empty);
  });
  await context.routeWebSocket("**/api/v1/ws**", (socket) => socket.onMessage((raw) => {
    const message = JSON.parse(String(raw));
    if (message.type === "client_hello") {
      push = (event) => socket.send(JSON.stringify(event));
      const features = ["extensions", "extension_ui_slots", "managers"];
      if (electron) features.push("desktop_unregister");
      push({ type: "hello", server_version: "fixture", features });
      push({ type: "machines", machines: [] });
      push({ type: "sessions", sessions: [] });
    } else if (message.type === "app_ping") socket.send(JSON.stringify({ type: "pong" }));
  }));

  const view = electron ? await browser.firstWindow() : await context.newPage();
  view.setDefaultTimeout(20_000);
  view.on("pageerror", (error) => errors.push(error.message));
  view.on("console", (message) => {
    if (/fixture-private-value|test-reference/.test(message.text())) errors.push("Protected copy leaked to the console");
    if (electron && message.text().includes("Unsafe attempt to initiate navigation") && message.text().includes("allow-top-navigation")) return;
    if (message.text().includes("https://example.com") && /Content Security Policy|connect-src/i.test(message.text())) {
      blocked.push(message.text());
      return;
    }
    // The app shell's keyboard viewport hint is Chromium-only.
    if (engine === "webkit" && message.text() === 'Viewport argument key "interactive-widget" not recognized and ignored.') return;
    if (message.type() === "error") errors.push(message.text());
  });
  const outer = view.locator("[data-extension-web-sandbox] iframe");
  const frame = electron ? outer.contentFrame() : outer.contentFrame().frameLocator("iframe");
  const risk = view.locator("[data-extension-web-risk-card]");
  const dialog = view.getByRole("dialog");
  const name = `${engine}-${width}-${theme}-${textSize}-${provenance}`;
  const shot = async (step) => {
    assert.equal(await view.evaluate(() => document.documentElement.scrollWidth > innerWidth + 1), false, step);
    await view.screenshot({ path: join(directory, `${name}-${step}.png`), animations: "disabled" });
  };
  try {
    await view.goto(`${origin}${appPath}/${page}`);
    if (phase !== "enabled") {
      await risk.waitFor();
      assert.equal(bundleReads.length, 0);
      await shot("risk");
      await risk.getByText(provenance === "unsigned" ? "Unsigned / Local" : "Third-party signature · fixture-key").waitFor();
      await risk.getByText("Can modify or delete data").waitFor();
      await risk.getByText("Sensitive actions").waitFor();
      await view.getByTestId("ext-web-authorize-btn").click();
    }
    await frame.getByText("Offline content", { exact: true }).waitFor();
    assert.ok(blocked.length > 0);
    assert.equal(await outer.getAttribute("sandbox"), "allow-scripts");
    assert.match(await outer.getAttribute("name"), /^persona-html-sandbox:/);
    await frame.getByText("Monthly activity").waitFor();
    await frame.getByText("1: 32768").waitFor();
    if (electron) {
      assert.equal(await view.evaluate(() => window.personaDesktop.htmlSandbox.verified), true);
      const imports = await frame.locator('script[type="importmap"]').evaluate(el => JSON.parse(el.textContent).imports);
      assert.deepEqual(Object.keys(imports).sort(), ["module:assets/labels.json", "module:assets/title.js", "module:assets/workbench.js"]);
      for (const url of Object.values(imports)) assert.match(url, /^blob:null\//);
      assert.equal(await browser.evaluate((_, urls) => globalThis.bundleSandbox.replayModulePolicy(urls), Object.values(imports)), true);
      console.log("Electron verified; policy replay passed for guest import map", imports);
    }
    assert.equal(await frame.locator("img").evaluate(async image => { await image.decode(); return image.naturalWidth; }), 64);
    assert.equal(await frame.locator("main").evaluate(async () => (await document.fonts.load("16px Local")).length), 1);
    assert.equal(await frame.locator("main").evaluate(() => Object.isFrozen(persona) && !persona.reply && !persona.open && !persona.host &&
      Object.keys(persona.theme.vars).length === 25 && window.origin === "null"), true);
    const invalidate = { type: "extension_ui", extension, id: page, invalidate: true, manager: "assistant", private: "must not cross" };
    push({ ...invalidate, extension: "other" });
    push({ ...invalidate, manager: "other" });
    push({ ...invalidate, id: "other" });
    push(invalidate);
    await frame.getByText("2: 32768").waitFor();
    await frame.locator("main").evaluate(element => element.dataset.marker = "preserved");
    await view.evaluate(() => document.documentElement.style.setProperty("--accent", "rgb(17 29 41)"));
    await frame.locator('body[data-accent="rgb(17 29 41)"] main[data-marker=preserved]').waitFor();
    assert.equal(await frame.locator("main").evaluate(() => getComputedStyle(document.documentElement).getPropertyValue("--p-accent").trim()), "rgb(17 29 41)");
    assert.equal(queries.length, 2);
    assert.equal(bundleReads.length, 1);
    assert.equal(await view.locator("vite-error-overlay").count(), 0);
    assert.deepEqual(decisions, provenance === "official_signed" ? [] : [`${ownerPath}/authorize`]);
    const initialReads = statusReads;
    const solve = frame.getByRole("button", { name: "Calculate" });
    assert.equal(await solve.evaluate((el) => getComputedStyle(el).fontWeight), "700");
    assert.ok(await view.locator("[data-extension-web-chrome]").evaluate(bar =>
      bar.querySelector("[data-chrome-publisher-verified]").getBoundingClientRect().right <= bar.lastElementChild.getBoundingClientRect().left));
    await shot("sandbox");
    await solve.evaluate((el) => el.click());
    await frame.getByText("Action declined", { exact: true }).waitFor();
    assert.equal(attempts.length, 0, "startup and simulated clicks cannot dispatch");
    await solve.press("Enter");
    await frame.getByText("Calculation complete", { exact: true }).waitFor();
    assert.deepEqual(attempts, [{ action: "solve", body: { digest, page_revision: revision, activation_id: activation,
      grant_id: grant, backend_artifact_digest: backend, payload: { input: "fixture" }, confirmed: false, user_gesture: true } }]);
    await frame.getByRole("button", { name: "Other action" }).click();
    await frame.getByText("Action declined", { exact: true }).waitFor();
    assert.equal(attempts.length, 1, "unlisted actions cannot dispatch");

    const reset = frame.getByRole("button", { name: "Reset record" });
    await reset.click();
    await dialog.getByText("This action can change or remove data.").waitFor();
    await shot("confirm");
    assert.equal(attempts.length, 1);
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await dialog.waitFor({ state: "hidden" });
    assert.equal(attempts.length, 1);
    await reset.click();
    await view.getByTestId("ext-web-confirm-action").click();
    await frame.getByText("Record reset", { exact: true }).waitFor();
    assert.equal(attempts.length, 2);
    assert.equal(attempts[1].action, "reset");
    assert.equal(attempts[1].body.confirmed, true);
    assert.deepEqual(attempts[1].body.params, { rows: [1, 2] });

    if (engine === "chromium") {
      await context.grantPermissions(["clipboard-read", "clipboard-write"], { origin });
      await frame.getByRole("button", { name: "Unlock" }).click();
      await frame.getByText("Unlock declined", { exact: true }).waitFor();
      await view.getByText(/This action requires biometrics/).first().waitFor();
      assert.equal(await dialog.count(), 0);
      assert.equal(attempts.length, 2);
      await shot("biometric");
      await frame.getByRole("button", { name: "Copy code" }).click();
      await dialog.getByText(/Biometrics aren’t available here/).waitFor();
      await view.getByText(/This action requires biometrics/).first().waitFor({ state: "hidden", timeout: 1500 });
      assert.equal(attempts.length, 2);
      await shot("reauthorize");
      await view.getByTestId("ext-web-confirm-action").click();
      await frame.getByText("Copy complete", { exact: true }).waitFor();
      const instance = { digest, page_revision: revision, activation_id: activation, grant_id: grant, backend_artifact_digest: backend };
      assert.deepEqual(attempts[2], { action: "copy", body: { ...instance, user_gesture: true, confirmed: true, verification_method: "owner_confirm" } });
      assert.deepEqual(consumptions, [instance]);
      assert.deepEqual(JSON.parse(await frame.locator("#result").getAttribute("data-receipt")), {
        copied: true, protectedCopyApplied: true, label: "Code", toast: "Code copied",
      });
      assert.equal(await view.evaluate(async () => (await navigator.clipboard.readText()) === "fixture-private-value"), true);
      assert.equal(await view.evaluate(() => /fixture-private-value|test-reference/.test(document.body.innerHTML + JSON.stringify(localStorage))), false);
      assert.equal(await frame.locator("main").evaluate(element => /fixture-private-value|test-reference/.test(element.outerHTML)), false);
      await view.getByText(/try to clear the clipboard/).first().waitFor();
      await shot("copied");
      if (provenance === "official_signed") await view.waitForFunction(async () => await navigator.clipboard.readText() === "");
      if (provenance === "unsigned") {
        await view.evaluate(() => navigator.clipboard.writeText("replacement"));
        await view.waitForTimeout(5500);
        assert.equal(await view.evaluate(() => navigator.clipboard.readText()), "replacement");
      }
    }
    const beforeRevoke = attempts.length;
    await reset.click();
    await dialog.waitFor();
    assert.equal(statusReads, initialReads, "no background status polls");
    phase = "reviewed_pending_owner";
    revision = "after-revocation";
    push({ type: "extensions.web_bundle_grant_revoked", manager: "assistant", grant_id: grant });
    await risk.waitFor();
    assert.equal(await view.getByTestId("ext-web-authorize-btn").isEnabled(), true);
    await dialog.waitFor({ state: "hidden" });
    assert.equal(await view.locator("[data-extension-web-sandbox] iframe").count(), 0);
    assert.equal(attempts.length, beforeRevoke, "revocation cancels the pending confirmation");
    await risk.getByText("Disabled", { exact: true }).waitFor();
    await shot("disabled");
    await risk.getByRole("button", { name: "Enable again" }).click();
    await frame.getByText("Offline content", { exact: true }).waitFor();
    if (electron) {
      assert.equal(await frame.locator("main").evaluate(() => {
        try { top.location.href = "https://example.com/top"; } catch (error) { return error.name; }
      }), "SecurityError");
      await frame.locator("main").evaluate(() => { location.href = "https://example.com/escape"; });
      assert.equal(new URL(view.url()).pathname, `${appPath}/${page}`);
      assert.equal(await frame.locator("main").evaluate(() => location.href), "about:srcdoc");
    }
    if (engine === "chromium" && provenance === "official_signed") {
      await frame.locator("main").evaluate(() => { location.href = "https://example.com/escape"; });
      await view.locator('[data-sandbox-reason="crash"]').waitFor();
      assert.ok(blocked.some(message => message.includes("frame-src")));
    }
    await view.getByTestId("ext-web-revoke-btn").click();
    await risk.getByRole("button", { name: "Enable again" }).waitFor();
    assert.deepEqual(decisions.slice(-2), [`${ownerPath}/authorize`, `${ownerPath}/revoke`]);
    await view.getByTestId("ext-web-fallback-btn").click();
    await view.getByText("Standard declarative view").waitFor();
    assert.equal(new URL(view.url()).pathname, `${appPath}/standard`);
    assert.deepEqual(errors, []);
    assert.deepEqual(outside, []);
    console.log(`PASS ${name} sealed modules/JSON/font/image, 32 KiB query, invalidation, live theme, gesture, consent, revocation, fallback, CSP and zero external requests${engine === "chromium" ? ", biometric refusal, owner confirmation and private clipboard delivery" : ""}`);
  } catch (error) {
    console.error({ errors, outside, queries, frames: view.frames().map(frame => frame.url()), body: (await view.locator("body").innerText()).slice(-600) });
    throw error;
  } finally {
    if (!electron) await context.close();
  }
}

async function verifyElectron(theme) {
  const entry = fileURLToPath(new URL("../../desktop/scripts/e2e-html-sandbox.mjs", import.meta.url));
  const profile = await mkdtemp(join(tmpdir(), "persona-bundle-"));
  let electron;
  try {
    electron = await _electron.launch({
      executablePath: createRequire(entry)("electron"),
      args: ["--no-sandbox", "--disable-gpu", "--no-proxy-server", "--host-resolver-rules=MAP example.com ~NOTFOUND", `--user-data-dir=${profile}`, entry],
      env: { ...process.env, PERSONA_HTML_SANDBOX_E2E_CHILD: "1", PERSONA_WEB_BUNDLE_E2E_ORIGIN: origin },
    });
    await verify(electron, 1440, theme, "standard", "third_party_signed");
    const view = await electron.firstWindow();
    await view.evaluate(() => {
      const probe = document.createElement("iframe");
      probe.name = "persona-html-sandbox:web-bundle";
      probe.sandbox = "allow-scripts";
      probe.srcdoc = "<main>Without CSP</main>";
      document.body.append(probe);
    });
    const probe = view.frameLocator('iframe[name="persona-html-sandbox:web-bundle"]').locator("main");
    assert.equal(await probe.evaluate(() => fetch("https://example.com").then(() => "escaped", () => "blocked")), "blocked");
    const trace = await electron.evaluate(() => globalThis.bundleSandbox.trace);
    console.log("Electron guards", JSON.stringify(trace));
    const fetches = trace.requests.filter(request => request.url === "https://example.com/");
    assert.ok(fetches.length && fetches.every(request => request.resourceType === "xhr" && request.cancel &&
      request.frame?.origin === "null" && request.frame.url === "about:srcdoc" && request.frame.name === "persona-html-sandbox:web-bundle"));
    assert.ok(trace.navigations.some(nav => nav.url === "https://example.com/escape"));
    assert.ok(trace.navigations.every(nav => nav.blocked));
    console.log("PASS Electron: CSP blocked bundle fetch; webRequest cancelled the no-CSP probe; top and frame navigation blocked");
  } finally {
    await electron?.close();
    await rm(profile, { recursive: true, force: true });
  }
}

if (engine === "electron") {
  for (const theme of ["light", "dark"]) await verifyElectron(theme);
} else {
  const browser = await (engine === "webkit" ? webkit : chromium).launch({ ...(process.env.PERSONA_E2E_BROWSER ? { executablePath: process.env.PERSONA_E2E_BROWSER } : {}) });
  try {
    for (const width of [1440, 390]) {
      for (const theme of ["light", "dark"]) {
        for (const textSize of ["standard", "large"]) await verify(browser, width, theme, textSize, "third_party_signed");
      }
    }
    await verify(browser, 1440, "light", "standard", "official_signed");
    await verify(browser, 390, "dark", "large", "unsigned");
  } finally {
    await browser.close();
  }
}
