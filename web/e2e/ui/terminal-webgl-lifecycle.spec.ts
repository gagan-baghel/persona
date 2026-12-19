import type { Locator, Page } from "@playwright/test";
import { expect, test } from "./fixtures/mock-hub";
import { FIRST_PANE, openTerminal, READY_TEXT, RENDERER_KEY, routeTerminal, terminalPath } from "./fixtures/terminal-fixture";
import { activeWebglId, expectWebgl, installWebglProbe, loseWebgl, sampleWebgl } from "./fixtures/terminal-webgl-probe";

const BUDGET = 8;
const SECOND_PANE = "pane:w1:p2";
const PIXEL_MARK = "\r\n\x1b[48;2;97;146;211m        \x1b[0m";
const FRAME = READY_TEXT + PIXEL_MARK;

const foreground = (page: Page) => page.locator(".xterm:not([inert] .xterm):visible");
const domRows = (terminal: Locator) => terminal.locator(".xterm-rows");
const terminalImage = (terminal: Locator) => terminal.locator(".xterm-screen").screenshot({ scale: "css" });
const shellTab = (page: Page, number: number) => page.locator(`[data-shell-tab="w1:t${number}"] a`);

async function expectPaint(page: Page, terminal: Locator): Promise<void> {
  await expect.poll(async () => {
    const data = (await terminalImage(terminal)).toString("base64");
    return page.evaluate(async (encoded) => {
      const png = Uint8Array.from(atob(encoded), (byte) => byte.charCodeAt(0));
      const image = await createImageBitmap(new Blob([png], { type: "image/png" }));
      const scratch = new OffscreenCanvas(image.width, Math.min(image.height, 64));
      const drawing = scratch.getContext("2d")!;
      drawing.drawImage(image, 0, 0);
      const { data } = drawing.getImageData(0, 0, scratch.width, scratch.height);
      image.close();
      let pixels = 0;
      for (let i = 0; i < data.length; i += 4) {
        if (data[i] === 97 && data[i + 1] === 146 && data[i + 2] === 211) pixels++;
      }
      return pixels;
    }, data);
  }).toBeGreaterThan(50);
}

test("ShellPage releases actual contexts across 18 tabs, reopening and disposing cleanly", async ({ page, openApp }) => {
  test.setTimeout(110_000);
  await installWebglProbe(page);
  const { hub } = await openTerminal(openApp, { mode: "shell", terminalCount: 1, frame: FRAME });
  const terminal = foreground(page);
  const opener = page.getByRole("button", { name: "New terminal", exact: true });
  const first = await expectWebgl(terminal);
  await expectPaint(page, terminal);

  for (let n = 2; n <= 18; n++) {
    await opener.click();
    await expect(shellTab(page, n)).toHaveAttribute("aria-current", "page");
    await expectWebgl(terminal);
  }
  await expect.poll(async () => (await sampleWebgl(page)).contexts.filter(({ lost }) => !lost)).toHaveLength(1);
  expect((await sampleWebgl(page)).contexts.length).toBeGreaterThan(16);
  expect((await sampleWebgl(page)).peak).toBeLessThanOrEqual(BUDGET);
  expect((await sampleWebgl(page)).contexts.find(({ id }) => id === first)).toMatchObject({ lost: true, releases: 1 });
  expect(hub.messages).toContainEqual(expect.objectContaining({ type: "terminal_unsubscribe", session_id: FIRST_PANE }));

  await shellTab(page, 1).click();
  await expect(shellTab(page, 1)).toHaveAttribute("aria-current", "page");
  const reopened = await expectWebgl(terminal);
  expect(reopened).not.toBe(first);
  await expectPaint(page, terminal);

  await page.getByRole("link", { name: "Main chat", exact: true }).click();
  await expect(page.locator(".xterm")).toHaveCount(0);
  await expect.poll(async () => (await sampleWebgl(page)).contexts.find(({ id }) => id === reopened))
    .toMatchObject({ lost: true, releases: 1 });
});

