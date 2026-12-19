import { expect, test } from "./fixtures/mock-hub";

// The Automation page keeps the former Assistant bookmarks and exposes each result at a shareable address.
const ASSISTANT = {
  manager: "assistant",
  machine_id: "demo",
  main: "main-chat",
  notes: "",
  main_supervises_own_tasks: false,
  auto_supervision_mode: "all",
  auto_supervision_messages: true,
  supervision_triage: false,
  delivery_gate: "merged",
  orchestration_policy: "guided",
  claude_interactive: false,
  // keeping idle chats ready is opt-in since #20877: off is the default
  cache_keepalive: false,
  cache_keepalive_minutes: 55,
  cache_keepalive_max: 24,
  work_guide: true,
};

test("settings search and the legacy bookmark open the Delivery gate row", async ({ openApp }) => {
  const page = await openApp({
    path: "/settings?tab=appearance",
    apiOverride: (path) => path === "/assistant" ? ASSISTANT : undefined,
  });
  const search = page.getByRole("textbox", { name: "Search settings" });
  const row = page.locator('[data-settings-row="delivery-gate"]');

  await search.fill("When a code task can close");
  await page.getByRole("button", { name: /When a code task can close/ }).click();
  await expect(page).toHaveURL(/\/settings\?tab=automation#delivery-gate$/);
  await expect(row).toContainText("When a code task can close");
  await expect(row).toBeInViewport();
  await expect.poll(() => row.evaluate((el) => el.style.boxShadow)).toContain("var(--accent)");
  await expect.poll(() => row.evaluate((el) => el.style.boxShadow)).toBe("");

  await page.goto("/settings?tab=persona#delivery-gate");
  await expect(row).toBeInViewport();
});

test("legacy non-default automation values can be restored from a single grouped card", async ({ openApp, page }, testInfo) => {
  test.setTimeout(60_000);
  let state = { ...ASSISTANT };
  const writes: Record<string, unknown>[] = [];

  const variants = [
    { name: "desktop-light", theme: "light", viewport: { width: 1440, height: 900 } },
    { name: "desktop-dark", theme: "dark", viewport: { width: 1440, height: 900 } },
    { name: "mobile-light", theme: "light", viewport: { width: 390, height: 844 } },
    { name: "mobile-dark", theme: "dark", viewport: { width: 390, height: 844 } },
  ] as const;

  for (const variant of variants) {
    state = { ...ASSISTANT };
    writes.length = 0;
    await openApp({ path: "/settings?tab=appearance", theme: variant.theme, viewport: { ...variant.viewport } });
    await page.route("**/api/v1/assistant", (route) => {
      if (route.request().method() === "PUT") {
        const body = route.request().postDataJSON() as Record<string, unknown>;
        if ("cache_keepalive" in body || "work_guide" in body) writes.push(body);
        state = { ...state, ...body } as typeof state;
      }
      return route.fulfill({ json: state });
    });
    await page.goto("/settings?tab=persona#advanced-automation");

    const row = page.locator('[data-settings-row="delivery-gate"]');
    const cacheButton = page.getByRole("button", { name: "Restore default: Keep idle chats ready" });
    const workButton = page.getByRole("button", { name: "Restore default: On-demand work skill and MCP tools" });

    await expect(row).toBeVisible();
    await expect(cacheButton).toHaveCount(0);
    await expect(workButton).toHaveCount(0);

    state = {
      ...state,
      cache_keepalive: true,
      cache_keepalive_minutes: 30,
      cache_keepalive_max: 12,
      work_guide: false,
    };
    await page.reload();
    await expect(row).toBeVisible();
    await expect(cacheButton).toBeVisible();
    await expect(workButton).toBeVisible();
    const cardClass = await row.evaluate((el) => el.parentElement?.className ?? "");
    expect(cardClass).toContain("divide-y divide-line");
    expect(cardClass).toContain("bg-surface");
    await cacheButton.scrollIntoViewIfNeeded();
    await page.screenshot({ path: testInfo.outputPath("settings-advanced", `${variant.name}.png`) });

    await cacheButton.click();
    await expect(cacheButton).toHaveCount(0);
    await expect(workButton).toBeVisible();
    await workButton.click();
    await expect(workButton).toHaveCount(0);
    expect(writes).toEqual([
      { cache_keepalive: false, cache_keepalive_minutes: 55, cache_keepalive_max: 24 },
      { work_guide: true, expected_work_guide: false },
    ]);
  }
});
