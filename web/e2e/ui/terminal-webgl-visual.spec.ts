import { readFile } from "node:fs/promises";
import type { Locator } from "@playwright/test";
import { AGENT_ID, MACHINE, expect, test } from "./fixtures/mock-hub";
import { FIRST_PANE, RENDERER_KEY, openTerminal, routeTerminal, terminalPath } from "./fixtures/terminal-fixture";
import { atlasPages, observeAtlasUploads, tablePixels, terminalPixels } from "./fixtures/terminal-webgl-pixels";

const ESC = "\x1b";
const CLEAR = `${ESC}[2J${ESC}[H${ESC}[?25l`;
const at = (row: number, col: number) => `${ESC}[${row};${col}H`;
const color = (rgb: string, text: string) => `${ESC}[38;2;${rgb}m${text}${ESC}[0m`;
const RED = "240;48;48";
const CYAN = "0;208;232";
const MAGENTA = "240;0;225";
const LAPTOP = "👩‍💻";
const FAMILY = "👨‍👩‍👧‍👦";
const FONT = { "persona.terminal.fontSize": "16" }; // JetBrains Mono ships with the web app.
const box = (middle: string) => color(RED, "│") + middle + color(RED, "│");
// Reproduce the wide-cell redraw in docs/archive/integrations/terminal-records.md §27. The first frame fills the
// continuation cells. The incremental frame moves to each wide glyph explicitly, leaving its second cell to xterm.
const TABLE = CLEAR + color(CYAN, "╭" + "─".repeat(20) + "╮")
  + at(2, 1) + box("ASCII table".padEnd(20))
  + at(3, 1) + box("「中文」（表），" + " ".repeat(4))
  + at(4, 1) + box(`${LAPTOP} ${FAMILY}` + " ".repeat(15))
  + at(5, 3) + color(MAGENTA, "X") + at(5, 6) + color(MAGENTA, "X")
  + at(6, 1) + color(CYAN, "╰" + "─".repeat(20) + "╯");
const REDRAW = at(5, 2) + LAPTOP + at(5, 5) + FAMILY;

function flood(start: number): string {
  const emoji = [LAPTOP, FAMILY, "👩🏽‍🚀", "🏳️‍🌈", "🧑‍🔬", "👩🏿‍🎨"];
  const styles = ["1", "3", "1;3"];
  return Array.from({ length: 16 }, (_, row) => at(row + 3, 1) + Array.from({ length: 28 }, (_, col) => {
    const i = start + row * 28 + col;
    const glyph = col % 7 === 0 ? emoji[i % emoji.length] : String.fromCodePoint(0x4e00 + i);
    return `${ESC}[${styles[i % styles.length]};38;5;${32 + i % 160}m${glyph}${ESC}[0m`;
  }).join("")).join("");
}

async function clickCell(screen: Locator, col: number, row: number): Promise<void> {
  const rect = await screen.boundingBox();
  if (!rect) throw new Error("Terminal screen is hidden");
  // With the bundled 16px mono font, cells are about 9.6px by 21px, within a device pixel across the tested DPRs.
  await screen.page().mouse.click(rect.x + (col - 0.5) * 9.6, rect.y + (row - 0.5) * 21);
}

function expectTable(pixels: Awaited<ReturnType<typeof tablePixels>>, theme: "light" | "dark") {
  expect(pixels.edges).toHaveLength(2);
  expect(pixels.rows.slice(0, 3).map(({ borders }) => borders.length)).toEqual([2, 2, 2]);
  const [ascii, cjk, emoji, redraw] = pixels.rows;
  expect(ascii!.borders[1]! - ascii!.borders[0]!).toBeGreaterThan(180);
  for (const mixed of [cjk!, emoji!]) {
    for (let i = 0; i < 2; i++) expect(Math.abs(ascii!.borders[i]! - mixed.borders[i]!)).toBeLessThan(1.5);
    expect(mixed.ink).toBeGreaterThan(25);
  }
  expect(redraw!.ink).toBeGreaterThan(25);
  expect(pixels.stale).toBe(0);
  if (theme === "light") expect(pixels.brightness).toBeGreaterThan(180);
  else expect(pixels.brightness).toBeLessThan(80);
}

