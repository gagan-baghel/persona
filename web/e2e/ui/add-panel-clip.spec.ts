import { expect, test } from "./fixtures/mock-hub";

// Enough skills to force the plus panel to its maximum height: without the
// clip-ancestor-aware room measurement, the panel top crosses the new-chat
// Starter's overflow-y-auto edge and the search box is hard-clipped.
const SKILLS = {
  catalog_version: 1,
  complete: true,
  skills: Array.from({ length: 16 }, (_, i) => ({
    id: `skill-${i}`,
    name: `persona-skill-${i}`,
    source: "built-in",
    description: `Skill description ${i}: long enough to force every row to its single-line truncation in the narrow add panel.`,
  })),
};

test.describe("new-chat add panel clipping", () => {
  for (const viewport of [{ width: 1280, height: 800 }, { width: 390, height: 844 }]) {
    test(`keeps the search box below every clipping ancestor at ${viewport.width}x${viewport.height}`, async ({ openApp }) => {
      const page = await openApp({
        path: "/persona/new",
        viewport,
        apiOverride: (apiPath) => (apiPath === "/assistant/skills" ? SKILLS : undefined),
      });
      await page.locator("[data-composer-plus]").click();
      const search = page.locator("[data-composer-panel-search]");
      await search.waitFor({ state: "visible" });
      await expect(search).toBeVisible();

      const measure = () => page.evaluate(() => {
        const input = document.querySelector("[data-composer-panel-search]") as HTMLInputElement;
        const root = document.querySelector("[data-composer-panel]") as HTMLElement;
        const panel = root.firstElementChild as HTMLElement;
        const inputTop = input.getBoundingClientRect().top;
        const panelTop = panel.getBoundingClientRect().top;
        let ceiling = -Infinity;
        let node: Element | null = input.parentElement;
        while (node && node !== document.documentElement) {
          const cs = getComputedStyle(node);
          if (cs.overflowX !== "visible" || cs.overflowY !== "visible" || cs.clipPath !== "none" || cs.contain.includes("paint")) {
            const edge = node.getBoundingClientRect().top + Number.parseFloat(cs.borderTopWidth || "0");
            ceiling = Math.max(ceiling, edge);
          }
          node = node.parentElement;
        }
        return { inputTop, panelTop, ceiling };
      });
      // fit() runs in a layout effect and again on resize/RO; wait for the invariant
      // rather than a fixed delay so a late catalog load or reflow cannot race it.
      await expect.poll(async () => {
        const m = await measure();
        return m.inputTop >= m.ceiling - 0.5 && m.panelTop >= m.ceiling - 0.5;
      }, { timeout: 5_000 }).toBe(true);
      const clipped = await measure();
      expect(clipped.inputTop).toBeGreaterThanOrEqual(clipped.ceiling - 0.5);
      expect(clipped.panelTop).toBeGreaterThanOrEqual(clipped.ceiling - 0.5);
    });
  }
});
