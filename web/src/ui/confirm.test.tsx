// @vitest-environment jsdom
// The app's own confirmation (#18014) answers true only for the button that repeats the verb.
import { act } from "react";
import { afterEach, describe, expect, it } from "vitest";
import { t } from "../i18n";
import { askConfirm, openConfirm } from "./confirm";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const dialog = () => document.querySelector<HTMLElement>('[role="dialog"]');
const button = (label: string) => [...(dialog()?.querySelectorAll("button") ?? [])].find((b) => b.textContent?.trim() === label);
const settle = () => act(async () => { await new Promise((r) => setTimeout(r, 0)); });

afterEach(async () => {
  // whatever a test left open answers no
  if (openConfirm()) await act(async () => button(t("common.cancel"))?.click());
});

describe("askConfirm", () => {
  it("shows the question, what it means, Cancel and the verb, and answers true for the verb", async () => {
    let answer: Promise<boolean> | undefined;
    await act(async () => { answer = askConfirm({ title: "Remove task?", message: "It can't be undone.", confirmLabel: "Remove", destructive: true }); });
    await settle();
    expect(dialog()?.getAttribute("aria-modal")).toBe("true");
    expect(dialog()?.textContent).toContain("Remove task?");
    expect(dialog()?.textContent).toContain("It can't be undone.");
    expect(dialog()?.getAttribute("aria-describedby")).toBe(dialog()?.querySelector("[data-confirm-message]")?.id);
    const labels = [...dialog()!.querySelectorAll("[data-dialog-footer] button")].map((b) => b.textContent?.trim());
    expect(labels).toEqual([t("common.cancel"), "Remove"]);
    await act(async () => button("Remove")!.click());
    expect(await answer).toBe(true);
    expect(openConfirm()).toBeNull();
  });

  it("says what it means a step under its 14 px title, as the app's other confirmations do", async () => {
    await act(async () => { void askConfirm({ title: "Remove task?", message: "It can't be undone.", confirmLabel: "Remove" }); });
    await settle();
    const message = dialog()!.querySelector("[data-confirm-message]")!;
    expect(message.classList).toContain("text-meta");
    expect(message.classList).not.toContain("text-sm");
    expect(message.closest("[data-dialog-body]")!.classList).toContain("text-meta");
  });

  it("answers false for Cancel and for Esc", async () => {
    let first: Promise<boolean> | undefined;
    await act(async () => { first = askConfirm({ title: "Delete?", confirmLabel: "Delete" }); });
    await settle();
    await act(async () => button(t("common.cancel"))!.click());
    expect(await first).toBe(false);
    let second: Promise<boolean> | undefined;
    await act(async () => { second = askConfirm({ title: "Delete?", confirmLabel: "Delete" }); });
    await settle();
    await act(async () => { document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })); });
    expect(await second).toBe(false);
  });

  it("asking again while one is open answers the open one false", async () => {
    let first: Promise<boolean> | undefined;
    let second: Promise<boolean> | undefined;
    await act(async () => { first = askConfirm({ title: "One", confirmLabel: "Go" }); });
    await act(async () => { second = askConfirm({ title: "Two", confirmLabel: "Go" }); });
    expect(await first).toBe(false);
    await settle();
    expect(dialog()?.textContent).toContain("Two");
    await act(async () => button("Go")!.click());
    expect(await second).toBe(true);
  });
});
