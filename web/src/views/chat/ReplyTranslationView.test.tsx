// @vitest-environment jsdom
// A reply's streamed translation on screen (#20453): Bilingual and Translation only over the reply's own Markdown, the
// original never redrawn while pieces arrive, switching and stopping mid-stream, copying, languages and reading order.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const request = vi.hoisted(() => vi.fn());
vi.mock("../../lib/api", async (original) => ({ ...await original<typeof import("../../lib/api")>(), api: request }));

import { initI18n, t } from "../../i18n";
import { setToken } from "../../lib/api";
import { LinkManager } from "../../lib/manager-choice";
import { MODE_KEY } from "../../lib/reply-translation-mode";
import { resetReplyTranslationsForTests } from "../../lib/reply-translation-stream";
import { Markdown } from "../../ui/Markdown";
import { ChatActionsContext, type ChatActions } from "./chat-actions";
import { MessageActions } from "../shell/chat/MessageActions";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;

const reply = "## Install\n\nRun `npm i` first.\n\n- first item\n- second item";
const blocks = [
  { id: "1", kind: "heading", prefix: "## ", source: "Install", cont: "   " },
  { id: "2", kind: "paragraph", prefix: "\n\n", source: "Run `npm i` first." },
  { id: "3", kind: "item", prefix: "\n\n- ", source: "first item", cont: "  " },
  { id: "4", kind: "item", prefix: "\n- ", source: "second item", cont: "  " },
];
const start = { type: "start", target: "zh-Hans", blocks, suffix: "" };

/** The hub: the start's events, then one batch per poll as the test releases it; what was sent is kept. */
let sent: Record<string, unknown>[];
let batches: unknown[][];
let waiting: (() => void) | undefined;
function hub(first: unknown[]) {
  sent = [];
  batches = [];
  let next = first.length;
  request.mockImplementation(async (_path: string, init: { json: Record<string, unknown> }) => {
    sent.push(init.json);
    if (init.json.cancel) return { id: "t1", events: [], next };
    if (init.json.stream) return { id: "t1", events: first, next };
    while (!batches.length) await new Promise<void>((done) => { waiting = done; });
    const batch = batches.shift()!;
    next += batch.length;
    return { id: "t1", events: batch, next };
  });
}
async function push(...events: unknown[]) {
  await act(async () => {
    batches.push(events);
    waiting?.();
    await new Promise((done) => setTimeout(done, 0));
  });
}

