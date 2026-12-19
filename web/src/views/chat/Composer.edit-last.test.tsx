// @vitest-environment jsdom
// ↑ and Esc Esc in an empty desktop composer open the last editable message in place (#4503, #18238):
// the composer stays empty without touching any draft, and falls back to send history when edit-last is unavailable.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { addQuote, sendDraft, setQuotes } from "../../lib/drafts";
import { setComposerImages } from "../../lib/composer-images";
import { recordSent } from "../../lib/send-history";
import { Composer, type Outgoing } from "../shell/chat/Composer";

vi.mock("../../ui/atoms", async (orig) => ({ ...(await orig<typeof import("../../ui/atoms")>()), toast: vi.fn() }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const KEY = "hub/edit";

let host: HTMLDivElement;
let root: Root;
const onSend = vi.fn<(m: Outgoing) => Promise<boolean>>();
const started = vi.fn();

function Harness(props: Partial<React.ComponentProps<typeof Composer>> & { offered?: boolean }) {
  const { offered = true, ...rest } = props;
  return <Composer draftKey={KEY} placeholder="" onSend={onSend} onEditLastMessage={offered ? started : undefined} {...rest} />;
}

const mount = (props: React.ComponentProps<typeof Harness> = {}) => act(() => root.render(<Harness {...props} />));
const box = () => host.querySelector("textarea")!;
const press = (k: string, extra: KeyboardEventInit = {}) => act(() => void box().dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, cancelable: true, ...extra })));
const typeInto = (text: string) =>
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(box(), text);
    box().dispatchEvent(new Event("input", { bubbles: true }));
  });

beforeEach(() => {
  localStorage.clear();
  setQuotes(KEY, []);
  onSend.mockReset().mockResolvedValue(true);
  started.mockReset();
  // a precise pointer: the #2434 history is on (it is off on touch screens)
  vi.stubGlobal("matchMedia", (q: string) => ({ matches: q.includes("fine"), addEventListener() {}, removeEventListener() {} }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  setComposerImages(KEY, []);
  host.remove();
  vi.unstubAllGlobals();
});

describe("↑ and Esc Esc in an empty box", () => {
  it("opens in-place editing of the last message without putting text into the composer", () => {
    mount();
    press("ArrowUp");
    expect(started).toHaveBeenCalledTimes(1);
    expect(box().value).toBe("");
    expect(onSend).not.toHaveBeenCalled();
  });

  it("opens in-place editing on Esc Esc while the box is empty", () => {
    mount();
    press("Escape");
    expect(started).not.toHaveBeenCalled();
    press("Escape");
    expect(started).toHaveBeenCalledTimes(1);
    expect(box().value).toBe("");
  });

  it("recalls the sent history as before where Edit last message is not on offer", () => {
    recordSent(KEY, "sent earlier", localStorage, 1);
    mount({ offered: false });
    press("ArrowUp");
    expect(started).not.toHaveBeenCalled();
    expect(box().value).toBe("sent earlier");
  });

  it.each([
    ["working", { working: true }],
    ["waiting on a card", { needsYou: true }],
    ["disabled", { disabled: true }],
    ["blocked", { blocked: { label: "Not ready" } }],
    ["a rewind running", { loadingDraft: true }],
  ] as const)("is the history's while the session is %s", (_, props) => {
    mount(props);
    press("ArrowUp");
    expect(started).not.toHaveBeenCalled();
  });

  it("keeps its old job while the box holds anything", () => {
    mount();
    typeInto("half typed");
    press("ArrowUp");
    typeInto(" ");
    press("ArrowUp");
    typeInto("");
    act(() => void addQuote(KEY, { text: "a quote" }));
    press("ArrowUp");
    expect(started).not.toHaveBeenCalled();
    act(() => setQuotes(KEY, []));
    act(() => void sendDraft(KEY, { type: "image", image: { name: "a.png", mime: "image/png", data: btoa("png") } }));
    press("ArrowUp");
    expect(started).not.toHaveBeenCalled();
  });

  it.each([
    ["Shift", { shiftKey: true }], ["Ctrl", { ctrlKey: true }], ["Alt", { altKey: true }], ["⌘", { metaKey: true }],
    ["a held-down repeat", { repeat: true }], ["an input method composing", { isComposing: true }], ["keyCode 229", { keyCode: 229 }],
  ] as const)("is not taken with %s", (_, extra) => {
    mount();
    press("ArrowUp", extra);
    expect(started).not.toHaveBeenCalled();
    expect(box().value).toBe("");
  });

  it("is not taken while the Ctrl+R search or a dialog is open", async () => {
    mount();
    await act(async () => { box().dispatchEvent(new KeyboardEvent("keydown", { key: "r", ctrlKey: true, bubbles: true, cancelable: true })); });
    expect(host.querySelector('[role="listbox"], [role="dialog"], input')).not.toBeNull();
    press("ArrowUp");
    expect(started).not.toHaveBeenCalled();
    act(() => root.unmount());
    root = createRoot(host);
    const dialog = document.body.appendChild(Object.assign(document.createElement("div"), { role: "dialog" }));
    dialog.setAttribute("role", "dialog");
    try {
      mount();
      press("ArrowUp");
      expect(started).not.toHaveBeenCalled();
    } finally {
      dialog.remove();
    }
  });
});
