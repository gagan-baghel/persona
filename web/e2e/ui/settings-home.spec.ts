import { expect, test } from "./fixtures/mock-hub";

for (const theme of ["light", "dark"] as const) {
  for (const width of [1280, 390]) {
    test(`single Settings home with older Hub profiles at ${width}px in ${theme} mode`, async ({ openApp, page }, testInfo) => {
      const requests: { path: string; manager: string | null }[] = [];
      const faults: string[] = [];
      const writes: Record<string, unknown>[] = [];
      const shot = (name: string) => page.screenshot({ path: testInfo.outputPath(`${name}-${width}-${theme}.png`) });
      const oldProfile = {
        manager: "assistant",
        machine_id: "demo",
        settings_v2: theme === "light" ? false : undefined,
        tasks_kernel: false,
        labs_seen: ["settings_v2", "tasks_kernel", "terminal", "terminal-local-output"],
      };
      page.on("requestfailed", (req) => {
        const error = req.failure()?.errorText;
        if (new URL(req.url()).hostname === "127.0.0.1" && error !== "net::ERR_ABORTED") {
          faults.push(`${new URL(req.url()).pathname}: ${error}`);
        }
      });
      page.on("response", (response) => {
        if (response.status() >= 400) faults.push(`${new URL(response.url()).pathname}: ${response.status()}`);
      });

      const bookmark = "/settings?tab=hub#about-persona";
      await openApp({
        path: bookmark,
        theme,
        viewport: { width, height: 880 },
        storage: {
          "persona.uiPreset": "compact",
          ...(width === 390 ? { "persona.text-size": "large" } : {}),
        },
        apiOverride: (path, request) => {
          requests.push({ path, manager: request.headers()["x-persona-manager"] ?? null });
          if (path === "/assistant") {
            if (request.method() === "PUT") writes.push(request.postDataJSON());
            return oldProfile;
          }
          return undefined;
        },
      });
      const home = page.locator("[data-settings-v2]");
      const about = home.locator('[data-settings-group="about-persona"]');
      const source = about.getByRole("link", { name: "github.com/nwverse/persona" });
      const html = page.locator("html");
      await expect(about).toHaveCount(1);
      await expect(source).toBeInViewport();
      await expect(source).toHaveAttribute("href", "https://github.com/nwverse/persona");
      await expect(page).toHaveURL((url) => url.pathname + url.search + url.hash === bookmark);
      await expect(html).toHaveAttribute("data-ui-preset", "compact");
      expect(await html.evaluate((element) => element.classList.contains("dark"))).toBe(theme === "dark");
      await shot("about");

      await page.goto("/settings?tab=labs");
      const labs = home.locator('[data-settings-v2-page="labs"]');
      await expect(labs.locator('[data-configuration="terminal"]')).toBeVisible();
      await expect(labs.locator('[data-configuration-field="settings_v2"]')).toHaveCount(0);
      await expect(labs.getByRole("button", { name: "Return to classic Settings" })).toHaveCount(0);
      expect(writes.every((body) => !Object.hasOwn(body, "settings_v2"))).toBe(true);
      await shot("labs");

      requests.length = 0;
      const conflict = "/settings?tab=integrations&manager=home&manager=work&integration=ext:example&safe_ui=1#account";
      await page.goto(conflict);
      await expect(home.locator("[data-integrations-unavailable]")).toBeVisible();
      await expect(page).toHaveURL((url) => url.pathname + url.search + url.hash === conflict);
      await expect(home.locator('[data-settings-v2-page="integrations"], [data-settings-scope-bar]')).toHaveCount(0);
      expect(requests.filter(({ path, manager }) =>
        manager === "home" || manager === "work" || path.startsWith("/assistant/integrations"),
      )).toEqual([]);
      await shot("scope-conflict");

      await page.goto("/settings?tab=general&safe_ui=1#theme");
      await expect(home.locator('[data-settings-row="theme"]')).toBeVisible();
      await expect(home.locator("[data-safe-ui-banner]")).toBeVisible();
      await expect(html).not.toHaveAttribute("data-ui-preset");
      expect(await page.evaluate(() => localStorage.getItem("persona.uiPreset"))).toBe("compact");
      await shot("safe-ui");
      if (width === 390) {
        await home.locator("header").getByRole("button", { name: "Back" }).click();
        await home.locator("[data-settings-v2-mobile-list]").getByRole("button", { name: /^Labs/ }).click();
      } else {
        await home.locator('[data-settings-v2-tab="labs"]').click();
      }
      await expect(page).toHaveURL((url) => url.searchParams.get("safe_ui") === "1" && url.searchParams.get("tab") === "labs");
      await home.locator("[data-safe-ui-banner]").getByRole("button", { name: "Exit Safe UI" }).click();
      await expect(page).toHaveURL((url) => !url.searchParams.has("safe_ui") && url.searchParams.get("tab") === "labs");
      await expect(html).toHaveAttribute("data-ui-preset", "compact");
      expect(faults).toEqual([]);
    });
  }
}

test("a cold Settings bookmark renders during a pending assistant profile read", async ({ openApp, page }) => {
  await openApp();
  let finishRead!: () => void;
  const pending = new Promise<void>((resolve) => { finishRead = resolve; });
  await page.route("**/api/v1/assistant", async (route) => {
    await pending;
    await route.fallback();
  });
  try {
    await page.goto("/settings?tab=translate#translate-auto");
    await expect(page.locator('[data-settings-v2] [data-settings-row="translate-auto"]')).toBeVisible();
    await expect(page).toHaveURL(/\/settings\?tab=translate#translate-auto$/);
  } finally {
    finishRead();
  }
});
