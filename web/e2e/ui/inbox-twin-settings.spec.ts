import { join } from "node:path";
import { expectInsideViewport, expectNoHorizontalOverflow } from "./fixtures/assertions";
import { AT, expect, test } from "./fixtures/mock-hub";

const item = {
  id: "twin-example", source: "mail", kind: "mail", account: "example", account_name: "Example Mail",
  title: "Example inbox item", preview: "Can you prepare a reply?", count: 1, updated_at: AT, tier: "action" as const,
  version: "example-version", manager: "assistant", mutes: [{ tag: "sender", value: "me@example.com", name: "Example sender" }],
};
const providers = [{ id: "launcher.claude", name: "Example launcher", kind: "launcher", agent: "claude" }];
const binding = { provider: providers[0].id, model: "default" };
const fields = ["provider", "model", "effort", "permission_mode"];
const agents = {
  id: "agent.new", name: "Agents", group: "Agents", kind: "launcher", launch: "engine", revision: 1,
  override: binding, effective: binding, fields, provider_ids: [binding.provider],
};
const twin = {
  ...agents, id: "inbox.agent", name: "AI twin runs", launch: "headless",
  parent: agents.id, category_id: agents.id, override: {}, inherited_from: agents.name,
};

for (const width of [1280, 390]) {
  for (const theme of ["light", "dark"] as const) {
    test(`AI twin setting and all three links at ${width}px in ${theme}`, async ({ openApp, page }) => {
      test.setTimeout(60_000);
      let enabled = false;
      const writes: boolean[] = [];
      const largeText = process.env.PERSONA_INBOX_TWIN_LARGE_TEXT === "1";
      if (largeText) await page.addInitScript(() => localStorage.setItem("persona.text-size", "large"));
      await openApp({ path: "/inbox", theme, viewport: { width, height: 844 }, inboxItems: [item] });
      if (largeText) await expect(page.locator("html")).toHaveAttribute("data-text-size", "large");
      const dark = /(?:^|\s)dark(?:\s|$)/;
      if (theme === "dark") await expect(page.locator("html")).toHaveClass(dark);
      else await expect(page.locator("html")).not.toHaveClass(dark);
      await page.route("**/api/v1/settings/inbox-twin", (route) => {
        const request = route.request();
        expect(request.headers()["x-persona-manager"]).toBe("assistant");
        if (request.method() === "PUT") {
          const body = request.postDataJSON() as { enabled: boolean };
          expect(typeof body.enabled).toBe("boolean");
          enabled = body.enabled;
          writes.push(enabled);
        }
        return route.fulfill({ json: { enabled, writable: true, source: writes.length ? "database" : "config", restart_required: false } });
      });
      await page.route(`**/api/v1/inbox/${item.id}`, (route) => route.fulfill({ json: item }));
      await page.route("**/api/v1/inbox/policies", (route) => route.fulfill({ json: { policies: [] } }));
      await page.route("**/api/v1/machines/*/claude-dirs", (route) => route.fulfill({ json: { dirs: [], blocked: [], home: "/example" } }));
      await page.route("**/api/v1/weekly-review/settings", (route) => route.fulfill({
        json: { enabled: false, weekday: 1, time: "09:00", sources: {} },
      }));
      await page.route("**/api/v1/model-config", (route) => route.fulfill({ json: { purposes: [agents, twin], providers } }));
      await page.route("**/api/v1/model-config/purposes/inbox.agent", (route) => route.fulfill({ json: { purpose: twin, providers } }));
      await page.route("**/api/v1/model-config/purposes/agent.new", (route) => route.fulfill({ json: { purpose: agents, providers } }));
      await page.route("**/api/v1/model-config/providers/**/models**", (route) => route.fulfill({ json: { models: [{ id: "default", name: "Default" }] } }));

      const shots = process.env.PERSONA_INBOX_TWIN_SHOTS;
      const shot = async (view: string) => {
        if (shots) await page.screenshot({ path: join(shots, `${width}-${theme}-${view}.png`) });
      };
      const toggle = page.getByRole("switch", { name: "AI twin", exact: true });
      const row = page.locator('[data-settings-row="inbox-twin"]');
      const dialog = page.getByRole("dialog");
      const openSettings = async (view: string) => {
        const link = dialog.getByRole("link", { name: "Go to Settings to turn it on" });
        await expectInsideViewport(link);
        await expectNoHorizontalOverflow(page, '[role="dialog"]');
        await shot(view);
        await link.click();
        await expect(page).toHaveURL(/\/settings\?tab=persona&manager=assistant#inbox-twin$/);
        await expect(dialog).toBeHidden();
        await expect(toggle).toHaveAttribute("aria-checked", "false");
        await expectInsideViewport(row);
      };

      await page.locator(`[data-item="${item.id}"] a`).click();
      await page.getByRole("button", { name: "More", exact: true }).last().click();
      await page.getByRole("menuitem", { name: /Rule for this sender/ }).click();
      await expect(dialog.getByRole("radio", { name: "AI twin first" })).toBeEnabled();
      await expectInsideViewport(dialog.getByRole("radio", { name: "Collapsed" }));
      await openSettings("policy");
      await expect(page.getByText("Turning it off returns unfinished draft work", { exact: false })).toBeVisible();
      await expectNoHorizontalOverflow(page, '[data-settings-row="inbox-twin"]');
      await toggle.focus();
      await toggle.press("Space");
      await expect(toggle).toHaveAttribute("aria-checked", "true");
      await expect(toggle).toBeEnabled();
      await shot("switch");
      await toggle.click();
      await expect(toggle).toHaveAttribute("aria-checked", "false");
      await expect(toggle).toBeEnabled();
      expect(writes).toEqual([true, false]);

      if (width === 390) {
        await page.locator("[data-settings-v2] header").getByRole("button", { name: "Back" }).click();
      }
      await page.getByRole("textbox", { name: "Search settings" }).fill("draft replies");
      await page.getByRole("button", { name: /AI twin/ }).click();
      await expectInsideViewport(row);

      await page.goto("/settings?tab=models&purpose=inbox.agent");
      await expect(dialog.getByRole("combobox").first()).toBeEnabled();
      await openSettings("model");

      await page.goto("/settings?tab=models&view=uses");
      await page.locator('[data-safety-purpose="inbox.agent"] button').click();
      await expect(dialog.locator("[data-permission-mode-select]")).toBeEnabled();
      await openSettings("safety");
    });
  }
}
