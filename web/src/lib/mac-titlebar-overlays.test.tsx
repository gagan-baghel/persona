// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../i18n";
import { placeMenu, placeSubmenu } from "../ui/overlay";
import { computeUsagePopoverLayout, UsagePopover } from "../views/UsagePopover";
import { currentMacTitlebarInset, MAC_TITLEBAR_PX, macTitlebarInset } from "./mac-chrome";
import type { UsageAccount } from "./usage-windows";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// Under the macOS unified titlebar the window's top 44 px is the traffic lights' strip and Electron's drag region:
// an overlay whose top edge reaches it has its header covered, and its buttons there drag the window instead of
// taking the click. Every overlay keeps its top edge below that strip and scrolls what does not fit.

const NOW = new Date(2026, 10, 5, 10, 0, 0).getTime();
const VH = 900;

const windowed = () =>
  vi.stubGlobal("window", Object.assign(window, {
    personaDesktop: {
      windowChrome: () => ({ unifiedTitlebar: true, fullScreen: false, focused: true }),
      onWindowChromeChange: () => () => {},
    },
  }));

const account = (id: string): UsageAccount => ({
  id,
  provider: "codex",
  name: `Account ${id}`,
  sampled_at: new Date(NOW - 12_000).toISOString(),
  windows: [
    { label: "5h", window_minutes: 300, used_percent: 10, resets_at: new Date(NOW + 3 * 3600_000).toISOString() },
    { label: "7d", window_minutes: 10080, used_percent: 20, resets_at: new Date(NOW + 51 * 3600_000).toISOString() },
  ],
});

/** The popover's top edge: it is placed by `bottom`, and never taller than its scroll area's max height. */
const popoverTop = (layout: { bottom: number; availH: number }) => VH - layout.bottom - layout.availH;

