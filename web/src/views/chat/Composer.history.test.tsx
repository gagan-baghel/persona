// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { addComposerPasted, getComposerPasted, removeComposerPasted } from "../../lib/composer-pasted";
import { recordSent } from "../../lib/send-history";
import { sendDraft } from "../../lib/drafts";
import { Composer, type Outgoing } from "../shell/chat/Composer";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const key = "hub/history";
const sent = "A message already sent";
const onSend = vi.fn<(message: Outgoing) => Promise<boolean>>();
const interrupt = vi.fn();
let host: HTMLDivElement;
let root: Root;

const onWindowKey = (event: KeyboardEvent) => {
  if (event.key === "Escape" && !event.defaultPrevented) interrupt();
};
const mount = (props: Partial<React.ComponentProps<typeof Composer>> = {}) =>
  act(() => root.render(<Composer draftKey={key} placeholder="" working onSend={onSend} onEditLastMessage={vi.fn()} {...props} />));
const field = () => host.querySelector("textarea")!;
const clear = () => host.querySelector<HTMLButtonElement>(`button[aria-label="${t("composer.recall_clear")}"]`);
const indication = () => clear()?.previousElementSibling?.textContent;
const position = (i: number, count: number) => `${t("composer.history_list")} · ${i}/${count}`;
const send = () => host.querySelector<HTMLButtonElement>('[data-testid="composer-send"]')!;
const saved = (draftKey = key) => localStorage.getItem(`draft:${draftKey}`);
const press = (key: string, extra: KeyboardEventInit = {}) =>
  act(() => void field().dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...extra })));
const type = (text: string) => act(() => {
  Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(field(), text);
  field().dispatchEvent(new Event("input", { bubbles: true }));
});
const autosave = () => act(() => vi.advanceTimersByTime(300));

beforeEach(() => {
  localStorage.clear();
  recordSent(key, "Older sent message", localStorage, 1);
  recordSent(key, sent, localStorage, 2);
  vi.stubGlobal("matchMedia", (q: string) => ({ matches: q.includes("fine"), addEventListener() {}, removeEventListener() {} }));
  vi.useFakeTimers();
  onSend.mockReset().mockResolvedValue(true);
  interrupt.mockClear();
  addEventListener("keydown", onWindowKey);
  host = document.body.appendChild(document.createElement("div"));
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  removeEventListener("keydown", onWindowKey);
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("composer sent history", () => {
  it("labels an untouched ArrowUp recall and walks back to empty without an input title", () => {
    mount();
    act(() => field().focus());
    expect(field().hasAttribute("title")).toBe(false);
    expect(clear()).toBeNull();
    press("ArrowUp");
    expect(field().value).toBe(sent);
    expect(field().selectionStart).toBe(sent.length);
    expect(indication()).toBe(position(1, 2));
    expect(field().hasAttribute("title")).toBe(false);
    expect(send().disabled).toBe(false);
    press("ArrowUp");
    expect(field().value).toBe("Older sent message");
    expect(indication()).toBe(position(2, 2));
    press("ArrowDown");
    press("ArrowDown");
    expect(field().value).toBe("");
    expect(clear()).toBeNull();
    expect(send().disabled).toBe(true);
  });

  it("consumes Escape including a held repeat, and the clear button restores focus without interrupting", () => {
    mount();
    press("ArrowUp");
    press("Escape");
    press("Escape", { repeat: true });
    expect(interrupt).not.toHaveBeenCalled();
    expect(field().value).toBe("");
    expect(clear()).toBeNull();

    press("ArrowUp");
    act(() => clear()!.click());
    expect(field().value).toBe("");
    expect(document.activeElement).toBe(field());
    expect(interrupt).not.toHaveBeenCalled();
    expect(onSend).not.toHaveBeenCalled();

    press("Escape");
    expect(interrupt).toHaveBeenCalledOnce();
  });

  it("skips saving a recall while carrying an unsent pasted card to a new draft key", async () => {
    mount();
    press("ArrowUp");
    await act(async () => { addComposerPasted(key, "Pasted notes"); });
    autosave();
    act(() => dispatchEvent(new Event("pagehide")));
    expect(saved()).toBeNull();
    mount({ draftKey: "hub/other", carryDraft: true });
    autosave();
    expect(saved()).toBeNull();
    expect(saved("hub/other")).toBeNull();
    expect(field().value).toBe("");
    expect(clear()).toBeNull();
    expect(getComposerPasted(key)).toHaveLength(0);
    await act(async () => send().click());
    expect(onSend).toHaveBeenCalledExactlyOnceWith({ text: "Pasted notes", images: [] });
  });

  it("saves after a real edit, even if the user types back to the original text", () => {
    mount();
    press("ArrowUp");
    type(sent + " with my change");
    expect(clear()).toBeNull();
    autosave();
    expect(saved()).toBe(sent + " with my change");
    type(sent);
    autosave();
    expect(saved()).toBe(sent);
    expect(clear()).toBeNull();
    expect(field().hasAttribute("title")).toBe(false);
  });

  it.each([true, false])("handles a late send result (%s) while showing older history", async (accepted) => {
    let finish!: (result: boolean) => void;
    onSend.mockImplementationOnce(() => new Promise((resolve) => { finish = resolve; }));
    mount();
    act(() => field().focus());
    type("A new message");
    await act(async () => { addComposerPasted(key, "Pasted notes"); });
    press("Enter");
    expect(onSend).toHaveBeenCalledExactlyOnceWith({ text: "Pasted notes\n\nA new message", images: [] });
    expect(field().value).toBe("");
    expect(document.activeElement).toBe(field());
    press("ArrowUp");
    expect(field().value).toBe(sent);
    await act(async () => finish(accepted));
    autosave();
    expect(field().value).toBe(accepted ? sent : "A new message");
    expect(Boolean(clear())).toBe(accepted);
    expect(saved()).toBe(accepted ? null : "A new message");
    const cards = getComposerPasted(key);
    expect(cards.map((card) => card.text)).toEqual(accepted ? [] : ["Pasted notes"]);
    if (cards.length) act(() => removeComposerPasted(key, cards[0].id));
  });

  it("resaves the same text when a send is refused immediately", async () => {
    onSend.mockResolvedValueOnce(false);
    mount();
    type("A new message");
    autosave();
    await act(async () => send().click());
    expect(field().value).toBe("A new message");
    autosave();
    expect(saved()).toBe("A new message");
  });

  it("restores an unsent message from an earlier composer without mixing in the recall", () => {
    mount();
    press("ArrowUp");
    act(() => void sendDraft(key, { type: "unsent", text: "Please try again" }));
    expect(field().value).toBe("Please try again");
    expect(clear()).toBeNull();
    autosave();
    expect(saved()).toBe("Please try again");
  });
});