for (const dpr of [1, 1.25, 2]) {
  test.describe(`terminal grid at DPR ${dpr}`, () => {
    test.use({ deviceScaleFactor: dpr });

    for (const theme of ["light", "dark"] as const) {
      test(`aligns ${theme} DOM and WebGL grids after mixed-width redraw`, async ({ page, openApp }) => {
        await observeAtlasUploads(page);
        const mode = theme === "light" ? "full" : "pane";
        const { hub } = await openTerminal(openApp, { mode, theme, frame: TABLE, storage: FONT });
        const terminal = page.locator(".xterm:visible");
        const screen = terminal.locator(".xterm-screen");
        const read = async () => tablePixels(page, await terminalPixels(screen, 246, 142));
        const checkRedraw = async () => {
          await expect.poll(async () => (await read()).stale).toBeGreaterThan(10);
          hub.write(REDRAW);
          await expect.poll(async () => (await read()).stale).toBe(0);
          return read();
        };

        expect(await page.evaluate(() => window.devicePixelRatio)).toBe(dpr);
        await expect.poll(() => atlasPages(terminal)).not.toHaveLength(0);
        const webgl = await checkRedraw();
        expectTable(webgl, theme);
        const closeCount = hub.messages.filter((message) => message.type === "herdr_close").length;
        await page.evaluate((key) => localStorage.setItem(key, "0"), RENDERER_KEY);
        await routeTerminal(page, "/");
        await expect(terminal).toHaveCount(0);
        if (mode === "full") {
          await expect.poll(() => hub.messages.filter((message) => message.type === "herdr_close").length).toBeGreaterThan(closeCount);
        }
        await routeTerminal(page, terminalPath(mode));
        await expect(terminal.locator(".xterm-rows")).toContainText("ASCII table");
        expect(await atlasPages(terminal)).toHaveLength(0);
        const dom = await checkRedraw();
        expectTable(dom, theme);

        // The GPU atlas floors widths to device pixels. Allow at most one device pixel per column of accumulated
        // rounding between the two renderers, plus two CSS pixels for the different border glyph rasterizers.
        const asciiDom = dom.rows[0]!.borders;
        const asciiGl = webgl.rows[0]!.borders;
        expect(Math.abs(asciiDom[0]! - asciiGl[0]!)).toBeLessThan(2);
        expect(Math.abs(asciiDom[1]! - asciiGl[1]!)).toBeLessThan(21 / dpr + 2);
        for (let i = 0; i < 2; i++) expect(Math.abs(dom.edges[i]! - webgl.edges[i]!)).toBeLessThan(7);
      });
    }
  });
}

test("replays the recorded terminal stream through Full view's WebGL renderer", async ({ page, openApp }) => {
  await observeAtlasUploads(page);
  await page.setViewportSize({ width: 2100, height: 1150 });
  const recording: { cases: { input: { frames: { base64: string }[] } }[] } = JSON.parse(
    await readFile(new URL("../../../spec/fixtures/terminal/recorded.json", import.meta.url), "utf8"),
  );
  const frames = recording.cases[0]!.input.frames.map(({ base64 }) => Buffer.from(base64, "base64").toString("utf8") + `${ESC}[?25l`);
  const { hub } = await openTerminal(openApp, { mode: "full", frame: frames[0], storage: FONT });
  const terminal = page.locator(".xterm:visible");
  const screen = terminal.locator(".xterm-screen");
  await expect.poll(() => atlasPages(terminal)).not.toHaveLength(0);
  await expect.poll(() => hub.messages.some(({ type }) => type === "herdr_ack")).toBe(true);
  const first = await terminalPixels(screen, 220, 130);
  for (const frame of frames.slice(1)) hub.write(frame);
  await expect.poll(async () => (await terminalPixels(screen, 220, 130)).equals(first)).toBe(false);

  await clickCell(screen, 9, 2);
  await page.keyboard.press(await page.evaluate(() => navigator.platform.includes("Mac")) ? "Meta+f" : "Control+Shift+f");
  const find = page.getByRole("search", { name: "Search in terminal" });
  await find.getByRole("textbox").fill("中文对齐");
  await expect(find.getByText("1/1", { exact: true })).toBeVisible();
});

test("renders new glyph atlas pages and keeps existing styled cells intact", async ({ page, openApp }) => {
  await observeAtlasUploads(page);
  const marker = at(1, 1) + color("0;195;105", `${ESC}[1;3mAtlas marker 中文 ${LAPTOP}`);
  const { hub } = await openTerminal(openApp, { mode: "full", frame: CLEAR + marker, storage: FONT });
  const terminal = page.locator(".xterm:visible");
  const screen = terminal.locator(".xterm-screen");
  await expect.poll(() => atlasPages(terminal)).not.toHaveLength(0);
  await expect.poll(() => hub.messages.some(({ type }) => type === "herdr_ack")).toBe(true);
  const prior = await atlasPages(terminal);
  const reference = await terminalPixels(screen, 246, 35);
  const blank = await terminalPixels(screen, 550, 400);
  hub.write(flood(0));
  await expect.poll(async () => (await atlasPages(terminal)).length).toBeGreaterThan(prior.length);
  await expect.poll(async () => (await terminalPixels(screen, 550, 400)).equals(blank)).toBe(false);
  hub.write(flood(480) + marker);
  await expect.poll(async () => (await atlasPages(terminal)).length).toBeGreaterThan(prior.length + 1);
  expect((await terminalPixels(screen, 246, 35)).equals(reference)).toBe(true);
});

