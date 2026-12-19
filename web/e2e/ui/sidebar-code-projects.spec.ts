import { expect, test, type Page } from "@playwright/test";

// Real built-app journey for #22416. The synthetic hub uses only public placeholder machines and repository paths.
const AT = "2026-12-04T08:00:00Z";
const MACHINE = { id: "demo", name: "Demo computer", online: true, os: "darwin", host: "herdr" };
const MAIN = {
  machine_id: "demo", session_id: "main-chat", title: "Main chat", cwd: "", status: "idle", state: "idle",
  assistant: true, updated_at: AT,
};
const LINKED = {
  machine_id: "demo", session_id: "conversation-app", title: "Fix app checkout", cwd: "", status: "idle", state: "idle",
  assistant: true, updated_at: AT,
};
const OTHER = {
  machine_id: "demo", session_id: "conversation-trip", title: "Plan a trip", cwd: "", status: "idle", state: "unread",
  assistant: true, updated_at: "2026-12-03T08:00:00Z",
};
const AGENT = {
  machine_id: "demo", session_id: "agent-app", title: "App Agent", cwd: "/home/demo/code/app", status: "working",
  state: "working", updated_at: AT, capabilities: { send: true, interrupt: true, approve: true },
};
const TODO = {
  id: "task-app", title: "Fix app", origin: LINKED.session_id, created_at: AT, updated_at: AT,
  agents: [{ machine_id: "demo", session_id: AGENT.session_id, linked_at: AT }],
};

async function installHub(page: Page, options: { oldHub?: boolean; paged?: boolean } = {}) {
  const conversations = [MAIN, LINKED, OTHER];
  let agentTitle = AGENT.title;
  const socketRef: { current?: { send: (value: string) => void } } = {};
  await page.route("**/api/v1/**", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname.replace(/^.*\/api\/v1/, "");
    const json = (body: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
    if (request.method() !== "GET") return json({});
    if (path === "/assistant") return json({ machine_id: "demo", main: MAIN.session_id, leaders: [], conversations });
    if (path === "/assistant/leaders") return json({ leaders: [] });
    if (path === "/machines") return json({ machines: [MACHINE] });
    if (path === "/sessions") {
      if (url.searchParams.has("counts")) return json({ total: 1, revision: "r1", state: { working: 1 }, machine: { demo: 1 }, group: {}, project: {} });
      if (url.searchParams.has("since")) return json({ sessions: [], remove: [], has_more: false, revision: "r1", total: 1 });
      if (url.searchParams.get("agents_only") === "1") return json({ sessions: [{ ...AGENT, title: agentTitle }], remove: [], has_more: false, revision: "r1", total: 1 });
      return json({ sessions: [{ ...AGENT, title: agentTitle }, ...conversations], remove: [], has_more: false, revision: "r1", total: 4 });
    }
    if (path === "/pins") return json({ sessions: [], spaces: [] });
    if (path === "/todos") return options.oldHub ? json({ error: "not found" }, 404) : json({ todos: [TODO] });
    if (path === "/interactions") return json({ interactions: [] });
    if (path === "/mutes") return json({ spaces: [], sessions: [], allowed: [] });
    if (path === "/workspaces") return json({ workspaces: [] });
    if (path === "/agents/display-settings") return json({ show_botmux: false, configured: true, show_filter: false });
    if (path.startsWith("/sessions/demo/") && path.endsWith("/items")) return json({ items: [], has_more: false });
    if (path.startsWith("/sessions/demo/")) {
      const id = path.split("/")[3];
      const session = id === AGENT.session_id ? { ...AGENT, title: agentTitle } : conversations.find((c) => c.session_id === id) ?? MAIN;
      return json({ session });
    }
    if (path.endsWith("/feed")) return json({ items: [], plans: {}, task_cards: [] });
    if (path === "/managers" || path === "/extensions" || path === "/extensions/ui") return json({ managers: [], extensions: [], slots: [] });
    return json({});
  });
  await page.routeWebSocket("**/api/v1/ws**", (socket) => {
    socketRef.current = socket;
    socket.send(JSON.stringify({
      type: "hello", server_version: "synthetic", hub_name: "Synthetic hub",
      features: options.paged ? ["sessions_list", "sessions_lookup", "sessions_agents_only", "sessions_todo"] : [],
    }));
    socket.onMessage((message) => { if (String(message).includes("app_ping")) socket.send(JSON.stringify({ type: "pong" })); });
  });
  return {
    pushAgentTitle(title: string) {
      agentTitle = title;
      socketRef.current?.send(JSON.stringify({ type: "sessions_delta", machine_id: "demo", upsert: [{ ...AGENT, title }], remove: [] }));
    },
  };
}

async function enableLens(page: Page) {
  await page.addInitScript(() => {
    localStorage.setItem("persona.token", "mock");
    localStorage.setItem("persona.language", "en");
    localStorage.setItem("persona.labs.code_projects", "1");
    localStorage.setItem("persona.agentGrouping", "machine");
  });
}

async function openGrouping(page: Page) {
  const menu = page.locator('[data-sidebar-agents] [data-testid="agents-list-menu"]').first();
  await menu.waitFor({ state: "visible" });
  await menu.click();
}

