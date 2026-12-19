import type { Locator, Page } from "@playwright/test";
import { AT, expect, MACHINE, MAIN_ID, test } from "./fixtures/mock-hub";

test.describe.configure({ mode: "default" });

const reply = [
  "## Release checklist",
  "",
  "> Steps to follow:",
  ">",
  "> 3. **Check** the draft.",
  ">    - Use `review` first.",
  "> 4. Open [the guide](https://example.com/guide?lang=en&token=sample-token&sig=sample-signature).",
  "",
  "```sh",
  "npm test",
  "```",
].join("\n");

function chatItems(path: string) {
  if (path !== `/sessions/${MACHINE.id}/${MAIN_ID}/items`) return;
  return {
    items: [
      { id: "u1", seq: 1, role: "user", kind: "text", text: "What should I review?", ts: AT },
      { id: "a1#0", seq: 2, role: "assistant", kind: "text", text: reply, ts: AT },
    ],
    has_more: false,
  };
}

type Paste = { text: string; html: string };

// Read what a real paste target receives, including on HTTP where navigator.clipboard is absent.
async function pasteFromClipboard(page: Page): Promise<Paste> {
  const target = page.locator("#paste-target");
  await page.evaluate(() => {
    document.getElementById("paste-target")?.remove();
    const input = document.createElement("textarea");
    input.id = "paste-target";
    input.style.cssText = "position:fixed;top:0;left:0;opacity:0";
    input.addEventListener("paste", (event) => {
      event.preventDefault();
      input.dataset.paste = JSON.stringify({
        text: event.clipboardData?.getData("text/plain"),
        html: event.clipboardData?.getData("text/html"),
      });
    }, { once: true });
    document.body.append(input);
    input.focus();
  });
  await page.keyboard.press("ControlOrMeta+v");
  await expect(target).toHaveAttribute("data-paste", /./);
  return JSON.parse((await target.getAttribute("data-paste"))!);
}

async function copyAndPaste(button: Locator, text: string | RegExp): Promise<Paste> {
  await button.click();
  let paste: Paste = { text: "", html: "" };
  await expect.poll(async () => {
    paste = await pasteFromClipboard(button.page());
    return paste.text;
  }).toMatch(text);
  return paste;
}

