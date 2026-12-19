import { test, expect, MACHINE, MAIN_SESSION, AGENT_SESSION, AT } from "./fixtures/mock-hub";

for (const theme of ["light", "dark"] as const) for (const size of ["standard", "large"] as const) {
  test(`native Codex queued receipt survives reload and becomes delivered (${theme}, ${size})`, async ({ page, openApp }, testInfo) => {
    await openApp({ theme });
    await page.addInitScript((textSize) => localStorage.setItem("persona.text-size", textSize), size);
    const text = "Review the follow-up after this turn";
    let queued = false;
    let delivered = false;
    let clientId = "";
    let posts = 0;
    const session = () => ({ ...AGENT_SESSION, agent: "codex", source_kind: "codex_app_server", queued: queued ? [text] : [],
      capabilities: { send: true, queue_edit: false, queue_send_now: false } });
    await page.route("**/api/v1/sessions**", async (route) => {
      const path = new URL(route.request().url()).pathname;
      if (path.endsWith("/messages") && route.request().method() === "POST") {
        clientId = route.request().postDataJSON().client_msg_id;
        posts++;
        queued = true;
        return route.fulfill({ json: { ok: true, queued: true } });
      }
      if (path.endsWith("/items")) return route.fulfill({ json: { items: delivered ? [
        { id: "consumed-input", seq: 1, role: "user", kind: "text", text, client_msg_id: clientId, ts: AT },
      ] : [], has_more: false } });
      if (path.endsWith(`/sessions/${MACHINE.id}/${AGENT_SESSION.session_id}`)) return route.fulfill({ json: { session: session() } });
      if (path.endsWith("/sessions")) return route.fulfill({ json: { sessions: [MAIN_SESSION, session()] } });
      return route.fallback();
    });
    await page.goto(`/s/${MACHINE.id}/${AGENT_SESSION.session_id}`);
    const composer = page.locator("main textarea").last();
    await composer.fill(text);
    await composer.press("Enter");
    const queue = page.locator("main [data-queue-row]");
    await expect(queue).toHaveCount(1);
    await expect(queue).toContainText(text);
    await expect(page.locator("main [data-user-bubble]")).toHaveCount(0);
    await page.screenshot({ path: testInfo.outputPath(`codex-queued-${theme}.png`) });
    await page.reload();
    await expect(queue).toHaveCount(1);
    await expect(queue).toContainText(text);
    await expect(queue.locator("[data-queue-edit], [data-queue-delete]")).toHaveCount(0);
    queued = false;
    delivered = true;
    await page.reload();
    await expect(queue).toHaveCount(0);
    await expect(page.locator("main [data-user-bubble]")).toContainText(text);
    expect(posts).toBe(1);
    await page.screenshot({ path: testInfo.outputPath(`codex-delivered-${theme}.png`) });
  });
}
