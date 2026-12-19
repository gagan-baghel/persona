// @vitest-environment jsdom
// Pictures about to be sent open full size (#26852, #26878): the chat's viewer at the one clicked, the tray's other
// pictures a ← / → away, files and pictures still being prepared left out; Esc closes the viewer and nothing under it.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../i18n";
import { ViewableAttachmentTray } from "./ViewableAttachmentTray";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  // the viewer measures its stage; jsdom has no ResizeObserver
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

const opener = (name: string) => document.querySelector<HTMLButtonElement>(`button[aria-label="${t("ui-viewableattachmenttray.open", { name })}"]`);
const viewer = () => document.querySelector<HTMLElement>("[role=dialog][data-viewer-backdrop]");
const key = (k: string) => act(async () => void document.activeElement!.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true })));
const settle = () => act(async () => { await vi.dynamicImportSettled(); for (let i = 0; i < 6; i++) await Promise.resolve(); });

const tray = [
  { id: "a", name: "first.png", url: "blob:first", mime: "image/png" },
  { id: "f", name: "notes.txt" },
  { id: "p", name: "coming.png", url: "blob:coming", preparing: true },
  { id: "b", name: "second.png", url: "blob:second", mime: "image/png" },
];

describe("ViewableAttachmentTray", () => {
  it("opens the clicked picture among the tray's pictures only, and Esc closes just the viewer", async () => {
    const onRemove = vi.fn();
    // what a dialog under the tray hears: its Esc listens on window, after the viewer's capture
    const outer = vi.fn((e: KeyboardEvent) => e.key);
    addEventListener("keydown", outer);
    try {
      act(() => root.render(<ViewableAttachmentTray attachments={tray} onRemove={onRemove} />));
      expect(opener("notes.txt")).toBeNull();
      expect(opener("coming.png")).toBeNull();

      await act(async () => opener("second.png")!.click());
      await settle();
      expect(viewer()?.getAttribute("aria-label")).toBe("second.png 2 / 2");
      expect(viewer()!.querySelector('img[src="blob:second"]')).not.toBeNull();
      expect(viewer()!.querySelector(`button[aria-label="${t("chat-imageviewer.open_in_new_tab")}"]`)).not.toBeNull();
      // nothing to mark up: the tray is what is sent
      expect([...viewer()!.querySelectorAll("button")].some((b) => b.textContent?.trim() === t("chat-imageviewer.edit"))).toBe(false);

      await key("ArrowLeft");
      expect(viewer()?.getAttribute("aria-label")).toBe("first.png 1 / 2");
      await key("Escape");
      expect(viewer()).toBeNull();
      expect(outer.mock.results.map((r) => r.value)).not.toContain("Escape");

      act(() => document.querySelector<HTMLButtonElement>(`button[aria-label="${t("ui-attachmenttray.remove", { name: "first.png" })}"]`)!.click());
      expect(onRemove).toHaveBeenCalledWith("a");
    } finally {
      removeEventListener("keydown", outer);
    }
  });

  it("closes the viewer when its picture leaves the tray", async () => {
    act(() => root.render(<ViewableAttachmentTray attachments={tray} />));
    await act(async () => opener("first.png")!.click());
    await settle();
    expect(viewer()).not.toBeNull();
    act(() => root.render(<ViewableAttachmentTray attachments={tray.filter((a) => a.id !== "a")} />));
    expect(viewer()).toBeNull();
  });
});