test("an inert retained shell gives back WebGL and wakes with its own screen", async ({ page, openApp }) => {
  await installWebglProbe(page);
  await openTerminal(openApp, { mode: "shell", frame: FRAME });
  const terminal = foreground(page);
  const first = await expectWebgl(terminal);
  await expectPaint(page, terminal);
  await terminal.evaluate((element) => { (element as HTMLElement).dataset.originalShell = "true"; });
  const retained = page.locator(".xterm[data-original-shell]");

  await shellTab(page, 2).click();
  await expect(page.locator("[inert] .xterm[data-original-shell]")).toHaveCount(1);
  await expect(retained).toBeHidden();
  await expect.poll(async () => (await sampleWebgl(page)).contexts.find(({ id }) => id === first))
    .toMatchObject({ lost: true, releases: 1 });
  await expect(domRows(retained)).toContainText(READY_TEXT);

  await shellTab(page, 1).click();
  await expect(retained).toBeVisible();
  expect(await expectWebgl(retained)).not.toBe(first);
  await expectPaint(page, retained);
});

test("a ninth visible TerminalPanel evicts the least recently used context", async ({ page, openApp }) => {
  test.setTimeout(60_000);
  await installWebglProbe(page);
  await openTerminal(openApp, { machines: BUDGET + 1, terminalCount: 1, frame: FRAME });
  await expectWebgl(foreground(page));
  const slots = page.locator("[data-terminal-workspace] > div");

  for (let n = 2; n <= BUDGET + 1; n++) {
    await routeTerminal(page, terminalPath("pane", `demo-${n}`));
    await expect(slots).toHaveCount(n);
    await expect(slots.nth(n - 1).locator(".xterm")).toBeVisible();
  }

  // Exercise simultaneous real TerminalPanels on one page. Standalone browsing normally displays one retained layer at a time.
  await slots.evaluateAll((elements) => {
    for (const [i, element] of elements.entries()) {
      const slot = element as HTMLElement;
      const hidden = i === elements.length - 1;
      slot.inert = hidden;
      Object.assign(slot.style, {
        inset: "auto", visibility: hidden ? "hidden" : "visible", pointerEvents: "auto",
        left: `${(i % 3) * 100 / 3}%`, top: `${Math.floor(i / 3) * 100 / 3}%`, width: "calc(100% / 3)", height: "calc(100% / 3)",
      });
    }
  });
  await expect.poll(async () => (await sampleWebgl(page)).contexts.filter(({ lost }) => !lost)).toHaveLength(BUDGET);
  const live = (await sampleWebgl(page)).contexts.filter(({ lost }) => !lost);
  const [oldest, nextOldest] = live;
  const ids = await Promise.all((await slots.locator(".xterm:visible").all()).map(activeWebglId));
  const oldestSlot = ids.indexOf(oldest!.id);
  expect(oldestSlot).toBeGreaterThanOrEqual(0);
  await slots.nth(oldestSlot).locator(".xterm-helper-textarea").focus();

  await slots.last().evaluate((element) => {
    const slot = element as HTMLElement;
    slot.inert = false;
    slot.style.visibility = "visible";
  });
  const newest = await expectWebgl(slots.last().locator(".xterm"));
  const after = await sampleWebgl(page);
  expect(after.peak).toBe(BUDGET);
  expect(after.contexts.find(({ id }) => id === nextOldest!.id)).toMatchObject({ lost: true, releases: 1 });
  expect(after.contexts.filter(({ lost }) => !lost).map(({ id }) => id))
    .toEqual([...live.filter(({ id }) => id !== nextOldest!.id).map(({ id }) => id), newest]);
  await expectPaint(page, slots.last().locator(".xterm"));
});

test("Full View reparents the same terminal without reopening or blanking it", async ({ page, openApp }) => {
  await installWebglProbe(page);
  const { hub } = await openTerminal(openApp, { mode: "full", frame: FRAME });
  const terminal = foreground(page);
  await expectWebgl(terminal);
  await expectPaint(page, terminal);
  await terminal.evaluate((element) => {
    element.setAttribute("data-before-reparent", "true");
    element.parentElement!.setAttribute("data-original-host", "true");
  });

  await routeTerminal(page, terminalPath("full", "demo", SECOND_PANE));
  await expect(page.locator(".xterm[data-before-reparent]")).toBeVisible();
  await expect(page.locator("[data-original-host] .xterm")).toHaveCount(0);
  await expect.poll(() => hub.messages.filter(({ type }) => type === "herdr_focus").map(({ session_id }) => session_id)).toEqual([SECOND_PANE]);
  await expectWebgl(terminal);
  await expectPaint(page, terminal);
  expect(hub.messages.filter(({ type }) => type === "herdr_open")).toHaveLength(1);
});