for (const protocol of ["http", "https"] as const) {
  test(`copies rendered quotes, selections and replies over ${protocol}`, async ({ openApp, context }) => {
    const origin = `${protocol}://clipboard.example.test`;
    if (protocol === "https") await context.grantPermissions(["clipboard-write"], { origin });
    const page = await openApp({
      origin,
      theme: protocol === "http" ? "light" : "dark",
      apiOverride: chatItems,
    });
    expect(await page.evaluate(() => [window.isSecureContext, typeof navigator.clipboard?.write]))
      .toEqual(protocol === "https" ? [true, "function"] : [false, "undefined"]);

    const quote = page.locator("[data-reply-quote]");
    await quote.locator("[data-quote-copy]").focus();
    await page.keyboard.press("Enter");
    await expect(quote.locator("[data-quote-copy]")).toHaveAttribute("data-copied", "");
    const quoted = await pasteFromClipboard(page);
    expect.soft(quoted.text).toBe("Steps to follow:\n\n3. Check the draft.\n   - Use review first.\n4. Open the guide.");
    expect.soft(quoted.html).toMatch(/<ol start="3">[\s\S]*<li>[\s\S]*<strong>Check<\/strong>[\s\S]*<ul>[\s\S]*<code>review<\/code>/);
    expect.soft(quoted.html).toContain("https://example.com/guide?lang=en");
    expect.soft(quoted.html).not.toMatch(/token=|sig=|<button|data-code-bar|aria-hidden/);

    const fold = quote.locator("[data-quote-fold]");
    if (await fold.isVisible()) await fold.click();
    await quote.locator("ol").evaluate((list) => {
      const selection = document.getSelection()!;
      const range = document.createRange();
      range.selectNodeContents(list);
      selection.removeAllRanges();
      selection.addRange(range);
    });
    const selectionCopy = page.locator("[data-comment-bar]").getByRole("button", { name: "Copy selection" });
    const selected = await copyAndPaste(selectionCopy, "Check the draft.");
    expect.soft(selected.html).toMatch(/<ol start="3">[\s\S]*<strong>Check<\/strong>[\s\S]*<code>review<\/code>/);
    expect.soft(selected.html).not.toMatch(/token=|sig=|Release checklist|<button/);

    const replyBar = page.locator("[data-reply-bar]");
    const copyReply = replyBar.getByRole("button", { name: "Copy message", exact: true });
    const copied = await copyAndPaste(copyReply, "## Release checklist");
    expect.soft(copied.text).toBe(reply);
    expect.soft(copied.html).toMatch(/<h2>Release checklist<\/h2>[\s\S]*<blockquote>[\s\S]*<ol start="3">[\s\S]*<pre><code/);
    expect.soft(copied.html).not.toMatch(/token=|sig=|<button|data-code-bar|aria-hidden/);

    const code = await copyAndPaste(page.getByRole("button", { name: "Copy code", exact: true }), /^npm test$/);
    expect(code).toEqual({ text: "npm test", html: "" });

    await page.getByRole("heading", { name: "Release checklist" }).click({ button: "right" });
    const menu = await copyAndPaste(page.getByRole("menuitem", { name: "Copy", exact: true }), "## Release checklist");
    expect(menu.html).toContain("<h2>Release checklist</h2>");

    await replyBar.getByRole("button", { name: "Pin message", exact: true }).click();
    await replyBar.getByRole("button", { name: "More message actions" }).click();
    await page.getByRole("menuitem", { name: "Read in side panel" }).click();
    const pinned = page.locator("[data-pinned-message-body]");
    await copyAndPaste(pinned.getByRole("button", { name: "Copy code", exact: true }), /^npm test$/);
    const pinnedReply = await copyAndPaste(pinned.getByRole("button", { name: "Copy message", exact: true }), "## Release checklist");
    expect(pinnedReply.text).toBe(reply);
    expect(pinnedReply.html).toContain("<h2>Release checklist</h2>");
  });

  test(`copies all of a collapsed starred message over ${protocol}`, async ({ openApp, context }) => {
    const origin = `${protocol}://clipboard.example.test`;
    if (protocol === "https") await context.grantPermissions(["clipboard-write"], { origin });
    const page = await openApp({
      origin,
      path: "/starred",
      storage: { "persona.starredMessages": "1" },
      apiOverride: (path) => path === "/assistant/starred" ? {
        can_write: false,
        refs: [],
        stars: [{
          id: "star1", machine_id: MACHINE.id, session_id: MAIN_ID, item_id: "a1#0", conversation: "assistant",
          role: "assistant", title: "Saved reply", speaker: "Persona", text: reply, starred_at: AT,
        }],
      } : undefined,
    });
    const card = page.locator("article").filter({ hasText: "Saved reply" });
    await expect(card.getByRole("button", { name: "Show saved text" })).toHaveAttribute("aria-expanded", "false");
    await expect(card.locator("pre")).toHaveCount(0);
    const copied = await copyAndPaste(card.getByRole("button", { name: "Copy", exact: true }), "## Release checklist");
    expect.soft(copied.text).toBe(reply);
    expect.soft(copied.html).toMatch(/<ol start="3">[\s\S]*<pre><code>npm test/);
    expect.soft(copied.html).not.toMatch(/token=|sig=|Show saved text/);
  });
}

test.describe("touch reply actions", () => {
  test.use({ isMobile: true, hasTouch: true });

  test("copies the whole reply from the selection dialog", async ({ openApp, context }) => {
    const origin = "https://clipboard.example.test";
    await context.grantPermissions(["clipboard-write"], { origin });
    const page = await openApp({ origin, apiOverride: chatItems, viewport: { width: 390, height: 844 } });
    const bar = page.locator("[data-reply-touch-bar]");
    await bar.getByRole("button", { name: "More", exact: true }).tap();
    await page.getByRole("menuitem", { name: "Select text" }).tap();
    const all = await copyAndPaste(page.getByRole("button", { name: "Copy all" }), "## Release checklist");
    expect(all.text).toBe(reply);
    expect(all.html).toContain("<h2>Release checklist</h2>");
  });
});
