import { mkdir } from "node:fs/promises";
import { join } from "node:path";
import type { Page } from "@playwright/test";
import { AT, expect, MACHINE, MAIN_ID, test } from "./fixtures/mock-hub";

const selected = "Water sparingly";
const noteText = "Check the soil first.";

async function shot(page: Page, name: string) {
  const dir = process.env.PERSONA_COMMENT_HIGHLIGHT_SHOTS;
  if (!dir) return;
  await mkdir(dir, { recursive: true });
  await page.screenshot({ path: join(dir, `${name}.png`), animations: "disabled", scale: "css" });
}

function markedText(page: Page, name: string) {
  return page.evaluate((key) => [...(CSS.highlights.get(key) ?? [])].map((range) => range.toString()), name);
}

for (const theme of ["light", "dark"] as const) {
  for (const width of [1280, 390]) {
    test(`keeps quote selection visible while dragging, writing and saving at ${width}px (${theme})`, async ({ openApp }) => {
      const page = await openApp({
        theme,
        viewport: { width, height: 844 },
        inboxItems: [],
        storage: {
          "persona.lightTheme": "warm",
          "persona.darkTheme": "dimmed",
          ...(width === 390 && { "persona.text-size": "large" }),
        },
        apiOverride: (path) => path === `/sessions/${MACHINE.id}/${MAIN_ID}/items` ? {
          items: [
            { id: "u1", seq: 1, role: "user", kind: "text", text: "How should I care for seedlings?", ts: AT },
            { id: "a1", seq: 2, role: "assistant", kind: "text", text: "Start with this simple tip:\n\n> Water sparingly while the seedlings take root.\n\nCheck the soil again tomorrow.", ts: AT },
          ],
          has_more: false,
        } : undefined,
      });
      await expect(page.locator("html")).toHaveAttribute(`data-${theme}-theme`, theme === "light" ? "warm" : "dimmed");
      if (width === 390) await expect(page.locator("html")).toHaveAttribute("data-text-size", "large");
      const quote = page.locator(".prose-j blockquote p").filter({ hasText: selected });
      await expect(quote).toBeVisible();
      await quote.scrollIntoViewIfNeeded();
      // The shipped faces register after the first paint (ui/font-startup.ts) and widen the words when Inter replaces
      // the fallback; measure only after that, or the drag can end a letter short.
      await page.waitForFunction(() => [...document.fonts].some((face) => face.family.replace(/["']/g, "") === "Inter" && face.status === "loaded"));
      await page.evaluate(async () => { await document.fonts.ready; });
      const { left, right, y } = await quote.evaluate((paragraph, length) => {
        const text = paragraph.firstChild!;
        const range = document.createRange();
        range.setStart(text, 0);
        range.setEnd(text, length);
        const rect = range.getBoundingClientRect();
        return { left: rect.left, right: rect.right, y: rect.top + rect.height / 2 };
      }, selected.length);

      await page.mouse.move(left + 0.5, y);
      await page.mouse.down();
      await page.mouse.move(right - 0.5, y, { steps: 12 });
      await expect.poll(() => page.evaluate(() => window.getSelection()?.toString())).toBe(selected);
      await shot(page, `${theme}-${width}-selecting`);
      await page.mouse.up();

      const bar = page.locator("[data-comment-bar]");
      const field = bar.getByRole("textbox");
      // The bar opens with the selection still on the words: the draft is lit like that selection, never by the flash.
      await expect.poll(() => markedText(page, "persona-comment-draft")).toEqual([selected]);
      expect(await markedText(page, "persona-comment-flash")).toEqual([]);
      await field.click();
      await page.keyboard.type(noteText);
      await expect(field).toBeFocused();
      await expect(field).toHaveValue(noteText);
      expect.soft(await markedText(page, "persona-comment-draft")).toEqual([selected]);
      expect.soft(await markedText(page, "persona-comment-flash")).toEqual([]);
      await shot(page, `${theme}-${width}-writing`);

      await bar.getByRole("button", { name: "Save comment", exact: true }).click();
      await expect(bar).toHaveCount(0);
      await expect(page.locator('[data-comment-pin="1"]')).toBeVisible();
      await expect.poll(() => markedText(page, "persona-comment")).toEqual([selected]);
      expect(await markedText(page, "persona-comment-flash")).toEqual([]);
      expect(await markedText(page, "persona-comment-draft")).toEqual([]);
      await shot(page, `${theme}-${width}-saved`);
    });
  }
}
