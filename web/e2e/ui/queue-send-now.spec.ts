import { test, expect, MACHINE, MAIN_SESSION } from "./fixtures/mock-hub";

test.use({ hasTouch: true, isMobile: true, viewport: { width: 375, height: 812 } });

for (const theme of ["light", "dark"] as const) for (const size of ["standard", "large"]) {
  test(`Assistant queue on a phone before and after projection (${theme}, ${size})`, async ({ page, openApp }, testInfo) => {
    const session = { ...MAIN_SESSION, state: "working", status: "working" };
    const path = `/sessions/${MACHINE.id}/${session.session_id}`;
    let push!: (message: Record<string, unknown>) => void;
    let posts = 0;
    let sendNow = 0;
    await openApp({
      theme, storage: { "persona.text-size": size }, features: ["sessions_delta", "client_msg_id"],
      onSocketMessage: (_, send) => { push = send; },
      apiOverride: (url) => {
        if (url === path + "/items") return { items: [], has_more: false };
        if (url === "/sessions") return { sessions: [session] };
        if (url === path) return { session };
        if (url === "/assistant") return { machine_id: MACHINE.id, main: session.session_id, conversations: [session], tasks: [], memory: [] };
        if (url === path + "/queue/send-now") {
          sendNow++;
          return { ok: true };
        }
      },
    });
    const receipt = Promise.withResolvers<void>();
    await page.route("**" + path + "/messages", async (route) => {
      posts++;
      await receipt.promise;
      await route.fulfill({ json: { ok: true, queued: true } });
    });
    const main = page.locator("main");
    const collapsed = main.locator("[data-composer-collapsed-bar]");
    const editor = main.locator("textarea").first();
    await expect(editor.or(collapsed).first()).toBeVisible();
    if (await collapsed.isVisible()) await collapsed.click();
    const text = "Check the plan";
    await editor.fill(text);
    await main.getByTestId("composer-send").tap();
    const panel = main.locator("[data-queue-panel]");
    const row = panel.locator("[data-queue-row]");
    const action = row.locator("[data-send-now]");
    const shot = (step: string) => panel.screenshot({ animations: "disabled", path: testInfo.outputPath(`${theme}-${size}-${step}.png`) });
    try {
      await expect(row).toContainText(text);
      await expect(panel.locator("[data-queue-header]")).toContainText("Sending");
      await expect(action).toHaveCount(0);
      await shot("sending");
    } finally {
      receipt.resolve();
    }
    await expect(action).toHaveText("Send now");
    await expect(action).toBeEnabled();
    await expect(action).toBeInViewport({ ratio: 1 });
    await expect(row.getByRole("status")).toHaveCount(0);
    await shot("accepted");

    const project = (rev: number, enabled: boolean) => push({
      type: "sessions_delta", machine_id: MACHINE.id, remove: [],
      upsert: [{ ...session, rev, queued: [text], capabilities: { ...session.capabilities, queue_send_now: enabled } }],
    });
    project(2, false);
    await expect(panel).toContainText("Send now isn’t available in this chat.");
    await expect(action).toHaveCount(0);
    await expect(row).toHaveCount(1);
    await shot("unavailable");
    project(3, true);
    await expect(action).toBeEnabled();
    await expect(row).toHaveCount(1);
    expect(await row.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    await shot("projected");
    await action.tap();
    await expect.poll(() => sendNow).toBe(1);
    expect(posts).toBe(1);
  });
}