for (const mode of ["pane", "full"] as const) {
  const view = mode === "pane" ? "Single pane" : "Full View";
  const input = mode === "pane" ? { type: "terminal_input", text: "q" } : { type: "herdr_input", data: "q" };

  test(`${view} draws with DOM immediately after context loss, then recovers WebGL`, async ({ page, openApp }) => {
    await installWebglProbe(page);
    const { hub } = await openTerminal(openApp, { mode, frame: FRAME });
    const terminal = foreground(page);
    const first = await expectWebgl(terminal);
    await expectPaint(page, terminal);
    await terminal.locator("textarea").focus();

    expect(await loseWebgl(terminal, READY_TEXT)).toContain(READY_TEXT);
    await page.keyboard.press("q");
    await expect.poll(() => hub.messages).toContainEqual(expect.objectContaining(input));
    expect(await expectWebgl(terminal)).not.toBe(first);
    await expectPaint(page, terminal);
    expect(await page.evaluate((key) => localStorage.getItem(key), RENDERER_KEY)).toBeNull();
  });

  test(`${view} gives up after two lost retries while rendering, typing and the saved choice survive`, async ({ page, openApp }) => {
    await installWebglProbe(page);
    const { hub } = await openTerminal(openApp, { mode, machines: 2, renderer: "webgl", frame: FRAME });
    const terminal = foreground(page);
    await expectWebgl(terminal);
    await expectPaint(page, terminal);
    await terminal.locator("textarea").focus();

    await loseWebgl(terminal, READY_TEXT, true);
    await expect.poll(async () => (await sampleWebgl(page)).contexts.map(({ lost }) => lost)).toEqual([true, true, true]);
    await expect(domRows(terminal)).toContainText(READY_TEXT);
    await page.keyboard.press("q");
    await expect.poll(() => hub.messages).toContainEqual(expect.objectContaining(input));
    hub.write("\r\nOutput after losing WebGL");
    await expect(domRows(terminal)).toContainText("Output after losing WebGL");
    expect(await page.evaluate((key) => localStorage.getItem(key), RENDERER_KEY)).toBe("1");

    await page.evaluate(() => { window.terminalWebglProbe.failNewContexts = false; });
    await routeTerminal(page, terminalPath(mode, "demo-2"));
    expect(await expectWebgl(terminal)).toBe(4);
    await expectPaint(page, terminal);
    await routeTerminal(page, terminalPath(mode));
    await expect(domRows(terminal)).toContainText(READY_TEXT);
    expect(await activeWebglId(terminal)).toBeUndefined();
  });
}

test("a browser without WebGL2 uses the standard renderer and leaves the default preference unset", async ({ page, openApp }) => {
  await installWebglProbe(page, true);
  const { hub } = await openTerminal(openApp, { frame: FRAME });
  const terminal = foreground(page);
  await expect(domRows(terminal)).toContainText(READY_TEXT);
  await expect.poll(async () => (await sampleWebgl(page)).requests).toBeGreaterThan(0);
  expect((await sampleWebgl(page)).contexts).toHaveLength(0);
  expect(await page.evaluate((key) => localStorage.getItem(key), RENDERER_KEY)).toBeNull();
  await terminal.locator("textarea").focus();
  await page.keyboard.press("q");
  await expect.poll(() => hub.messages).toContainEqual(expect.objectContaining({ type: "terminal_input", text: "q" }));
});

test("the Labs Standard opt-out opens a new Full View without allocating WebGL", async ({ page, openApp }) => {
  await installWebglProbe(page);
  await openTerminal(openApp, { mode: "full", path: "/settings?tab=labs", frame: FRAME });
  const renderer = page.getByRole("radiogroup", { name: "Terminal renderer" });
  await expect(renderer.getByRole("radio", { name: "WebGL" })).toHaveAttribute("aria-checked", "true");
  await renderer.getByRole("radio", { name: "Standard" }).click();
  await expect.poll(() => page.evaluate((key) => localStorage.getItem(key), RENDERER_KEY)).toBe("0");

  await routeTerminal(page, terminalPath("full"));
  await expect(domRows(foreground(page))).toContainText(READY_TEXT);
  expect((await sampleWebgl(page)).requests).toBe(0);
});
