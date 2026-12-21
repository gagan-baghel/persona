// @vitest-environment jsdom
// The card overlays and the copy confirmation share the modal focus contract: focus enters, Tab stays in a true modal,
// the background is inert, and closing restores both focus and the background.
import { act, useRef, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { uIPlacementScope } from "../lib/ui-placements-wire";
import { CardDisplayPortal, type CardDisplayPortalProps } from "./HtmlCardOverlay";
import { CardDisplayModal } from "./CardDisplayModal";
import { useReplacementFocus } from "./modal-background";
import { CopyDiffDialog } from "../views/settings-v2/layout-workbench/CopyDiffDialog";
import type { CopyScopeDiffPlan } from "../views/settings-v2/layout-workbench/scope-diff";
import type { HtmlDisplayMode } from "../lib/html-runtime/tier-router";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let opener: HTMLButtonElement;

beforeEach(() => {
  // jsdom lays nothing out; make the shared focusable query treat these controls as shown.
  vi.spyOn(Element.prototype, "getClientRects").mockReturnValue([{}] as unknown as DOMRectList);
  opener = document.createElement("button");
  opener.textContent = "open";
  host = document.createElement("div");
  document.body.append(opener, host);
  root = createRoot(host);
  opener.focus();
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  opener.remove();
  vi.restoreAllMocks();
});

function key(key: string, shiftKey = false) {
  const event = new KeyboardEvent("keydown", { key, shiftKey, bubbles: true, cancelable: true });
  act(() => void (document.activeElement ?? document.body).dispatchEvent(event));
  return event;
}

function CardHarness({ portal, initial = "fullscreen" }: { portal: boolean; initial?: HtmlDisplayMode }) {
  const [mode, setMode] = useState<HtmlDisplayMode>(initial);
  const returnTo = useRef(opener);
  useReplacementFocus(mode !== "inline", returnTo);
  if (mode === "inline") return null;
  const body = <><button type="button">body first</button><button type="button">body last</button></>;
  const props: CardDisplayPortalProps = { mode, title: "Preview", onModeChange: setMode, children: body };
  return portal ? <CardDisplayPortal {...props} /> : <CardDisplayModal {...props} />;
}

const cardPanel = () => document.querySelector<HTMLElement>("[data-card-display-modal], [data-card-display-portal]");
const controls = (panel: HTMLElement) => [...panel.querySelectorAll<HTMLButtonElement>("button:not([disabled])")];

function expectTrapAndRestore(panel: HTMLElement) {
  expect(panel.tabIndex).toBe(-1);
  expect(document.activeElement).toBe(panel);
  expect(opener.inert).toBe(true);
  expect(host.inert).toBe(true);
  const list = controls(panel);
  expect(list.length).toBeGreaterThan(1);
  expect(key("Tab").defaultPrevented).toBe(true);
  expect(document.activeElement).toBe(list[0]);
  expect(key("Tab", true).defaultPrevented).toBe(true);
  expect(document.activeElement).toBe(list.at(-1));
  expect(key("Tab").defaultPrevented).toBe(true);
  expect(document.activeElement).toBe(list[0]);
  key("Escape");
  expect(document.activeElement).toBe(opener);
  expect(opener.inert).toBeFalsy();
  expect(host.inert).toBeFalsy();
}

describe.each([false, true])("card overlay modal focus (portal: %s)", (portal) => {
  it("traps fullscreen focus, makes the background inert, and returns focus on Escape", () => {
    act(() => root.render(<CardHarness portal={portal} />));
    const panel = cardPanel()!;
    expect(panel.getAttribute("aria-modal")).toBe("true");
    expectTrapAndRestore(panel);
    expect(cardPanel()).toBeNull();
  });

  it("keeps the companion side panel non-modal while still restoring focus", () => {
    act(() => root.render(<CardHarness portal={portal} initial="side_panel" />));
    const panel = cardPanel()!;
    expect(panel.getAttribute("aria-modal")).toBeNull();
    expect(document.activeElement).toBe(opener);
    expect(opener.inert).toBeFalsy();
    expect(host.inert).toBeFalsy();
    controls(panel)[0].focus();
    expect(key("Tab", true).defaultPrevented).toBe(false);
    key("Escape");
    expect(cardPanel()).toBeNull();
    expect(document.activeElement).toBe(opener);
  });

  it("keeps focus inside when the side panel becomes fullscreen", () => {
    act(() => root.render(<CardHarness portal={portal} initial="side_panel" />));
    const expand = controls(cardPanel()!)[0];
    expand.focus();
    act(() => expand.click());
    const panel = cardPanel()!;
    expect(panel.getAttribute("aria-modal")).toBe("true");
    expect(panel.contains(document.activeElement)).toBe(true);
    key("Escape");
    expect(document.activeElement).toBe(opener);
  });
});

const emptyPlan: CopyScopeDiffPlan = {
  sourceScope: uIPlacementScope("web:regular"),
  targetScope: uIPlacementScope("ios:compact"),
  operations: [],
  counts: { syncable: 0, unsupported: 0, nativeStyle: 0, targetCustomized: 0 },
  items: { syncable: [], unsupported: [], nativeStyle: [], targetCustomized: [] },
  exceedsBatchLimit: false,
};

function CopyHarness() {
  const [open, setOpen] = useState(true);
  return open ? <CopyDiffDialog plan={emptyPlan} busy={false} onConfirm={() => {}} onCancel={() => setOpen(false)} /> : null;
}

describe("CopyDiffDialog modal focus", () => {
  it("traps Tab, makes the background inert, and returns focus on Escape", () => {
    act(() => root.render(<CopyHarness />));
    const panel = document.querySelector<HTMLElement>('[data-testid="uil-copy-diff-dialog"]')!;
    expect(panel.getAttribute("aria-modal")).toBe("true");
    expectTrapAndRestore(panel);
    expect(document.querySelector('[data-testid="uil-copy-diff-dialog"]')).toBeNull();
  });
});
