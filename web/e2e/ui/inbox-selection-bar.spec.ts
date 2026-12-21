import { AT, expect, test, type MockInboxItem } from "./fixtures/mock-hub";

// Needs-you rows from two sources, so the selection spans two groups.
const ITEMS: MockInboxItem[] = [
  ...["github-1", "github-2"].map((id, i) => ({
    id,
    source: "github",
    kind: "pr",
    account: "github",
    account_name: "GitHub",
    title: `Pull request follow-up ${i + 1}`,
    preview: "Merge conflict, waiting on the checks.",
    count: 1,
    updated_at: AT,
    tier: "action" as const,
    version: `v-${id}`,
  })),
  {
    id: "lark-1",
    source: "lark",
    kind: "dm",
    account: "feishu",
    account_name: "Lark",
    title: "Release checklist follow-up",
    preview: "Please confirm the UI polish PR before tonight.",
    count: 1,
    updated_at: AT,
    tier: "action",
    version: "v-lark-1",
  },
];

// The selection bar under the Inbox list. In a wide window the list is a 380 px column beside the item's pane, and the
// bar's labelled Merge, Link task and Add to to-dos pushed Mark as done past the column's edge: drawn over the item's
// pane, which took the click, so Mark as done looked ready and did nothing. The bar switches to icons by its own width.
test.describe("Inbox selection bar", () => {
  for (const viewport of [{ width: 1280, height: 800 }, { width: 390, height: 844 }]) {
    test(`keeps every action inside the bar and Mark as done files the picked rows (${viewport.width} px)`, async ({ openApp }) => {
      const filed: unknown[] = [];
      const page = await openApp({
        viewport,
        path: "/inbox",
        // the Tasks Inbox commands, which bring Link task to the bar beside Merge and Add to to-dos
        features: ["tasks_contracts_v1", "tasks_inbox_v1"],
        inboxItems: ITEMS,
        api: ({ path, method, body }) => {
          if (path !== "/inbox/bulk" || method !== "POST") return undefined;
          filed.push(body);
          const ids = new Set((body as { items: { id: string }[] }).items.map((it) => it.id));
          const changed = ITEMS.filter((it) => ids.has(it.id)).map((it) => ({ ...it, done_at: AT, done_by: "user" }));
          return { body: { changed, unchanged: [], skipped: [] } };
        },
      });

      await page.getByRole("button", { name: "Select", exact: true }).click();
      const bar = page.getByRole("toolbar", { name: "Selected items" });
      await expect(bar).toBeVisible();
      for (const it of ITEMS) await page.locator(`[data-item="${it.id}"]`).click();

      const markDone = bar.getByRole("button", { name: "Mark as done", exact: true });
      await expect(markDone).toBeEnabled();
      // Each action the bar shows lies inside it: one past its edge sits under the item's pane.
      const barBox = (await bar.boundingBox())!;
      // (all rows picked, Select all reads Deselect all)
      for (const name of ["Deselect all", "Merge", "Link task", "Add to to-dos", "Mark as done"]) {
        const button = bar.getByRole("button", { name, exact: true }).filter({ visible: true });
        await expect(button, name).toHaveCount(1);
        const box = (await button.boundingBox())!;
        expect(box.x, `${name} starts inside the bar`).toBeGreaterThanOrEqual(barBox.x);
        expect(box.x + box.width, `${name} ends inside the bar`).toBeLessThanOrEqual(barBox.x + barBox.width);
      }

      // A click another element would take fails here instead of landing on it.
      await markDone.click({ timeout: 5_000 });
      await expect(bar).toBeHidden();
      expect(filed).toHaveLength(1);
      const sent = filed[0] as { action: string; items: { id: string; version: string }[] };
      expect(sent.action).toBe("done");
      expect([...sent.items].sort((a, b) => a.id.localeCompare(b.id))).toEqual(
        ITEMS.map((it) => ({ id: it.id, version: it.version })).sort((a, b) => a.id.localeCompare(b.id)),
      );
    });
  }
});
