// Run against a loopback Web preview of the packaged build, with the API proxied to scripts/mock/mock_hub.py.
// node web/e2e/browser-extension-settings.mjs <preview-origin> [screenshot-directory]
import assert from "node:assert/strict";
import { mkdir, open } from "node:fs/promises";
import { join } from "node:path";
import { expect } from "@playwright/test";
import { chromium } from "playwright-core";

const [address, shots] = process.argv.slice(2);
const base = new URL(address);
assert.ok(base.protocol === "http:" && ["127.0.0.1", "[::1]"].includes(base.hostname));
assert.equal(base.href, `${base.origin}/`);
const health = await fetch(new URL("/api/v1/health", base), { signal: AbortSignal.timeout(5000), redirect: "error" });
assert.equal((await health.json()).version, "mock");
if (shots) await mkdir(shots, { recursive: true });

const cardSelector = '[data-settings-group="browser-extension"]';
const tokenPath = "/api/v1/auth/tokens";
const extension = {
  id: "device-extension", name: "Persona Browser Extension", kind: "web", role: "full",
  created_at: "2026-11-30T00:00:00Z", last_seen: "2026-12-01T00:00:00Z",
};
const browserToken = { id: "device-browser", name: "Desktop browser", kind: "web", role: "full" };
const archive = new URL("browser-extension.zip", base).href;

async function scenario(browser, width, theme) {
  const context = await browser.newContext({
    baseURL: base.origin, viewport: { width, height: 800 }, hasTouch: width < 768,
    colorScheme: theme, reducedMotion: "reduce", serviceWorkers: "block", permissions: ["clipboard-read", "clipboard-write"],
  });
  let revoked = false;
  const deletions = [];
  try {
    await context.addInitScript(({ appearance, narrow }) => {
      localStorage.setItem("persona.token", "mock");
      localStorage.setItem("persona.language", "en");
      localStorage.setItem("persona.theme", appearance);
      if (narrow) localStorage.setItem("persona.text-size", "large");
    }, { appearance: theme, narrow: width < 768 });
    await context.route("**/*", async (route) => {
      const { origin, pathname } = new URL(route.request().url());
      if (origin !== base.origin) return route.abort();
      const method = route.request().method();
      if (pathname === "/api/v1/assistant" && method === "GET") {
        const response = await route.fetch({ maxRedirects: 0 });
        return route.fulfill({ response, json: { ...await response.json(), settings_v2: theme === "light" ? false : undefined } });
      }
      if (pathname === tokenPath && method === "GET") {
        return route.fulfill({ json: {
          current: browserToken.id,
          tokens: [browserToken, { ...extension, revoked_at: revoked ? "2026-12-01T00:00:00Z" : undefined }],
        } });
      }
      if (pathname.startsWith(`${tokenPath}/`) && method === "DELETE") {
        deletions.push(pathname);
        if (pathname !== `${tokenPath}/${extension.id}`) return route.fulfill({ status: 404, json: {} });
        revoked = true;
        return route.fulfill({ json: { ok: true } });
      }
      return route.continue();
    });

    const page = await context.newPage();
    const pageErrors = [];
    page.on("pageerror", (error) => pageErrors.push(error.message));
    const card = page.locator(cardSelector);
    await page.goto(width >= 768 ? "/settings" : "/settings?tab=devices");
    await expect(page.locator("[data-settings-v2]")).toBeVisible();
    if (width >= 768) {
      await page.getByRole("textbox", { name: "Search settings" }).fill("Download ZIP");
      await page.getByRole("button", { name: /Browser extension/i }).click();
      await expect(card).toBeInViewport();
    }
    await expect(card.getByText(extension.name, { exact: true })).toBeVisible();
    await expect(page.getByText(extension.name, { exact: true })).toHaveCount(1);
    await expect(card.getByText("Paired", { exact: true })).toBeVisible();
    await expect(card.getByText(/used .+added /)).toBeVisible();
    await expect(card.getByText(browserToken.name, { exact: true })).toHaveCount(0);
    const setup = card.getByRole("button", { name: "Setup guide" });
    await expect(setup).toHaveAttribute("aria-expanded", "false");
    await expect(card.getByRole("listitem")).toHaveCount(0);
    await setup.click();
    await expect(card.getByRole("listitem")).toHaveCount(3);
    await setup.click();

    const downloadButton = card.getByRole("button", { name: "Download ZIP" });
    const [download, archiveResponse] = await Promise.all([
      page.waitForEvent("download"), page.waitForResponse(archive), downloadButton.click(),
    ]);
    assert.equal(archiveResponse.status(), 200);
    assert.equal(download.suggestedFilename(), "browser-extension.zip");
    assert.equal(await download.failure(), null);
    const file = await open(await download.path());
    try {
      const { buffer } = await file.read(Buffer.alloc(4), 0, 4, 0);
      assert.equal(buffer.toString("hex"), "504b0304", "The downloaded file must be a ZIP, not the app shell");
    } finally {
      await file.close();
    }
    await expect(setup).toHaveAttribute("aria-expanded", "true");
    await expect(card.getByRole("listitem")).toHaveCount(3);
    assert.ok(await card.evaluate((el) => el.scrollWidth <= el.clientWidth), "Settings card overflows horizontally");
    if (shots) {
      await card.scrollIntoViewIfNeeded();
      await page.screenshot({ path: join(shots, `browser-extension-${width}-${theme}.png`) });
    }
    await card.getByRole("button", { name: "Copy Chrome page address" }).click();
    await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe("chrome://extensions");
    await card.getByRole("button", { name: "Copy Persona address" }).click();
    await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(base.origin);

    const revoke = card.getByRole("button", { name: "Revoke", exact: true });
    await revoke.click();
    await expect(card.getByRole("button", { name: "Cancel" })).toBeFocused();
    await expect(card.getByText("The extension will disconnect and need to pair again.")).toBeVisible();
    assert.deepEqual(deletions, []);
    await card.getByRole("button", { name: "Cancel" }).click();
    await expect(revoke).toBeFocused();
    await revoke.click();
    await revoke.click();
    await expect(card.getByText("No browser extensions paired yet.")).toBeVisible();
    assert.deepEqual(deletions, [`${tokenPath}/${extension.id}`]);
    await expect(page.getByText(browserToken.name, { exact: true })).toBeVisible();
    assert.deepEqual(pageErrors, []);
  } finally {
    await context.close();
  }
}

const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN, ...(process.env.CHROME_BIN ? {} : { channel: "chrome" }) });
try {
  for (const [width, theme] of [[1280, "light"], [1280, "dark"], [390, "light"], [390, "dark"]]) {
    await scenario(browser, width, theme);
  }
  console.log("Browser extension Settings download, setup, clipboard and credential revocation passed.");
} finally {
  await browser.close();
}
