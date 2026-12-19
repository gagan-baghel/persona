import { expect, test } from "./fixtures/mock-hub";

for (const [width, theme] of [[1280, "light"], [390, "dark"]] as const) {
  test(`shared font saves leave the preview in place at ${width}px`, async ({ openApp }) => {
    const fonts = { sans: { preset: "default" }, mono: { preset: "default" } };
    const page = await openApp({
      path: "/settings?tab=appearance", theme, viewport: { width, height: 900 },
      apiOverride: (path) => path === "/settings/web-fonts" ? fonts : undefined,
    });
    const row = page.locator('[data-settings-row="font"]');
    const preview = row.locator("[data-font-preview]");
    await expect(preview).toBeVisible();
    // Measure relative to the font section so scrolling the selector into view cannot affect the result.
    const offset = () => row.evaluate((el) =>
      el.querySelector("[data-font-preview]")!.getBoundingClientRect().top - el.getBoundingClientRect().top);
    for (const [label, preset] of [["Interface font", "system"], ["Code font", "jetbrains"]]) {
      const select = row.getByRole("combobox", { name: label });
      const before = await offset();
      let finish!: () => void;
      const pending = new Promise<void>((resolve) => { finish = resolve; });
      await page.route("**/api/v1/settings/web-fonts", async (route) => {
        if (route.request().method() !== "PUT") return route.fallback();
        await pending;
        await route.fulfill({ json: Object.assign(fonts, route.request().postDataJSON()) });
      }, { times: 1 });
      try {
        await select.selectOption(preset);
        await expect(row.getByText("Saving font…")).toBeVisible();
        await expect(select).toBeDisabled();
        expect(await offset()).toBeCloseTo(before, 0);
      } finally {
        finish();
      }
      await expect(select).toBeEnabled();
      await expect(select).toHaveValue(preset);
      await expect(row.getByText("Saving font…")).toBeHidden();
      expect(await offset()).toBeCloseTo(before, 0);
    }
  });
}

test("a failed shared font save keeps the choice available for retry", async ({ openApp }) => {
  const page = await openApp({ path: "/settings?tab=appearance" });
  const row = page.locator('[data-settings-row="font"]');
  const select = row.getByRole("combobox", { name: "Code font" });
  const writes: unknown[] = [];
  await page.route("**/api/v1/settings/web-fonts", (route) => {
    if (route.request().method() !== "PUT") return route.fallback();
    const change = route.request().postDataJSON();
    writes.push(change);
    if (writes.length === 1) {
      test.info().annotations.push({ type: "expected-http-502", description: route.request().url() });
      return route.fulfill({ status: 502, json: { error: "Save failed" } });
    }
    return route.fulfill({ json: { sans: { preset: "default" }, ...change } });
  });
  await select.selectOption("jetbrains");
  const retry = row.getByRole("button", { name: "Retry" });
  await expect(retry).toBeVisible();
  await expect(select).toHaveValue("jetbrains");
  await retry.click();
  await expect(retry).toBeHidden();
  await expect(select).toBeEnabled();
  await expect(select).toHaveValue("jetbrains");
  expect(writes).toEqual(Array(2).fill({ mono: { preset: "jetbrains" } }));
});