let host: HTMLDivElement;
let root: Root;
let owner = 0;
beforeEach(async () => {
  await initI18n("zh-Hans");
  resetReplyTranslationsForTests();
  localStorage.removeItem(MODE_KEY);
  setToken(`test-view-${++owner}`);
  request.mockReset();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

async function settle(operation: () => void | Promise<void>) {
  await act(async () => {
    await operation();
    await vi.dynamicImportSettled();
  });
}

async function draw(text = reply) {
  const actions: ChatActions = { assistant: true, draftKey: "m/s", canCompose: true, speaker: "Persona", title: "Chat", images: () => [] };
  await settle(async () => {
    root.render(
      <LinkManager.Provider value="chosen-assistant">
        <ChatActionsContext.Provider value={actions}>
          <MessageActions text={text} bar itemId="reply#0">
            <div data-answer="true" data-items="reply#0"><Markdown text={text} lineBreaks /></div>
          </MessageActions>
        </ChatActionsContext.Provider>
      </LinkManager.Provider>,
    );
  });
  await settle(async () => { await vi.dynamicImportSettled(); });
}

const button = () => host.querySelector<HTMLButtonElement>('[data-reply-bar] [data-testid="reply-translate"]')!;
const slots = () => [...host.querySelectorAll<HTMLElement>("[data-reply-translation-slot]")];
const slotText = (id: string) => host.querySelector(`[data-reply-translation-slot="${id}"]`)?.textContent;

describe("Bilingual", () => {
  it("keeps the reply as drawn and puts each block's translation under it as it streams, in its own language", async () => {
    hub([start]);
    await draw();
    const heading = host.querySelector("h2")!;
    const original = host.querySelector("[data-answer]")!.textContent;
    await settle(async () => button().click());
    expect(sent[0]).toEqual({ text: reply, target: "zh-Hans", stream: true });
    // Waiting: a quiet line under each block, hidden from screen readers; the reply says it is busy.
    expect(slots().map((s) => s.getAttribute("aria-hidden"))).toEqual(["true", "true", "true", "true"]);
    expect(button().getAttribute("aria-busy")).toBe("true");
    expect(button().getAttribute("aria-label")).toBe(t("chat-messageactions.stop_translating"));
    // The original's nodes are the same ones, and nothing outside the slots changes while pieces arrive.
    expect(host.querySelector("h2")).toBe(heading);
    const outside: MutationRecord[] = [];
    const observer = new MutationObserver((records) => outside.push(...records.filter((r) => !(r.target instanceof Element ? r.target : r.target.parentElement)?.closest("[data-reply-translation-slot]") && !(r.addedNodes[0] instanceof Element && r.addedNodes[0].matches("[data-reply-translation-slot]")) && !(r.removedNodes[0] instanceof Element && r.removedNodes[0].matches("[data-reply-translation-slot]")))));
    observer.observe(host.querySelector("[data-answer]")!, { subtree: true, childList: true, characterData: true, attributes: true });
    await push({ type: "delta", id: "1", text: "安" });
    await push({ type: "delta", id: "1", text: "装" }, { type: "end", id: "1", text: "安装" }, { type: "delta", id: "2", text: "先运行 `npm" });
    await push({ type: "end", id: "2", text: "先运行 `npm i`。" }, { type: "end", id: "3", text: "第一项" }, { type: "end", id: "4", kept: true });
    observer.disconnect();
    expect(outside).toEqual([]);
    expect(slotText("1")).toBe("安装");
    expect(host.querySelector('[data-reply-translation-slot="2"] code')?.textContent).toBe("npm i");
    expect(slotText("4")).toBeUndefined();
    for (const s of slots()) expect(s.getAttribute("lang")).toBe("zh-Hans");
    // Reading order: each block, then its translation.
    const words = host.querySelector("[data-answer]")!.textContent!;
    expect(words.indexOf("Install")).toBeLessThan(words.indexOf("安装"));
    expect(words.indexOf("安装")).toBeLessThan(words.indexOf("Run"));
    expect(words.indexOf("first item")).toBeLessThan(words.indexOf("第一项"));
    await push({ type: "done" });
    expect(button().getAttribute("aria-busy")).toBe("false");
    expect(button().getAttribute("aria-label")).toBe(t("chat-messageactions.show_original"));
    await settle(async () => button().click());
    expect(host.querySelector("[data-answer]")!.textContent).toBe(original);
    expect(slots()).toEqual([]);
    await settle(async () => button().click());
    expect(slotText("1")).toBe("安装");
    expect(sent.filter((s) => s.stream)).toHaveLength(1);
  });

  it("switches to Translation only and back mid-stream without asking again", async () => {
    hub([start, { type: "end", id: "1", text: "安装" }]);
    await draw();
    await settle(async () => button().click());
    const menu = host.querySelector<HTMLButtonElement>(`[data-reply-bar] button[aria-label="${t("chat-messageactions.translation_display")}"]`)!;
    expect(menu).toBeTruthy();
    await settle(async () => menu.click());
    const only = [...document.querySelectorAll<HTMLElement>("[role=menuitemradio]")].find((r) => r.textContent?.includes(t("chat-messageactions.translation_only")))!;
    await settle(async () => only.click());
    const translated = host.querySelector('[data-reply-translation="zh-Hans"]')!;
    expect(translated.getAttribute("lang")).toBe("zh-Hans");
    expect(translated.querySelector("h2")?.textContent).toBe("安装");
    expect(translated.textContent).not.toContain("Run");
    await push({ type: "end", id: "2", text: "先运行。" }, { type: "end", id: "3", text: "第一项" }, { type: "end", id: "4", text: "第二项" }, { type: "done" });
    await act(async () => { await new Promise((done) => setTimeout(done, 120)); }); // the streamed Markdown's throttle
    expect([...host.querySelectorAll('[data-reply-translation="zh-Hans"] li')].map((li) => li.textContent)).toEqual(["第一项", "第二项"]);
    expect(localStorage.getItem(MODE_KEY)).toBe("translation");
    expect(sent.filter((s) => s.stream)).toHaveLength(1);
  });

  it("starts in the default way Settings keeps", async () => {
    localStorage.setItem(MODE_KEY, "translation");
    hub([start, { type: "end", id: "1", text: "安装" }]);
    await draw();
    await settle(async () => button().click());
    expect(host.querySelector('[data-reply-translation="zh-Hans"] h2')?.textContent).toBe("安装");
    expect(slots()).toEqual([]);
  });

  it("shows the translation in place when the reply's Markdown is not the one translated", async () => {
    hub([start, { type: "end", id: "1", text: "安装" }]);
    const actions: ChatActions = { assistant: true, draftKey: "m/s", canCompose: true, speaker: "Persona", title: "Chat", images: () => [] };
    await settle(async () => {
      root.render(
        <ChatActionsContext.Provider value={actions}>
          <MessageActions text={reply} bar itemId="reply#0"><p data-original>{reply}</p></MessageActions>
        </ChatActionsContext.Provider>,
      );
    });
    await settle(async () => button().click());
    expect(host.querySelector("[data-original]")).toBeNull();
    expect(host.querySelector('[data-reply-translation="zh-Hans"] h2')?.textContent).toBe("安装");
  });
});

describe("stopping and copying", () => {
  it("stops on the button while blocks come: the hub is told and the original shows", async () => {
    hub([start]);
    await draw();
    await settle(async () => button().click());
    await push({ type: "end", id: "1", text: "安装" });
    await settle(async () => button().click());
    expect(sent.at(-1)).toEqual({ id: "t1", cancel: true });
    expect(slots()).toEqual([]);
    expect(button().getAttribute("aria-label")).toBe(t("chat-messageactions.translate"));
  });

  it("stops when the reply goes away or its language changes", async () => {
    hub([start]);
    await draw();
    await settle(async () => button().click());
    await settle(async () => root.render(null));
    await act(async () => { await new Promise((done) => setTimeout(done, 0)); });
    expect(sent.at(-1)).toEqual({ id: "t1", cancel: true });

    hub([start]);
    await draw("Another reply");
    await settle(async () => button().click());
    await initI18n("ja");
    await draw("Another reply");
    await act(async () => { await new Promise((done) => setTimeout(done, 0)); });
    expect(sent.at(-1)).toEqual({ id: "t1", cancel: true });
  });

  it("copies what shows", async () => {
    const writeText = vi.fn(async () => {});
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    hub([start, { type: "end", id: "1", text: "安装" }, { type: "end", id: "2", text: "先运行 `npm i`。" }, { type: "end", id: "3", text: "第一项" }, { type: "end", id: "4", text: "第二项" }, { type: "done" }]);
    await draw();
    const copy = () => host.querySelector<HTMLButtonElement>(`[data-reply-bar] button[aria-label="${t("chat-messageactions.copy_message")}"]`)!;
    await settle(async () => { await copy().click(); });
    expect(writeText).toHaveBeenLastCalledWith(reply);
    await settle(async () => button().click());
    await settle(async () => { await copy().click(); });
    expect(writeText).toHaveBeenLastCalledWith("## Install\n   安装\n\nRun `npm i` first.\n先运行 `npm i`。\n\n- first item\n  第一项\n- second item\n  第二项");
  });
});
