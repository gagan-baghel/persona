// @vitest-environment jsdom
// `/model` and `/permissions` alone open their pickers from the send buttons too, not only from Enter: a touch screen's
// return is a new line, so the round Send (and the full editor's) is how a phone sends them (#11442).
import { act, type ComponentProps } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { addFiles, getComposerFiles, removeFile } from "../../lib/composer-files";
import { addQuote, getQuotes, setQuotes } from "../../lib/drafts";
import { loadPages } from "../../lib/lazy-page";
import { onModelPicker } from "../../lib/model-switch";
import { onPermissionPicker } from "../../lib/permissions-command";
import { Composer, type Outgoing } from "../shell/chat/Composer";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const KEY = "commands";
let fine = true;
let phone = false;
let host: HTMLDivElement;
let root: Root;
const cleanups: (() => void)[] = [];
const scroll = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "scrollHeight");

beforeAll(async () => {
  Element.prototype.scrollIntoView ??= () => {};
  await loadPages();
});

beforeEach(() => {
  fine = true;
  phone = false;
  localStorage.clear();
  // jsdom lays nothing out: a line per "\n", 24px each, so a long draft offers the phone's full editor
  Object.defineProperty(HTMLTextAreaElement.prototype, "scrollHeight", {
    configurable: true,
    get(this: HTMLTextAreaElement) { return this.value.split("\n").length * 24; },
  });
  // lib/viewport.ts keeps one list per query, so the switches are read live
  vi.stubGlobal("matchMedia", (q: string) => ({
    media: q,
    get matches() { return q.includes("max-width: 639px") ? phone : q.includes("fine") && fine; },
    addEventListener() {},
    removeEventListener() {},
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  cleanups.splice(0).forEach((off) => off());
  if (scroll) Object.defineProperty(HTMLTextAreaElement.prototype, "scrollHeight", scroll);
  else delete (HTMLTextAreaElement.prototype as { scrollHeight?: number }).scrollHeight;
  vi.unstubAllGlobals();
});

const mount = (props: Partial<ComponentProps<typeof Composer>> = {}) =>
  act(() => root.render(<Composer draftKey={KEY} placeholder="" onSend={async () => true} {...props} />));
const box = () => host.querySelector<HTMLTextAreaElement>("textarea")!;
const type = (el: HTMLTextAreaElement, value: string) =>
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(el, value);
    el.setSelectionRange(value.length, value.length);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
const tap = (el: HTMLElement) => act(async () => { el.click(); await Promise.resolve(); });
const send = () => host.querySelector<HTMLButtonElement>('[data-testid="composer-send"]')!;
const editor = () => document.querySelector<HTMLElement>('[data-testid="composer-expanded"]');
const pickers = () => {
  const model = vi.fn(), permissions = vi.fn();
  cleanups.push(onModelPicker(KEY, model), onPermissionPicker(KEY, permissions));
  return { model, permissions };
};

describe("the send button with a picker command", () => {
  for (const pointer of ["fine", "coarse"] as const) {
    it(`opens the model panel for "/model " (as the palette fills it in) instead of sending, ${pointer} pointer`, async () => {
      fine = pointer === "fine";
      const onSend = vi.fn(async (_m: Outgoing) => true);
      const { model, permissions } = pickers();
      mount({ onSend });
      type(box(), "/model ");
      await tap(send());
      expect(model).toHaveBeenCalledTimes(1);
      expect(permissions).not.toHaveBeenCalled();
      expect(onSend).not.toHaveBeenCalled();
      expect(box().value).toBe("");
    });

    it(`opens the permission menu for "/permissions" instead of sending, ${pointer} pointer`, async () => {
      fine = pointer === "fine";
      const onSend = vi.fn(async (_m: Outgoing) => true);
      const { model, permissions } = pickers();
      mount({ onSend });
      type(box(), "/permissions");
      await tap(send());
      expect(permissions).toHaveBeenCalledTimes(1);
      expect(model).not.toHaveBeenCalled();
      expect(onSend).not.toHaveBeenCalled();
      expect(box().value).toBe("");
    });
  }

  it("sends the words as typed where the chat has no picker for them", async () => {
    const onSend = vi.fn(async (_m: Outgoing) => true);
    mount({ onSend });
    type(box(), "/model");
    await tap(send());
    type(box(), "/permissions");
    await tap(send());
    expect(onSend.mock.calls.map(([m]) => m.text)).toEqual(["/model", "/permissions"]);
  });

  it("sends a message that only starts with the command", async () => {
    const onSend = vi.fn(async (_m: Outgoing) => true);
    const { model } = pickers();
    mount({ onSend });
    type(box(), "/model opus");
    await tap(send());
    expect(model).not.toHaveBeenCalled();
    expect(onSend.mock.calls.map(([m]) => m.text)).toEqual(["/model opus"]);
  });

  it("opens it from the phone's full editor too, closing the editor", async () => {
    phone = true;
    fine = false;
    const onSend = vi.fn(async (_m: Outgoing) => true);
    const { model } = pickers();
    mount({ onSend });
    type(box(), Array.from({ length: 9 }, (_, i) => `step ${i + 1}`).join("\n"));
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="composer-expand"]')!.click());
    await act(async () => { await vi.waitFor(() => expect(editor()).not.toBeNull()); });
    type(editor()!.querySelector("textarea")!, "/model");
    await tap(editor()!.querySelector<HTMLButtonElement>('[data-testid="composer-expanded-send"]')!);
    expect(model).toHaveBeenCalledTimes(1);
    expect(onSend).not.toHaveBeenCalled();
    expect(editor()).toBeNull();
    expect(box().value).toBe("");
  });
});

describe("confirming /clear from the slash palette", () => {
  const dialog = () => document.querySelector<HTMLElement>('[role="dialog"]');
  const button = (label: "Confirm" | "Cancel") => {
    const text = t(label === "Confirm" ? "chat-composeroverlays.confirm_ok" : "common.cancel");
    return [...dialog()!.querySelectorAll("button")].find((el) => el.textContent?.trim() === text)!;
  };

  async function pickClear() {
    type(box(), "/c");
    const clear = [...host.querySelectorAll<HTMLElement>('[data-slash-palette] [role="option"]')]
      .find((el) => el.textContent === "clear");
    expect(clear).toBeDefined();
    await tap(clear!);
    await act(async () => { await vi.waitFor(() => expect(dialog()).not.toBeNull()); });
  }

  it("sends exactly one standalone command only after confirmation", async () => {
    const onSend = vi.fn(async (_m: Outgoing) => true);
    mount({ onSend });
    await pickClear();
    expect(onSend).not.toHaveBeenCalled();
    expect(box().value).toBe("/c");
    const confirm = button("Confirm");
    await act(async () => { confirm.click(); confirm.click(); });
    expect(onSend.mock.calls).toEqual([[{ text: "/clear", images: [] }]]);
    expect(dialog()).toBeNull();
    expect(box().value).toBe("");
  });

  it.each(["Cancel", "Escape"])("keeps the draft and sends nothing on %s", async (dismiss) => {
    const onSend = vi.fn(async (_m: Outgoing) => true);
    mount({ onSend });
    await pickClear();
    if (dismiss === "Cancel") await tap(button(dismiss));
    else act(() => dialog()!.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));
    expect(dialog()).toBeNull();
    expect(onSend).not.toHaveBeenCalled();
    expect(box().value).toBe("/c");
  });

  it.each(["", "next message"])("restores a rejected command and keeps the next draft %j", async (next) => {
    let rejectSend!: (accepted: boolean) => void;
    const onSend = vi.fn((_m: Outgoing) => new Promise<boolean>((resolve) => { rejectSend = resolve; }));
    mount({ onSend });
    await pickClear();
    await tap(button("Confirm"));
    expect(box().value).toBe("");
    if (next) type(box(), next);
    await act(async () => rejectSend(false));
    expect(box().value).toBe(next ? `/clear\n${next}` : "/clear");
  });

  it("discards a confirmation when the composer switches conversations", async () => {
    const firstSend = vi.fn(async (_m: Outgoing) => true);
    const secondSend = vi.fn(async (_m: Outgoing) => true);
    mount({ onSend: firstSend });
    await pickClear();
    const staleButton = button("Confirm");
    mount({ draftKey: "other-commands", onSend: secondSend });
    await tap(staleButton);
    expect(dialog()).toBeNull();
    expect(firstSend).not.toHaveBeenCalled();
    expect(secondSend).not.toHaveBeenCalled();
    expect(box().value).toBe("");
  });

  it.each<Partial<ComponentProps<typeof Composer>>>([
    { commands: [] }, { working: true }, { needsYou: true }, { disabled: true }, { loadingDraft: true }, { blocked: { label: "Blocked" } },
  ])("keeps the draft when eligibility changes to %j", async (props) => {
    const onSend = vi.fn(async (_m: Outgoing) => true);
    mount({ onSend });
    await pickClear();
    mount({ onSend, ...props });
    await tap(button("Confirm"));
    expect(onSend).not.toHaveBeenCalled();
    expect(box().value).toBe("/c");
  });

  it("keeps text that replaced the draft while the dialog was open", async () => {
    const onSend = vi.fn(async (_m: Outgoing) => true);
    mount({ onSend });
    await pickClear();
    type(box(), "New draft");
    await tap(button("Confirm"));
    expect(onSend).not.toHaveBeenCalled();
    expect(box().value).toBe("New draft");
  });

  it("keeps a quote added before confirmation", async () => {
    const onSend = vi.fn(async (_m: Outgoing) => true);
    mount({ onSend });
    await pickClear();
    act(() => addQuote(KEY, { text: "Keep this quote", from: "Agent" }));
    cleanups.push(() => setQuotes(KEY, []));
    await tap(button("Confirm"));
    expect(onSend).not.toHaveBeenCalled();
    expect(box().value).toBe("/clear");
    expect(getQuotes(KEY).list.map((quote) => quote.text)).toEqual(["Keep this quote"]);
  });

  it("fills the command and keeps a pending upload", async () => {
    const files = await import("../../lib/file-ops");
    const upload = vi.spyOn(files, "uploadAttachment").mockImplementation((_mid, _file, opts) =>
      new Promise((_resolve, reject) => opts?.signal?.addEventListener("abort", () => reject(opts.signal?.reason), { once: true })));
    cleanups.push(() => upload.mockRestore());
    const onSend = vi.fn(async (_m: Outgoing) => true);
    mount({ onSend });
    await pickClear();
    await act(async () => { addFiles(KEY, "test-machine", [new File(["attachment"], "notes.txt")]); });
    const [file] = getComposerFiles(KEY);
    cleanups.push(() => removeFile(KEY, file.id));
    expect(file.state).toBe("uploading");
    await tap(button("Confirm"));
    expect(onSend).not.toHaveBeenCalled();
    expect(box().value).toBe("/clear");
    expect(getComposerFiles(KEY)).toEqual([file]);
  });
});
