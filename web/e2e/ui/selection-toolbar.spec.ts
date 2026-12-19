import { expectInsideViewport, expectNoHorizontalOverflow } from "./fixtures/assertions";
import { AT, expect, MACHINE, MAIN_ID, test, type OpenAppFn } from "./fixtures/mock-hub";

test.use({ isMobile: true, hasTouch: true });

async function openSelection(openApp: OpenAppFn, width: number) {
  const page = await openApp({ viewport: { width, height: 844 }, features: ["assistant_aside"] });
  await page.route("**/api/v1/model-config/purposes/translate", (route) => route.fulfill({
    json: { purpose: { id: "translate", effective: { provider: "demo" } } },
  }));
  await page.route(`**/api/v1/sessions/${MACHINE.id}/${MAIN_ID}/items**`, (route) => route.fulfill({
    json: {
      items: [
        { id: "u1", seq: 1, role: "user", kind: "text", text: "What should I plant?", ts: AT },
        { id: "t1", seq: 2, role: "assistant", kind: "thinking", text: "Choose herbs for morning sun.\nKeep the instructions simple.", ts: AT },
        { id: "a1", seq: 3, role: "assistant", kind: "text", text: "Try mint and parsley.", ts: AT },
      ],
      has_more: false,
    },
  }));
  await page.reload();
  // An expanded transcript detail supports native text selection on touch screens.
  await page.locator("[data-work-group] > button").first().tap();
  const thought = page.locator('[data-thinking="words"]');
  await thought.getByRole("button").tap();
  const bar = page.locator("[data-comment-bar]");
  const reply = thought.locator(".select-text");
  // The selection listener belongs to a lazy transcript component.
  await expect(async () => {
    await reply.evaluate((element) => {
      const selection = document.getSelection()!;
      const range = document.createRange();
      range.selectNodeContents(element);
      selection.removeAllRanges();
      selection.addRange(range);
    });
    await expect(bar).toBeVisible({ timeout: 1000 });
  }).toPass({ timeout: 10000 });
  return { page, bar };
}

for (const width of [390, 320]) {
  test(`keeps the note and selection actions in one row at ${width}px`, async ({ openApp }) => {
    const { page, bar } = await openSelection(openApp, width);
    const sideQuestion = bar.getByRole("button", { name: "Side question", exact: true });
    const attach = bar.getByRole("button", { name: "Add images to comment", exact: true });
    for (const label of ["Copy selection", "Share as image", "Translate selection", "Side question", "Save comment"]) {
      await expect(bar.getByRole("button", { name: label, exact: true })).toBeVisible();
    }
    await expect(bar.getByRole("button")).toHaveCount(width === 390 ? 6 : 5);
    await expectInsideViewport(bar);
    await expectNoHorizontalOverflow(page, "[data-comment-bar]");

    const note = bar.getByRole("textbox");
    const field = (await note.boundingBox())!;
    expect(field.width).toBeGreaterThanOrEqual(44);
    for (const action of await bar.getByRole("button").all()) {
      const box = (await action.boundingBox())!;
      expect(box.width).toBeGreaterThanOrEqual(44);
      expect(box.height).toBeGreaterThanOrEqual(44);
      expect(Math.abs(box.y + box.height / 2 - (field.y + field.height / 2))).toBeLessThanOrEqual(1);
    }

    if (width === 320) {
      await expect(attach).toBeHidden();
      await note.focus();
      await expect(attach).toBeVisible();
    } else {
      await expect(attach).toBeVisible();
      await sideQuestion.tap();
      await expect(bar).toHaveCount(0);
      await expect(page.getByRole("tab", { name: /New Side Question/ })).toBeVisible();
    }
  });
}
