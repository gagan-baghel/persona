import { test, expect } from "./fixtures/mock-hub";

// The box over the composer (ChatView's data-chat-dock-above) scrolls only when what it holds is taller than the dock
// lets it be. The tray entries' row reaches 6 px out of its own box for the capsules' touch area (Tasks.tsx); the box
// keeps as much at its bottom, so the row alone never gives it a scrollbar beside the entries (#31584).
for (const viewport of [{ width: 1440, height: 900 }, { width: 390, height: 844 }]) {
  test(`the tray entries alone do not make the box over the composer scroll (${viewport.width} x ${viewport.height})`, async ({ openApp }) => {
    const page = await openApp({ viewport });
    const box = page.locator("[data-chat-dock-above]");
    await expect(box.locator("[data-tray-entry]").first()).toBeVisible();
    // nothing else over the composer: the entries' bar is the box's one drawn child, so its row is the last thing in it
    const drawn = await box.evaluate((el) =>
      [...el.children].filter((child) => child.getBoundingClientRect().height > 0).map((child) => child.hasAttribute("data-assistant-actionbar")));
    expect(drawn).toEqual([true]);
    const size = await box.evaluate((el) => ({ scrollHeight: el.scrollHeight, clientHeight: el.clientHeight }));
    expect(size.scrollHeight).toBe(size.clientHeight);
  });
}