async function openCodeProjects(page: Page) {
  await openGrouping(page);
  await page.getByRole("menuitemradio", { name: "Code projects", exact: true }).click();
  await expect(page.locator("[data-code-project-other]")).toBeVisible();
}

test("switches both ways with stable conversation URL, actions and live rows", async ({ page }) => {
  await enableLens(page);
  const hub = await installHub(page);
  await page.goto("/persona/conversation-app");
  await expect(page.locator("[data-app-shell] > main header").first()).toBeVisible();

  await openCodeProjects(page);
  await expect(page.locator("[data-code-project-chats] a[href='/persona/conversation-app']")).toHaveCount(1);
  await expect(page.locator("[data-code-project-other] a[href='/persona/conversation-trip']")).toHaveCount(1);
  await expect(page.locator("a[href='/persona/conversation-app'][aria-current='page']")).toBeVisible();
  expect(new URL(page.url()).pathname).toBe("/persona/conversation-app");

  const conversation = page.locator("[data-code-project-chats] a[href='/persona/conversation-app']");
  await conversation.click({ button: "right" });
  await expect(page.getByRole("menu")).toContainText("Rename");
  await page.keyboard.press("Escape");

  hub.pushAgentTitle("App Agent renamed live");
  await expect(page.locator("[data-sidebar-root]")).toContainText("App Agent renamed live");

  await openGrouping(page);
  await page.getByRole("menuitemradio", { name: "By machine", exact: true }).click();
  await expect(page.locator("[data-code-project-other]")).toHaveCount(0);
  await expect(page.locator("a[href='/persona/conversation-app']")).toBeVisible();
  await expect(page.locator("a[href='/persona/conversation-app'][aria-current='page']")).toBeVisible();
  expect(new URL(page.url()).pathname).toBe("/persona/conversation-app");
  expect(await page.evaluate(() => localStorage.getItem("persona.agentGrouping"))).toBe("machine");
});

test("old hub without task metadata keeps every ungrouped conversation in Other", async ({ page }) => {
  await enableLens(page);
  await installHub(page, { oldHub: true });
  await page.goto("/");
  await expect(page.locator("[data-app-shell] > main header").first()).toBeVisible();
  await openCodeProjects(page);
  await expect(page.locator("[data-code-project-chats]")).toHaveCount(0);
  await expect(page.locator("[data-code-project-other] a[href='/persona/conversation-app']")).toHaveCount(1);
  await expect(page.locator("[data-code-project-other] a[href='/persona/conversation-trip']")).toHaveCount(1);
});

for (const theme of ["light", "dark"] as const) {
  test(`captures the inspected ${theme} desktop lens`, async ({ page }, testInfo) => {
    await enableLens(page);
    await installHub(page);
    await page.emulateMedia({ colorScheme: theme, reducedMotion: "reduce" });
    await page.goto("/persona/conversation-app");
    await expect(page.locator("[data-app-shell] > main header").first()).toBeVisible();
    await openCodeProjects(page);
    // Capture the settled repository placement, not the provisional Other-only loading state.
    await expect(page.locator("[data-code-project-chats] a[href='/persona/conversation-app']")).toBeVisible();
    await expect(page.locator("[data-sidebar-agents]")).not.toContainText("Loading...");
    await page.screenshot({ path: testInfo.outputPath(`code-projects-${theme}-desktop.png`), fullPage: false });
    await page.evaluate(() => localStorage.setItem("persona.text-size", "large"));
    await page.reload();
    await expect(page.locator("html")).toHaveAttribute("data-text-size", "large");
    await expect(page.locator("[data-code-project-chats] a[href='/persona/conversation-app']")).toBeVisible();
    await page.screenshot({ path: testInfo.outputPath(`code-projects-${theme}-large-text.png`), fullPage: false });
  });
}

test("shows the reversible Labs switch in light and dark", async ({ page }, testInfo) => {
  await enableLens(page);
  await installHub(page);
  await page.goto("/settings?tab=labs");
  const card = page.locator('[data-configuration="code-projects"]');
  await expect(card).toBeVisible();
  await expect(card.getByRole("switch")).toBeChecked();
  await card.scrollIntoViewIfNeeded();
  for (const theme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme: theme, reducedMotion: "reduce" });
    await card.screenshot({ path: testInfo.outputPath(`code-projects-labs-${theme}.png`) });
  }
});

test("keeps the narrow drawer usable and captures it for inspection", async ({ page }, testInfo) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await enableLens(page);
  await installHub(page);
  await page.goto("/persona/conversation-app");
  await expect(page.locator("[data-app-shell] > main header").first()).toBeVisible();
  const sidebarToggle = page.locator("main header button[aria-label='Sidebar']").first();
  await sidebarToggle.click();
  const drawer = page.locator('[data-sidebar-column][role="dialog"][aria-modal="true"]');
  await expect(drawer).toBeVisible();
  // Narrow widths use the same grouping control in the drawer.
  await openCodeProjects(page);
  await expect(drawer.locator("[data-code-project-other]")).toBeVisible();
  await page.screenshot({ path: testInfo.outputPath("code-projects-light-narrow.png"), fullPage: false });
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
  expect(overflow).toBe(false);
});
