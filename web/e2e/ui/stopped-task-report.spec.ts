import { AT, expect, MAIN_ID, test } from "./fixtures/mock-hub";
import type { Todo } from "../../src/lib/todos";

const stoppedTask: Todo = {
  id: "stopped-task",
  title: "Review the release summary",
  origin: MAIN_ID,
  created_at: AT,
  updated_at: AT,
  agents: [],
  supervision: {
    supervisor: MAIN_ID,
    state: "user_check",
    reviews: [{ at: AT, verdict: "accepted", note: "The summary is ready for your review." }],
  },
  view: { phase: "ready", section: "just_finished", reason: "finished_unseen", rank: 0 },
};

for (const theme of ["light", "dark"] as const) {
  test(`a stopped task report exposes details and reversible completion (${theme})`, async ({ openApp }, testInfo) => {
    const page = await openApp({ theme, todos: [stoppedTask] });
    await page.locator('[data-tray-entry="verify"]').click();
    const tray = page.locator("[data-tray-verify]");
    await tray.locator("button[data-needs-row]").click();
    await tray.getByRole("button", { name: "Open", exact: true }).click();

    const panel = page.locator("aside[data-side-panel]");
    const done = panel.getByTestId("verification-complete");
    await expect(done).toBeVisible();
    await expect(done).toBeEnabled();

    await panel.getByRole("button", { name: "More", exact: true }).click();
    const details = page.getByRole("menuitem", { name: `To-do: ${stoppedTask.title}`, exact: true });
    await expect(details).toBeVisible();
    await page.keyboard.press("Escape");
    await page.screenshot({ path: testInfo.outputPath(`stopped-task-report-${theme}.png`), fullPage: true });

    await done.click();
    await expect(page.getByText("To-do completed", { exact: true })).toBeVisible();
    const undo = page.getByRole("button", { name: "Undo", exact: true });
    await expect(undo).toBeVisible();
    await undo.click();
    await expect(done).toBeVisible();

    await panel.getByRole("button", { name: "More", exact: true }).click();
    await page.getByRole("menuitem", { name: `To-do: ${stoppedTask.title}`, exact: true }).click();
    await expect(page).toHaveURL(`/todos?id=${stoppedTask.id}`);
  });
}
