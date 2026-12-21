// @vitest-environment jsdom
// Settings › General › Basics & navigation › Subscription limits opens the usage side panel (#19348); it shares
// the same right-hand SidePanel as the sidebar's usage strip, so Escape, close, and overlay stacking behave identically.
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { closePanel } from "../../lib/panel";
import type { UsageAccount } from "../../lib/usage-windows";
import { useEscapeClose } from "../../ui/overlay";
import { SidePanel } from "../shell/overlays/SidePanel";
import { UsageSettingsRow } from "./UsageSettingsRow";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const H = 3600_000;
const account: UsageAccount = {
  id: "codex-a",
  provider: "codex",
  name: "Codex Pro",
  sampled_at: new Date(Date.now() - 60_000).toISOString(),
  windows: [{ label: "5h", window_minutes: 300, used_percent: 10, resets_at: new Date(Date.now() + 3 * H).toISOString() }],
};

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (url) =>
    String(url).includes("/usage/windows") ? Response.json({ accounts: [account] }) : Response.json({}));
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => root.render(<><UsageSettingsRow /><SidePanel /></>));
});

afterEach(async () => {
  await act(async () => closePanel());
  await act(async () => root.unmount());
  host.remove();
  vi.restoreAllMocks();
});

const panel = () => document.querySelector<HTMLElement>("[data-usage-panel]");
// Close by its name: the header also carries the expand control beside it (#26198).
const closeButton = () => panel()!.querySelector<HTMLButtonElement>(`header button[aria-label="${t("sidepanel.close")}"]`)!;
const button = () => host.querySelector<HTMLButtonElement>("button")!;
const pressEscape = (target: EventTarget) => act(async () => {
  target.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
});
async function openIt() {
  button().focus();
  await act(async () => button().click());
  // The first open loads the usage panel's lazy chunk, which under a busy parallel run can take more than waitFor's 1 s.
  await vi.waitFor(() => expect(panel()).not.toBeNull(), { timeout: 5000 });
  await act(async () => {});
}

describe("the usage side panel opened from Settings", () => {
  it("opens on click and closes on Escape from inside the panel, restoring focus", async () => {
    await openIt();
    expect(button().getAttribute("aria-expanded")).toBe("true");
    const closeBtn = closeButton();
    closeBtn.focus();
    await pressEscape(closeBtn);
    expect(panel()).toBeNull();
    expect(button().getAttribute("aria-expanded")).toBe("false");
    expect(document.activeElement).toBe(button());
  });

  it("leaves Escape to an overlay opened above it, then closes on the next one", async () => {
    await openIt();
    function Above() {
      const [open, setOpen] = useState(true);
      useEscapeClose(open, () => setOpen(false));
      return open ? <div role="dialog" data-above /> : null;
    }
    const other = document.createElement("div");
    document.body.appendChild(other);
    const otherRoot = createRoot(other);
    try {
      await act(async () => otherRoot.render(<Above />));
      const target = panel()!.querySelector<HTMLButtonElement>("button")!;
      target.focus();
      await pressEscape(target);
      expect(other.querySelector("[data-above]")).toBeNull();
      expect(panel()).not.toBeNull();
      await pressEscape(target);
      expect(panel()).toBeNull();
    } finally {
      await act(async () => otherRoot.unmount());
      other.remove();
    }
  });

  it("stays open on clicks inside it or on the button, closes via its close button, and reopens cleanly", async () => {
    await openIt();
    await act(async () => {
      panel()!.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true }));
    });
    expect(panel()).not.toBeNull();
    await act(async () => button().click());
    expect(panel()).not.toBeNull();
    const closeBtn = closeButton();
    await act(async () => closeBtn.click());
    expect(panel()).toBeNull();
    await openIt();
    expect(panel()).not.toBeNull();
  });
});
