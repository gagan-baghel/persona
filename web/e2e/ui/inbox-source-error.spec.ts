import { join } from "node:path";
import { expectInsideViewport, expectNoHorizontalOverflow } from "./fixtures/assertions";
import { AT, expect, test } from "./fixtures/mock-hub";

const item = {
  id: "source-error-reply", source: "larkcli", kind: "dm", account: "example", account_name: "Lark",
  title: "Reply transport check", preview: "Please review this synthetic reply.", count: 1, updated_at: AT,
  connector: { thread: "synthetic-reply-thread", can_reply: true, reply_to: "Reply as Bot" },
  tier: "action" as const, version: "source-error-v1", now: "confirm_reply", can_reply: true,
  suggestion: { version: 1, kind: "reply", text: "@Example Your requested update is ready.", at: AT, actions: ["confirm", "edit", "reject"] },
};

const failures = [
  { name: "validation", originalCode: "invalid_argument", message: "The source application rejected the reply text before sending.",
    source: { type: "validation", subtype: "invalid_argument", param: "--text", reason: "The source application rejected the reply text before sending." } },
  { name: "numeric-code", originalCode: "230001", message: "The source application refused the request. (Source error code: 230001)",
    source: { code: "230001", type: "api", reason: "The source application refused the request." } },
];

for (const width of [390, 1280]) {
  for (const theme of ["light", "dark"] as const) {
    for (const failure of failures) {
      test(`${width} ${theme}: preserves ${failure.name} source failure on the Inbox page`, async ({ openApp, page }) => {
        const writes: unknown[] = [];
        await openApp({ theme, viewport: { width, height: 900 }, path: "/inbox", inboxItems: [item] });
        await page.route("**/api/v1/inbox/source-error-reply**", async (route) => {
          const path = new URL(route.request().url()).pathname;
          if (path.endsWith("/suggestion")) {
            writes.push(route.request().postDataJSON());
            return route.fulfill({ status: 502, json: { code: "inbox_send_failed", delivered: "none", retryable: true,
              error: failure.message, source_error: failure.source } });
          }
          if (path.endsWith("/senders")) return route.fulfill({ json: { options: [{ key: "larkcli:bot", label: "Bot", connector: "larkcli", identity: "bot", chat_scope: "bot_dm" }], default_sender: "larkcli:bot" } });
          return route.fulfill({ json: item });
        });
        test.info().annotations.push({ type: "expected-http-502", description: new URL(`/api/v1/inbox/${item.id}/suggestion`, page.url()).href });
        await page.locator(`[data-item="${item.id}"] a`).click();
        await expect(page.getByText(item.suggestion.text, { exact: true })).toBeVisible();
        await page.getByRole("button", { name: "Send", exact: true }).click();
        const explanation = page.getByText(failure.message, { exact: false });
        await expect(explanation).toBeVisible();
        await expect(explanation).toContainText(failure.originalCode);
        await expectInsideViewport(explanation);
        await expectNoHorizontalOverflow(page);
        expect(writes).toEqual([expect.objectContaining({ version: 1, action: "confirm", selected_sender: "larkcli:bot" })]);
        await expect(page.getByText(item.suggestion.text, { exact: true })).toBeVisible();
        const shots = process.env.PERSONA_INBOX_SOURCE_ERROR_SHOTS;
        if (shots) await page.screenshot({ path: join(shots, `${width}-${theme}-${failure.name}.png`) });
      });
    }
  }
}
