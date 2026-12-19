// @vitest-environment jsdom
// A pasted block's chip (2026-12-02): its whole text opens in a scrollable card above it, from a resting pointer or a
// click, never unfolded inside the composer; Expand into the box, Escape and the focus leaving close the card.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { ComposerOverlay } from "./ComposerOverlays";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const TEXT = Array.from({ length: 40 }, (_, i) => `Line ${i + 1} of the pasted example.`).join("\n");

let host: HTMLDivElement;
let root: Root;
let onExpand: ReturnType<typeof vi.fn<(id: string, text: string) => void>>;
let onRemove: ReturnType<typeof vi.fn<(id: string) => void>>;
beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  onExpand = vi.fn<(id: string, text: string) => void>();
  onRemove = vi.fn<(id: string) => void>();
  act(() => root.render(<ComposerOverlay pastedBlocks={[{ id: "p1", text: TEXT }]} onRemove={onRemove} onExpand={onExpand} />));
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
});

const chip = () => host.querySelector<HTMLButtonElement>("[data-pasted-chip] button[aria-haspopup]")!;
const card = () => document.querySelector<HTMLElement>("[data-pasted-popover]");
const pointerClick = (el: Element) => act(() => void el.dispatchEvent(new MouseEvent("click", { bubbles: true, detail: 1 })));
const pointer = (el: Element, type: string) =>
  act(() => void el.dispatchEvent(new PointerEvent(type, { bubbles: true, pointerType: "mouse", relatedTarget: document.body })));

describe("pasted text chip", () => {
  it("opens the whole text in a card on a click, not inside the composer", () => {
    expect(chip().textContent).toContain(t("chat-composeroverlays.pasted_chip", { count: TEXT.length }));
    expect(card()).toBeNull();
    expect(host.querySelector("pre")).toBeNull();
    pointerClick(chip());
    expect(chip().getAttribute("aria-expanded")).toBe("true");
    expect(card()!.getAttribute("role")).toBe("dialog");
    expect(card()!.querySelector("[data-pasted-text]")!.textContent).toBe(TEXT); // all 40 lines, to scroll through
    expect(card()!.textContent).toContain(t("chat-composeroverlays.pasted_stats", { lines: 40, chars: TEXT.length }));
    expect(host.contains(card())).toBe(false); // a card over the page, outside the composer's flow
    pointerClick(chip());
    expect(card()).toBeNull();
  });

  it("Expand into the box hands the text over and closes the card", () => {
    pointerClick(chip());
    act(() => card()!.querySelector<HTMLButtonElement>("[data-pasted-expand]")!.click());
    expect(onExpand).toHaveBeenCalledWith("p1", TEXT);
    expect(card()).toBeNull();
  });

  it("opens on a resting mouse pointer and closes once it has left the chip and the card", async () => {
    vi.useFakeTimers();
    pointer(chip(), "pointerover");
    await act(async () => { await vi.advanceTimersByTimeAsync(200); });
    expect(card()).not.toBeNull();
    pointer(chip(), "pointerout");
    pointer(card()!, "pointerover");
    await act(async () => { await vi.advanceTimersByTimeAsync(400); });
    expect(card()).not.toBeNull();
    pointer(card()!, "pointerout");
    await act(async () => { await vi.advanceTimersByTimeAsync(400); });
    expect(card()).toBeNull();
  });

  it("from the keyboard the text takes the focus; Escape gives it back to the chip, and the focus leaving closes it", () => {
    act(() => chip().click()); // detail 0: Enter or Space
    expect(document.activeElement).toBe(card()!.querySelector("[data-pasted-text]"));
    act(() => void window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));
    expect(card()).toBeNull();
    expect(document.activeElement).toBe(chip());
    act(() => chip().click());
    const elsewhere = document.body.appendChild(document.createElement("button"));
    act(() => elsewhere.focus());
    expect(card()).toBeNull();
    elsewhere.remove();
  });

  it("× still removes the block", () => {
    act(() => host.querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-composeroverlays.pasted_remove")}"]`)!.click());
    expect(onRemove).toHaveBeenCalledWith("p1");
  });
});
