// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { setPairedToken } from "../../lib/api";
import { loadPages } from "../../lib/lazy-page";
import { Composer, type Outgoing } from "../shell/chat/Composer";

vi.hoisted(() => {
  Object.assign(globalThis, {
    IS_REACT_ACT_ENVIRONMENT: true,
    matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
  });
});

const a = "hub/chat-a";
const b = "hub/chat-b";
const first = `First block: ${"a".repeat(830)}`;
const second = Array.from({ length: 13 }, (_, index) => `Line ${index + 1} of the second block`).join("\n");
const other = `Other chat: ${"b".repeat(840)}`;
const words = "Ordinary draft text";
const pastedMessage = [first, second].join("\n\n");

let host: HTMLDivElement;
let root: Root;
let onSend: ReturnType<typeof vi.fn<(message: Outgoing) => Promise<boolean>>>;

beforeEach(async () => {
  localStorage.clear();
  setPairedToken("pasted-draft-owner");
  host = document.body.appendChild(document.createElement("div"));
  root = createRoot(host);
  onSend = vi.fn<(message: Outgoing) => Promise<boolean>>(async () => true);
  await loadPages();
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const mount = (draftKey: string, carryDraft = false) =>
  act(async () => root.render(<Composer draftKey={draftKey} carryDraft={carryDraft} placeholder="" onSend={onSend} />));
const field = () => host.querySelector("textarea")!;
const chips = () => [...host.querySelectorAll<HTMLButtonElement>("[data-pasted-chip] button[aria-haspopup]")];
const card = () => document.querySelector("[data-pasted-popover]");
const click = (button: Element) => act(() => void button.dispatchEvent(new MouseEvent("click", { bubbles: true, detail: 1 })));

async function paste(text: string) {
  const event = new Event("paste", { bubbles: true, cancelable: true });
  Object.defineProperty(event, "clipboardData", { value: { files: [], getData: () => text } });
  await act(async () => void field().dispatchEvent(event));
  expect(event.defaultPrevented).toBe(true);
}

function type(text: string) {
  act(() => {
    const box = field();
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(box, text);
    box.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

function expectCards(...texts: string[]) {
  const buttons = chips();
  expect(buttons).toHaveLength(texts.length);
  texts.forEach((text, index) => {
    click(buttons[index]);
    expect(card()?.querySelector("[data-pasted-text]")?.textContent).toBe(text);
    click(buttons[index]);
  });
}

const send = () => act(async () => {
  host.querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-composer.send")}"]`)!.click();
});

function deferSend() {
  let finish!: (ok: boolean) => void;
  onSend.mockImplementationOnce(() => new Promise<boolean>((resolve) => { finish = resolve; }));
  return (ok: boolean) => act(async () => finish(ok));
}

it("keeps conversations isolated and sends both cards exactly once in order", async () => {
  await mount(a);
  await paste(first);
  await paste(second);
  await mount(b);
  expectCards();
  await paste(other);
  await mount(a);
  expectCards(first, second);
  await send();
  expect(onSend).toHaveBeenCalledExactlyOnceWith({ text: pastedMessage, images: [] });
  expectCards();
  await mount(b);
  expectCards(other);
});

it("keeps pending cards with their exact contents when the composer remounts", async () => {
  await mount(a);
  await paste(first);
  await paste(second);
  act(() => root.unmount());
  root = createRoot(host);
  await mount(a);
  expectCards(first, second);
  expect(field().value).toBe("");
});

it("restores refused cards before newer pastes and sends them once on retry", async () => {
  const finish = deferSend();
  await mount(a);
  await paste(first);
  await paste(second);
  await send();
  expectCards();
  await paste(other);
  await finish(false);
  expectCards(first, second, other);
  expect(field().value).toBe("");
  await send();
  expect(onSend.mock.calls).toEqual([
    [{ text: pastedMessage, images: [] }],
    [{ text: [first, second, other].join("\n\n"), images: [] }],
  ]);
  expectCards();
});

it.each(["switching conversations", "unmounting"])("restores cards and only the typed draft after %s during a refusal", async (action) => {
  const finish = deferSend();
  await mount(a);
  type(words);
  await paste(first);
  await paste(second);
  await send();
  expectCards();
  if (action === "switching conversations") {
    await mount(b);
    await paste(other);
  } else {
    act(() => root.unmount());
    root = createRoot(host);
  }
  await finish(false);
  if (action === "switching conversations") {
    expectCards(other);
    expect(field().value).toBe("");
  }
  await mount(a);
  expectCards(first, second);
  expect(field().value).toBe(words);
  await send();
  expect(onSend.mock.calls).toEqual([
    [{ text: `${pastedMessage}\n\n${words}`, images: [] }],
    [{ text: `${pastedMessage}\n\n${words}`, images: [] }],
  ]);
  expectCards();
});

it("carries a pasted-only draft when its conversation is re-addressed", async () => {
  await mount(a);
  await paste(first);
  expect(field().value).toBe("");
  await mount(b, true);
  expectCards(first);
  await mount(a);
  expectCards();
  await mount(b);
  expectCards(first);
});

it("keeps expanded text inline and removed cards absent across conversation switches", async () => {
  await mount(a);
  await paste(first);
  await paste(second);
  click(chips()[0]);
  click(card()!.querySelector("[data-pasted-expand]")!);
  expect(field().value).toBe(first);
  expectCards(second);
  click(host.querySelector(`button[aria-label="${t("chat-composeroverlays.pasted_remove")}"]`)!);
  expectCards();
  await mount(b);
  expectCards();
  await mount(a);
  expectCards();
  expect(field().value).toBe(first);
});