describe("overlays keep below the macOS titlebar", () => {
  afterEach(() => {
    delete (window as { personaDesktop?: unknown }).personaDesktop;
    vi.unstubAllGlobals();
  });

  it("insets only while windowed under the unified titlebar", () => {
    expect(macTitlebarInset("windowed")).toBe(MAC_TITLEBAR_PX);
    expect(macTitlebarInset("fullscreen")).toBe(0);
    expect(macTitlebarInset(undefined)).toBe(0);
    expect(currentMacTitlebarInset()).toBe(0);
    windowed();
    expect(currentMacTitlebarInset()).toBe(MAC_TITLEBAR_PX);
  });

  it("keeps a tall usage popover anchored at the sidebar's foot below the titlebar, in every view", () => {
    const anchorRect = { left: 8, top: 850, bottom: 890, right: 292, width: 284 };
    const base = { naturalHeight: 4000, cardHeights: [1400, 1400, 1200], spanHeight: 120, viewportWidth: 1440, viewportHeight: VH, anchorRect, providerCount: 3 };
    for (const extra of [{}, { fitAnchor: true }, { viewMode: "table" as const, tableColCount: 3 }]) {
      // the bug: with nothing reserved, the top edge sits 16 px from the window's top, inside the titlebar
      expect(popoverTop(computeUsagePopoverLayout({ ...base, ...extra }))).toBeLessThan(MAC_TITLEBAR_PX);
      const layout = computeUsagePopoverLayout({ ...base, ...extra, topInset: MAC_TITLEBAR_PX });
      expect(popoverTop(layout)).toBeGreaterThanOrEqual(MAC_TITLEBAR_PX);
      expect(layout.bottom).toBe(VH - anchorRect.top + 8); // still directly above its trigger
    }
    // no anchor (or too little room above it): the window minus the titlebar and the bottom edge
    const free = computeUsagePopoverLayout({ ...base, anchorRect: null, topInset: MAC_TITLEBAR_PX });
    expect(popoverTop(free)).toBeGreaterThanOrEqual(MAC_TITLEBAR_PX);
  });

  describe("the rendered usage popover", () => {
    let host: HTMLDivElement;
    let root: Root;
    beforeEach(async () => {
      await initI18n("en");
      vi.stubGlobal("innerHeight", VH);
      vi.stubGlobal("innerWidth", 1440);
      host = document.createElement("div");
      document.body.append(host);
      root = createRoot(host);
    });
    afterEach(() => {
      act(() => root.unmount());
      host.remove();
    });

    const render = () => {
      const anchor = document.createElement("button");
      anchor.getBoundingClientRect = () => ({ left: 8, top: 850, right: 292, bottom: 890, width: 284, height: 40, x: 8, y: 850, toJSON() {} }) as DOMRect;
      document.body.append(anchor);
      act(() => root.render(<UsagePopover accounts={[account("a"), account("b")]} anchor={anchor} fitAnchor now={NOW} refreshable={false} />));
      const popover = document.querySelector<HTMLElement>("[data-usage-popover]")!;
      const scroll = popover.querySelector<HTMLElement>("[data-usage-scroll]")!;
      anchor.remove();
      return VH - parseFloat(popover.style.bottom) - parseFloat(scroll.style.maxHeight);
    };

    it("puts its header, with the close button, below the traffic lights while windowed", () => {
      windowed();
      expect(render()).toBeGreaterThanOrEqual(MAC_TITLEBAR_PX);
    });

    it("keeps its usual reach in a browser", () => {
      expect(render()).toBe(16);
    });
  });

  it("keeps menus and submenus below the titlebar and lets a tall one scroll", () => {
    const near = { left: 20, right: 120, top: 30, bottom: 50 };
    const o = { width: 240, align: "left" as const, screenW: 1440, screenH: VH, ceiling: MAC_TITLEBAR_PX };
    // opening upwards from a control near the top: moved down, not into the strip
    expect(placeMenu(near, 200, { ...o, side: "top" }).top).toBeGreaterThanOrEqual(MAC_TITLEBAR_PX);
    // taller than the room under the titlebar: held to it
    const tall = placeMenu({ left: 20, right: 120, top: 400, bottom: 420 }, 2000, { ...o, side: "bottom" });
    expect(tall.top).toBeGreaterThanOrEqual(MAC_TITLEBAR_PX);
    expect(tall.top + tall.maxHeight!).toBeLessThanOrEqual(VH - 8);
    const beside = placeMenu({ left: 20, right: 120, top: 600, bottom: 620 }, 2000, { ...o, side: "bottom", beside: true });
    expect(beside.top).toBeGreaterThanOrEqual(MAC_TITLEBAR_PX);
    const sub = placeSubmenu(near, 2000, { width: 240, screenW: 1440, screenH: VH, ceiling: MAC_TITLEBAR_PX });
    expect(sub.top).toBeGreaterThanOrEqual(MAC_TITLEBAR_PX);
    expect(sub.top + sub.maxHeight!).toBeLessThanOrEqual(VH - 8);
    // the ceiling comes from the window's chrome when the caller does not pass one
    const { ceiling: _ceiling, ...auto } = o;
    expect(placeMenu(near, 200, { ...auto, side: "top" }).top).toBe(8);
    windowed();
    expect(placeMenu(near, 200, { ...auto, side: "top" }).top).toBeGreaterThanOrEqual(MAC_TITLEBAR_PX);
  });

  it("makes overlays no-drag and reserves the strip in the stylesheet", () => {
    const css = readFileSync(resolve(__dirname, "../styles.css"), "utf8");
    const windowedRoot = ':root:has(:is([data-app-shell], [data-admin-shell])[data-mac-chrome="windowed"])';
    expect(css).toContain(`${windowedRoot} {\n  --mac-titlebar-inset: ${MAC_TITLEBAR_PX}px;\n}`);
    const noDrag = css.slice(css.indexOf(`${windowedRoot} :is(`));
    const selector = noDrag.slice(0, noDrag.indexOf("{"));
    for (const overlay of ['[role="dialog"]', '[role="alertdialog"]', '[role="menu"]', '[role="listbox"]', '[data-menu]', "[data-usage-popover]"]) expect(selector).toContain(overlay);
    expect(noDrag.slice(noDrag.indexOf("{"), noDrag.indexOf("}"))).toMatch(/-webkit-app-region: no-drag;\s+app-region: no-drag;/);
    // the strip the overlays keep clear of is the sidebar's drag strip
    expect(css).toMatch(new RegExp(`\\[data-sidebar-root\\]::before,[\\s\\S]{0,200}height: ${MAC_TITLEBAR_PX}px;\\s+-webkit-app-region: drag;`));
    // centred dialogs and the palette start below it on a short window
    const atoms = readFileSync(resolve(__dirname, "../ui/atoms.tsx"), "utf8");
    const palette = readFileSync(resolve(__dirname, "../views/shell/overlays/Palette.tsx"), "utf8");
    expect(atoms).toContain("pt-[max(12vh,calc(var(--mac-titlebar-inset)+(--spacing(2))))]");
    expect(palette).toContain("pt-[max(14vh,calc(var(--mac-titlebar-inset)+(--spacing(2))))]");
  });
});
