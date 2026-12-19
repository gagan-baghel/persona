import { test, expect, openSplitPanelAgent, MACHINE, AGENT_ID, AT } from "./fixtures/mock-hub";

for (const theme of ["light", "dark"] as const) {
  test(`mail setting approval collects the required secret in ${theme}`, async ({ openApp }, testInfo) => {
    const page = await openApp({ theme });
    const card = { id: "ix_mail_fields", machine_id: MACHINE.id, session_id: AGENT_ID, kind: "permission", tool_name: "persona_settings", tool_title: "Persona settings", summary: "Add a mail account for me@example.com", no_hand_back: true, created_at: AT, fields: [{ key: "password", label: "Password / authorization code", placeholder: "Enter an app password", secret: true }] };
    let answered = false;
    let body: unknown;
    await page.route("**/api/v1/interactions", (route) => route.fulfill({ json: { interactions: answered ? [] : [card] } }));
    await page.route("**/api/v1/interactions/ix_mail_fields/resolve", async (route) => {
      body = route.request().postDataJSON(); answered = true;
      await route.fulfill({ json: { ok: true } });
    });
    await page.reload();
    await openSplitPanelAgent(page);
    const input = page.getByLabel("Password / authorization code", { exact: true });
    await expect(input).toBeVisible();
    await expect(input).toHaveAttribute("type", "password");
    const allow = page.getByRole("button", { name: "Allow", exact: true });
    await expect(allow).toBeDisabled();
    const screenshot = await page.screenshot({ path: `/tmp/persona-mail-permission-${theme}.png`, fullPage: true });
    await testInfo.attach(`mail-permission-${theme}`, { body: screenshot, contentType: "image/png" });
    await input.fill("synthetic-app-password");
    await expect(allow).toBeEnabled();
    await allow.click();
    const confirm = page.getByRole("button", { name: "Confirm approval", exact: true });
    await expect(confirm).toBeVisible();
    await confirm.click();
    await expect.poll(() => body).toEqual({ allow: true, values: { password: "synthetic-app-password" } });
    await expect(input).toBeHidden();
  });
}
