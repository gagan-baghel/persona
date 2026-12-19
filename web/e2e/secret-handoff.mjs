// Screenshots of secret references and the hand-off card (#3962) in the real web app: the card in the main
// conversation, a secret that holds a reference with its dialog, and a secret provider's page (who uses its references,
// its Always rules, the confirm before one is removed). Light and dark, desktop and phone.
// Usage: node web/e2e/secret-handoff.mjs <web-origin> <artifactDir> [--chromium <executable>] [--card agent|fill|app|script|function]
//   [--language en|zh-Hans|ja] [--phone-only]
// --card picks the card: an Agent's hand-off (the default, with the secret and provider pages too), a browser fill or an
// app's fill (#20352), or a hand-off to a launcher script or a shell function (#20563); the others shoot the card only.
// Every hub request and the socket are answered in the browser with invented data; nothing reaches a hub.
import assert from "node:assert/strict";
import { mkdir, writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import { chromium } from "playwright-core";

const args = process.argv.slice(2);
const chromiumAt = args.includes("--chromium") ? args.splice(args.indexOf("--chromium"), 2)[1] : undefined;
const cardKind = args.includes("--card") ? args.splice(args.indexOf("--card"), 2)[1] : "agent";
const language = args.includes("--language") ? args.splice(args.indexOf("--language"), 2)[1] : "en";
const phoneOnly = args.includes("--phone-only") ? (args.splice(args.indexOf("--phone-only"), 1), true) : false;
assert.ok(["agent", "fill", "app", "script", "function"].includes(cardKind), "--card is agent, fill, app, script or function");
assert.ok(["en", "zh-Hans", "ja"].includes(language), "--language is en, zh-Hans or ja");
const [address, artifacts, ...extra] = args;
assert.ok(address && artifacts && !extra.length, "Supply the web origin and artifact directory");
const base = new URL(address);
assert.ok(["127.0.0.1", "localhost", "[::1]"].includes(base.hostname), "Use a loopback web server");
const output = resolve(artifacts);
await mkdir(output, { recursive: true });

const AT = "2026-01-01T10:00:00Z";
const MAIN = "example-main";
const MACHINE = { id: "example", name: "Computer A", online: true, os: "linux" };
const LAPTOP = { id: "laptop", name: "Laptop", online: true, os: "darwin" };
const SESSION = { machine_id: MACHINE.id, session_id: MAIN, title: "Persona", state: "needs_you", status: "needs_you", cwd: "/example", updated_at: AT, started_by_persona: true, assistant: true, capabilities: { send: true, interrupt: true, approve: true } };
const ITEMS = [
  { id: "u1", seq: 1, role: "user", kind: "text", text: "Start an Agent on the laptop to fix the release CI; it needs the example registry token.", ts: AT },
  { id: "a1", seq: 2, role: "assistant", kind: "text", text: "I'll start it with the token from the example vault once you approve.", ts: AT },
];
const HANDOFF = {
  id: "example-handoff", machine_id: MACHINE.id, session_id: MAIN, kind: "permission", agent: "claude", tool_name: "secret_handoff", created_at: AT,
  tool_title: "Hand secrets to an Agent",
  tool_input: {
    variables: [
      { name: "REGISTRY_TOKEN", provider: "example-vault", provider_name: "Example Vault", title: "Registry token › credential" },
      { name: "DEPLOY_KEY", provider: "example-vault", provider_name: "Example Vault", title: "Deploy key › private key" },
    ],
    agent: "Fix the release CI", machine_name: LAPTOP.name, cwd: "~/code/example-app", prompt: "Fix the release CI: the publish step fails to log in to the registry.",
  },
  summary: "Give Example Vault › Registry token › credential as REGISTRY_TOKEN to “Fix the release CI” on Laptop, for this run only. Approve on iPhone or the web.",
  always_label: "skips this card for these items with claude on Laptop, in conversations you start yourself", always_honored: true,
};
// The other cards (--card): the same card as the hub makes it for a browser fill and for launchers of the user's own.
const VARIANTS = {
  fill: {
    tool_title: "Fill secrets into a website",
    tool_input: {
      variables: [
        { name: "username", provider: "example-vault", provider_name: "Example Vault", title: "Example Login › username · Personal" },
        { name: "password", provider: "example-vault", provider_name: "Example Vault", title: "Example Login › password · Personal" },
        { name: "one-time password", provider: "example-vault", provider_name: "Example Vault", title: "Example Login › one-time password · Personal" },
      ],
      agent: "Browser", machine_name: LAPTOP.name, cwd: "https://login.example.com", prompt: "await page.fill(\"@12\", {secret: …});",
      site: "login.example.com",
    },
    summary: "The browser on Laptop fills 3 secrets into login.example.com. Approve on iPhone or the web.",
    always_label: "skips this card for these items on login.example.com on Laptop, in conversations you start yourself",
  },
  app: {
    tool_title: "Fill secrets into an app",
    tool_input: {
      variables: [
        { name: "username", provider: "example-vault", provider_name: "Example Vault", title: "Example Login › username · Personal" },
        { name: "password", provider: "example-vault", provider_name: "Example Vault", title: "Example Login › password · Personal" },
      ],
      agent: "Example Sign In", machine_name: LAPTOP.name, app: "Example Sign In", app_id: "com.example.signin",
    },
    summary: "Laptop fills 2 secrets into the app Example Sign In. Approve on iPhone or the web.",
    always_label: "skips this card for these items in Example Sign In on Laptop, in conversations you start yourself",
  },
  script: {
    tool_input: { ...HANDOFF.tool_input, launcher: "~/.local/bin/claude-work", launcher_kind: "script" },
    always_label: "skips this card for these items with claude-work on Laptop, in conversations you start yourself",
  },
  function: {
    tool_input: { ...HANDOFF.tool_input, launcher: "cw", launcher_kind: "function" },
    always_label: "skips this card for these items with cw on Laptop, in conversations you start yourself",
  },
};
// What the hub says in the other languages for the other cards, as its own strings word them.
const WORDS = {
  en: {
    fill: ["Sign in to the example dashboard at login.example.com.", "I'll fill your sign-in from Example Vault once you approve it on your phone.", "Browser",
      "The browser on Laptop fills 3 secrets into login.example.com. Approve on iPhone or the web.",
      "skips this card for these items on login.example.com on Laptop, in conversations you start yourself"],
    app: ["Sign in to the Example Sign In app on the laptop.", "I'll fill your sign-in from Example Vault once you approve it on your phone.",
      "Laptop fills 2 secrets into the app Example Sign In. Approve on iPhone or the web.",
      "skips this card for these items in Example Sign In on Laptop, in conversations you start yourself"],
    agent: ["Start an Agent on the laptop to fix the release CI; it needs the example registry token.", "I'll start it with the token from the example vault once you approve.",
      "“Fix the release CI” needs 2 secrets on Laptop, for this run only. Approve on iPhone or the web.",
      { script: "It starts the script ~/.local/bin/claude-work.", function: "It starts the shell function cw." },
      { script: "skips this card for these items with claude-work on Laptop, in conversations you start yourself", function: "skips this card for these items with cw on Laptop, in conversations you start yourself" }],
  },
  "zh-Hans": {
    fill: ["帮我登录 login.example.com 上的示例后台。", "你在手机上批准后，我用 Example Vault 里的条目把登录信息填进去。", "浏览器",
      "Laptop 上的浏览器要把 3 个密钥填进 login.example.com。请在 iPhone 或网页上批准。",
      "以后在你自己开的对话里，Laptop 上往 login.example.com 填这些条目不再询问"],
    app: ["帮我在笔记本上登录 Example Sign In 这个 App。", "你在手机上批准后，我用 Example Vault 里的条目把登录信息填进去。",
      "Laptop 要把 2 个密钥填进 App「Example Sign In」。请在 iPhone 或网页上批准。",
      "以后在你自己开的对话里，Laptop 上往「Example Sign In」填这些条目不再询问"],
    agent: ["在笔记本上开一个 Agent 修发布 CI，它要用示例仓库的令牌。", "你批准后，我用示例保险库里的令牌启动它。",
      "「Fix the release CI」要 2 个密钥，在 Laptop 上只用这一次。请在 iPhone 或网页上批准。",
      { script: "启动的是脚本 ~/.local/bin/claude-work。", function: "启动的是 shell 函数 cw。" },
      { script: "以后在你自己开的对话里，Laptop 上的 claude-work 用这些条目不再询问", function: "以后在你自己开的对话里，Laptop 上的 cw 用这些条目不再询问" }],
  },
  ja: {
    fill: ["login.example.com のサンプル管理画面にサインインして。", "スマートフォンで承認されたら、Example Vault の項目でサインイン情報を入力します。", "ブラウザ",
      "Laptop のブラウザが login.example.com にシークレットを 3 個入力します。iPhone または Web で承認してください。",
      "今後、自分で始めた会話では、Laptop で login.example.com にこれらの項目を入力するときに確認しません"],
    app: ["ノートPCの Example Sign In アプリにサインインして。", "スマートフォンで承認されたら、Example Vault の項目でサインイン情報を入力します。",
      "Laptop がアプリ「Example Sign In」にシークレットを 2 個入力します。iPhone または Web で承認してください。",
      "今後、自分で始めた会話では、Laptop で「Example Sign In」にこれらの項目を入力するときに確認しません"],
    agent: ["ノートPCで Agent を起動してリリース CI を直して。サンプルのレジストリトークンが必要です。", "承認されたら、サンプル保管庫のトークンで起動します。",
      "「Fix the release CI」がシークレットを 2 個使います（Laptop、今回の実行だけ）。iPhone または Web で承認してください。",
      { script: "起動するのはスクリプト ~/.local/bin/claude-work です。", function: "起動するのはシェル関数 cw です。" },
      { script: "今後、自分で始めた会話では、Laptop の claude-work にこれらの項目を渡すときに確認しません", function: "今後、自分で始めた会話では、Laptop の cw にこれらの項目を渡すときに確認しません" }],
  },
}[language];
const sep = language === "en" ? " " : "";
if (cardKind === "fill") {
  const [ask, reply, agent, summary, always] = WORDS.fill;
  ITEMS[0].text = ask;
  ITEMS[1].text = reply;
  VARIANTS.fill.tool_input.agent = agent;
  Object.assign(VARIANTS.fill, { summary, always_label: always });
} else if (cardKind === "app") {
  const [ask, reply, summary, always] = WORDS.app;
  ITEMS[0].text = ask;
  ITEMS[1].text = reply;
  Object.assign(VARIANTS.app, { summary, always_label: always });
} else if (cardKind !== "agent") {
  const [ask, reply, summary, starts, always] = WORDS.agent;
  ITEMS[0].text = ask;
  ITEMS[1].text = reply;
  Object.assign(VARIANTS[cardKind], { summary: summary + sep + starts[cardKind], always_label: always[cardKind] });
}
const CARD = cardKind === "agent" ? HANDOFF : { ...HANDOFF, ...VARIANTS[cardKind] };

const NOTES = {
  id: "example-notes", name: "Example Notes", kind: "process", status: "running", source: "installed", enabled: true, version: "1.2.0",
  secrets: [
    { name: "api_key", title: "API key", set: true, reference: { provider: "example-vault", provider_name: "Example Vault", reference: "op://Example/Notes API/credential", title: "Notes API › credential" } },
    { name: "webhook_secret", title: "Webhook secret", set: true, hint: "4f2a" },
  ],
};
const VAULT = {
  id: "example-vault", name: "Example Vault", kind: "process", status: "running", source: "installed", enabled: true, version: "0.2.0",
  contributes: { secret_providers: ["vault"] },
  secret_users: [
    { kind: "extension", extension: "example-notes", extension_name: "Example Notes", secret: "api_key", secret_title: "API key", reference: "op://Example/Notes API/credential" },
    { kind: "launcher", launcher: "gateway", launcher_name: "Example gateway", machine: LAPTOP.id, reference: "op://Example/Gateway/key" },
  ],
  handoff_rules: [
    { id: "0123456789abcdef", reference: "op://Example/Registry token/credential", launcher: "claude", machine: LAPTOP.id, by: "device:d1", at: AT },
  ],
};

const result = { status: "running", runs: [] };
const browser = await chromium.launch(chromiumAt ? { executablePath: chromiumAt, args: ["--no-sandbox"] } : { channel: "chrome" });
const deadline = setTimeout(() => { result.status = "timeout"; void browser.close(); }, 300_000);
const settle = (page) => page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
try {
  for (const [width, height] of phoneOnly ? [[390, 844]] : [[1280, 820], [390, 844]]) for (const theme of ["light", "dark"]) {
    const name = `${cardKind === "agent" ? "" : cardKind + "-"}${language}-${width}x${height}-${theme}`;
    const touch = width < 500;
    const locale = { en: "en-US", "zh-Hans": "zh-CN", ja: "ja-JP" }[language];
    const context = await browser.newContext({ viewport: { width, height }, locale, colorScheme: theme, reducedMotion: "reduce", isMobile: touch, hasTouch: touch });
    await context.addInitScript(`localStorage.setItem('persona.token','example');localStorage.setItem('persona.language','${language}');localStorage.setItem('persona.theme','${theme}');`);
    await context.route(/^https?:\/\/(?!127\.0\.0\.1|localhost|\[::1\])/, (route) => route.abort());
    await context.route("**/api/v1/**", (route) => {
      const path = new URL(route.request().url()).pathname.replace("/api/v1", "");
      if (route.request().method() !== "GET") return route.fulfill({ status: 200, contentType: "application/json", body: "{}" });
      const data = path === "/machines" ? { machines: [MACHINE, LAPTOP] }
        : path === "/sessions" ? { sessions: [SESSION] }
        : path === "/interactions" ? { interactions: [CARD] }
        : path === "/assistant" ? { machine_id: MACHINE.id, main: MAIN, conversations: [SESSION], tasks: [], memory: [] }
        : path.endsWith("/feed") ? { items: [], plans: {}, task_cards: [] }
        : path === "/todos" ? { todos: [] }
        : path.endsWith("/items") ? { items: ITEMS, has_more: false }
        : /^\/sessions\/[^/]+\/[^/]+$/.test(path) ? { session: SESSION }
        : path === "/extensions" ? { extensions: [NOTES, VAULT] }
        : path === `/extensions/${NOTES.id}/-/` ? NOTES
        : path === `/extensions/${VAULT.id}/-/` ? VAULT
        : {};
      return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(data) });
    });
    await context.routeWebSocket("**/api/v1/ws**", (ws) => {
      ws.send(JSON.stringify({ type: "hello", server_version: "example", hub_name: "Example hub", features: ["extensions", "extension_manager", "extension_secret_references"] }));
      ws.onMessage((m) => { if (String(m).includes("app_ping")) ws.send(JSON.stringify({ type: "pong" })); });
    });
    const page = await context.newPage();
    const errors = [];
    page.on("pageerror", (e) => errors.push(String(e)));

    // the card in the main conversation
    await page.goto(new URL("/", base).href);
    await page.locator("[data-assistant-actionbar]").waitFor({ timeout: 15_000 });
    // The card shows in the conversation once the interactions load; else it is behind the tray's entry.
    const variable = page.locator(`[data-card="${CARD.id}"] [data-handoff-variable]`).first();
    if (!(await variable.waitFor({ timeout: 10_000 }).then(() => true, () => false))) {
      await page.locator('[data-tray-entry="needs"], [data-tray-entry="pending"]').first().click();
    }
    await variable.waitFor({ timeout: 10_000 });
    await page.locator(`[data-card="${CARD.id}"]`).scrollIntoViewIfNeeded();
    await settle(page);
    await page.screenshot({ path: `${output}/${name}-card.png` });
    const card = await page.locator(`[data-card="${CARD.id}"]`).innerText();
    assert.ok(!card.includes("op://"), `${name}: no reference on the card`);
    const words = { fill: "login.example.com", app: "Example Sign In" }[cardKind] ?? "REGISTRY_TOKEN";
    assert.ok(card.includes(words), `${name}: the card's words`);
    if (cardKind === "script" || cardKind === "function") {
      assert.ok(await page.locator(`[data-card="${CARD.id}"] [data-handoff-launcher]`).count(), `${name}: the launcher line`);
    }
    if (cardKind !== "agent") {
      result.runs.push({ name, errors });
      assert.deepEqual(errors, [], `${name}: page errors`);
      await context.close();
      continue;
    }

    // a secret that holds a reference, and its dialog
    await page.goto(new URL(`/settings?tab=extensions&extension=${NOTES.id}`, base).href);
    await page.getByText("From Example Vault").first().waitFor({ timeout: 15_000 });
    await settle(page);
    await page.screenshot({ path: `${output}/${name}-secret.png`, fullPage: false });
    await page.getByText("From Example Vault").first().click();
    await page.locator('input[aria-label="API key"]').waitFor({ timeout: 10_000 });
    await settle(page);
    await page.screenshot({ path: `${output}/${name}-secret-dialog.png` });

    // the provider's page: who uses its references, its Always rules, the confirm before removing one
    await page.goto(new URL(`/settings?tab=extensions&extension=${VAULT.id}`, base).href);
    await page.locator("[data-handoff-rules]").waitFor({ timeout: 15_000 });
    await page.locator("[data-secret-users]").scrollIntoViewIfNeeded();
    await settle(page);
    await page.screenshot({ path: `${output}/${name}-provider.png` });
    await page.locator("[data-handoff-rules] button", { hasText: "Remove" }).click();
    await page.getByText("Remove this rule?").waitFor({ timeout: 10_000 });
    await settle(page);
    await page.screenshot({ path: `${output}/${name}-provider-remove.png` });

    const run = { name, errors };
    result.runs.push(run);
    console.log(JSON.stringify(run));
    assert.deepEqual(errors, [], `${name}: page errors`);
    await context.close();
  }
  result.status = "pass";
} catch (error) {
  result.status = result.status === "timeout" ? "timeout" : "fail";
  result.error = String(error);
} finally {
  clearTimeout(deadline);
  await writeFile(`${output}/results.json`, JSON.stringify(result, null, 2));
  await browser.close().catch(() => {});
  console.log(`${result.status.toUpperCase()} secret hand-off screenshots${result.error ? `: ${result.error.split("\n")[0]}` : ""}`);
  process.exit(result.status === "pass" ? 0 : 1);
}