test("OSC 8 opens an Agent pane that shares the shell's atlas without changing its pixels", async ({ page, openApp, baseURL }) => {
  await observeAtlasUploads(page);
  const href = new URL(`/s/${MACHINE.id}/${AGENT_ID}`, baseURL).href;
  const link = `${ESC}]8;;${href}${ESC}\\Open Agent${ESC}]8;;${ESC}\\`;
  const { hub } = await openTerminal(openApp, {
    mode: "shell", storage: FONT,
    frame: (sid) => CLEAR + (sid === FIRST_PANE ? link + at(2, 1) + `Shell marker 中文 ${FAMILY}` : `Agent marker 日本語 ${LAPTOP}`),
  });
  const shell = page.locator("[data-shell-page] .xterm:visible");
  const shellScreen = shell.locator(".xterm-screen");
  await expect.poll(() => atlasPages(shell)).not.toHaveLength(0);
  await clickCell(shellScreen, 3, 1);
  const panel = page.locator("aside[data-side-panel]");
  await expect(panel.getByText("Inspect split panel", { exact: true }).first()).toBeVisible();
  await panel.getByRole("button", { name: "Shell", exact: true }).click();
  const agent = panel.locator(".xterm:visible");
  const agentScreen = agent.locator(".xterm-screen");
  await expect.poll(async () => {
    const first = await atlasPages(shell);
    const second = await atlasPages(agent);
    return first.some((id) => second.includes(id));
  }).toBe(true);

  await page.mouse.move(0, 0); // No link hover underline in the comparison.
  const steadyShell = await terminalPixels(shellScreen, 246, 40);
  const oldAgent = await terminalPixels(agentScreen, 246, 215);
  hub.write(flood(960), { mid: MACHINE.id, sid: AGENT_ID });
  await expect.poll(async () => (await terminalPixels(agentScreen, 246, 215)).equals(oldAgent)).toBe(false);
  expect((await terminalPixels(shellScreen, 246, 40)).equals(steadyShell)).toBe(true);
  const oldShell = await terminalPixels(shellScreen, 246, 215);
  const steadyAgent = await terminalPixels(agentScreen, 246, 35);
  hub.write(flood(1440), { mid: MACHINE.id, sid: FIRST_PANE });
  await expect.poll(async () => (await terminalPixels(shellScreen, 246, 215)).equals(oldShell)).toBe(false);
  expect((await terminalPixels(agentScreen, 246, 35)).equals(steadyAgent)).toBe(true);
});

test("paints find decorations and copies the selection under WebGL", async ({ page, openApp, context }) => {
  await observeAtlasUploads(page);
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await openTerminal(openApp, { mode: "full", frame: CLEAR + "select me\r\nneedle\r\nneedle", storage: FONT });
  const terminal = page.locator(".xterm:visible");
  const screen = terminal.locator(".xterm-screen");
  await expect.poll(() => atlasPages(terminal)).not.toHaveLength(0);
  const ordinary = await terminalPixels(screen, 220, 100);
  await clickCell(screen, 15, 2);
  const mac = await page.evaluate(() => navigator.platform.includes("Mac"));
  await page.keyboard.press(mac ? "Meta+f" : "Control+Shift+f");
  const find = page.getByRole("search", { name: "Search in terminal" });
  await find.getByRole("textbox").fill("needle");
  await expect(find.getByText(/^[12]\/2$/)).toBeVisible();
  const marks = screen.locator(".xterm-find-result-decoration");
  await expect.poll(() => marks.count()).toBeGreaterThanOrEqual(2);
  const selectedMatch = await find.locator("[aria-live]").textContent();
  await expect.poll(async () => (await terminalPixels(screen, 220, 100)).equals(ordinary)).toBe(false);
  const highlighted = await terminalPixels(screen, 220, 100);
  await find.getByRole("textbox").press("Enter");
  await expect(find.locator("[aria-live]")).not.toHaveText(selectedMatch!);
  await expect.poll(async () => (await terminalPixels(screen, 220, 100)).equals(highlighted)).toBe(false);
  await find.getByRole("textbox").press("Escape");
  await expect(find).toBeHidden();
  await expect(marks).toHaveCount(0);

  const rect = (await screen.boundingBox())!;
  await page.mouse.move(rect.x + 2, rect.y + 10);
  await page.mouse.down();
  await page.mouse.move(rect.x + 88, rect.y + 10, { steps: 12 });
  await page.mouse.up();
  await page.keyboard.press(mac ? "Meta+c" : "Control+Shift+c");
  await expect.poll(() => page.evaluate(async () => (await navigator.clipboard.readText()).trim())).toBe("select me");
  expect(await atlasPages(terminal)).not.toHaveLength(0);
});
