// @vitest-environment jsdom
// A reply's translation left showing stays showing (#29428; lib/reply-translation-memory.ts): drawn again in the same page
// (its chat opened again, scrolled back into view) it shows at once without asking again; after a reload it is asked for
// again and shows the way it was left; Show original forgets it; a browser whose storage fails behaves as before.
// A reload is the page's modules loaded afresh, with this browser's localStorage kept.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { Item } from "../../lib/types";

const request = vi.hoisted(() => vi.fn());
vi.mock("../../lib/api", async (original) => ({ ...await original<typeof import("../../lib/api")>(), api: request }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;

const reply = "## Install\n\nRun it first.";
const item: Item = { id: "reply#0", seq: 1, role: "assistant", kind: "text", text: reply };
const blocks = [
  { id: "1", kind: "heading", prefix: "## ", source: "Install", cont: "   " },
  { id: "2", kind: "paragraph", prefix: "\n\n", source: "Run it first." },
];
// The hub: the whole translation with its start.
const translated = [
  { type: "start", target: "zh-Hans", blocks, suffix: "" },
  { type: "end", id: "1", text: "安装" },
  { type: "end", id: "2", text: "先运行它。" },
  { type: "done" },
];
type Init = { json: { stream?: boolean; cancel?: boolean } };
const answersAtOnce = (_path: string, init: Init) =>
  Promise.resolve(init.json.stream ? { id: "t1", events: translated, next: translated.length } : { id: "t1", events: [], next: translated.length });
const asked = () => request.mock.calls.filter(([, init]) => (init as Init).json.stream).length;

/** The page's modules, loaded afresh: a reload. */
async function load(language = "zh-Hans") {
  vi.resetModules();
  const i18n = await import("../../i18n");
  const api = await import("../../lib/api");
  const { LinkManager } = await import("../../lib/manager-choice");
  const { ChatActionsContext } = await import("./chat-actions");
  const { Answer } = await import("./SegmentView");
  const memory = await import("../../lib/reply-translation-memory");
  const mode = await import("../../lib/reply-translation-mode");
  await i18n.initI18n(language);
  api.setToken("test-translation-memory");
  return { t: i18n.t, LinkManager, ChatActionsContext, Answer, memory, mode };
}

let page: Awaited<ReturnType<typeof load>>;
let host: HTMLDivElement | undefined;
let root: Root | undefined;

// Cold-transform the i18n/api/chat translation graph outside the 10s per-hook budget; the original cold cost sat in load() in beforeEach (docs/lessons/testing.md). Each load() still resets modules and re-imports.
beforeAll(async () => {
  await Promise.all([
    import("../../i18n"),
    import("../../lib/api"),
    import("../../lib/manager-choice"),
    import("./chat-actions"),
    import("./SegmentView"),
    import("../../lib/reply-translation-memory"),
    import("../../lib/reply-translation-mode"),
  ]);
}, 60_000);

beforeEach(async () => {
  localStorage.clear();
  request.mockReset().mockImplementation(answersAtOnce);
  page = await load();
});
afterEach(() => {
  leave();
  vi.restoreAllMocks();
});

/** Draws the reply, its first frame only: what shows before anything loads or answers. */
function draw(assistant = true) {
  const { LinkManager, ChatActionsContext, Answer } = page;
  const actions = { assistant, draftKey: "m/s", canCompose: true, speaker: "Persona", title: "Chat", images: () => [] };
  host = document.createElement("div");
  document.body.append(host);
  const r = createRoot(host);
  root = r;
  act(() => {
    r.render(
      <LinkManager.Provider value="chosen-assistant">
        <ChatActionsContext.Provider value={actions}>
          <Answer item={item} mid="m" sid="s" bar />
        </ChatActionsContext.Provider>
      </LinkManager.Provider>,
    );
  });
}

/** Another page: the reply goes away. */
function leave() {
  const r = root;
  if (r) act(() => r.unmount());
  host?.remove();
  root = host = undefined;
}

async function settle(operation?: () => void | Promise<void>) {
  await act(async () => {
    await operation?.();
    await vi.dynamicImportSettled();
  });
  await act(async () => { await vi.dynamicImportSettled(); });
}

const button = () => host!.querySelector<HTMLButtonElement>('[data-reply-bar] [data-testid="reply-translate"]')!;
const slotText = (id: string) => host!.querySelector(`[data-reply-translation-slot="${id}"]`)?.textContent;
const translationOnly = () => host!.querySelector('[data-reply-translation="zh-Hans"]');

/** Lets the page finish what it started until `check` holds. Each reload fetches the reply's bar and the translation
 * code afresh, which on a busy machine can take more than one round of loading. Each round ends before the next check
 * (no act() left running into the next test when it gives up), and the last failed check is what it throws. */
async function until(check: () => void, timeout = 10_000) {
  const end = Date.now() + timeout;
  for (;;) {
    await settle();
    try {
      check();
      return;
    } catch (error) {
      if (Date.now() > end) throw error;
    }
    await act(async () => { await new Promise((done) => setTimeout(done, 20)); });
  }
}

const barShown = () => until(() => expect(button()).not.toBeNull());

async function translate(assistant = true) {
  draw(assistant);
  await barShown();
  await settle(() => button().click());
  await until(() => expect(slotText("1")).toBe("安装"));
}

// Every test loads the page's modules afresh (a reload), so each takes longer than most.
describe("a reply's translation left showing", { timeout: 30_000 }, () => {
  it.each([true, false])("shows again at once when the reply is drawn again, without asking again (main chat=%s)", async (assistant) => {
    await translate(assistant);
    expect(asked()).toBe(1);
    leave();
    draw(assistant);
    // The first frame already has it: no original first, no wait.
    expect(button().getAttribute("aria-pressed")).toBe("true");
    expect(slotText("1")).toBe("安装");
    expect(slotText("2")).toBe("先运行它。");
    await settle();
    expect(asked()).toBe(1);
  });

  it("comes back after a reload the way it showed, asked for once more", async () => {
    await translate();
    const menu = host!.querySelector<HTMLButtonElement>(`[data-reply-bar] button[aria-label="${page.t("chat-messageactions.translation_display")}"]`)!;
    await settle(() => menu.click());
    const radio = () => [...document.querySelectorAll<HTMLElement>("[role=menuitemradio]")].find((r) => r.textContent?.includes(page.t("chat-messageactions.translation_only")));
    await until(() => expect(radio()).toBeDefined());
    await settle(() => radio()!.click());
    await until(() => expect(translationOnly()?.querySelector("h2")?.textContent).toBe("安装"));
    // The next translations start the other way: this reply keeps its own.
    page.mode.setDefaultReplyMode("bilingual");
    leave();
    page = await load();
    draw();
    await until(() => expect(translationOnly()?.querySelector("h2")?.textContent).toBe("安装"));
    expect(asked()).toBe(2);
    expect(button().getAttribute("aria-pressed")).toBe("true");
    expect(translationOnly()?.textContent).not.toContain("Run it first.");
  });

  it("goes on from what the hub kept when drawn again after leaving it mid-translation", async () => {
    // The start, then polls held until the test lets the last one answer.
    let answer: (() => void) | undefined;
    request.mockImplementation(async (_path: string, init: Init) => {
      if (init.json.cancel) return { id: "t1", events: [], next: 1 };
      if (init.json.stream) return { id: "t1", events: translated.slice(0, 1), next: 1 };
      await new Promise<void>((done) => { answer = done; });
      return { id: "t1", events: translated.slice(1), next: translated.length };
    });
    draw();
    await barShown();
    await settle(() => button().click());
    await until(() => expect(button().getAttribute("aria-busy")).toBe("true"));
    leave();
    await act(async () => { await new Promise((done) => setTimeout(done, 0)); });
    expect(request.mock.calls.some(([, init]) => (init as Init).json.cancel)).toBe(true);
    draw();
    await until(() => expect(asked()).toBe(2));
    expect(button().getAttribute("aria-pressed")).toBe("true");
    await settle(() => answer!());
    await until(() => expect(slotText("1")).toBe("安装"));
    expect(slotText("2")).toBe("先运行它。");
  });

  it("is not brought back in another interface language", async () => {
    await translate();
    leave();
    page = await load("en");
    draw();
    await barShown();
    await settle();
    expect(asked()).toBe(1);
    expect(button().getAttribute("aria-pressed")).toBe("false");
    expect(host!.querySelector("[data-reply-translation-slot]")).toBeNull();
  });

  it("is forgotten on Show original: drawn again or reloaded, the original shows and nothing is asked", async () => {
    await translate();
    await settle(() => button().click());
    expect(button().getAttribute("aria-label")).toBe(page.t("chat-messageactions.translate"));
    expect(localStorage.getItem(page.memory.STORE)).toBeNull();
    leave();
    draw();
    expect(button().getAttribute("aria-pressed")).toBe("false");
    expect(host!.querySelector("[data-reply-translation-slot]")).toBeNull();
    leave();
    page = await load();
    draw();
    await barShown();
    await settle();
    expect(button().getAttribute("aria-pressed")).toBe("false");
    expect(host!.querySelector("[data-reply-translation-slot]")).toBeNull();
    expect(asked()).toBe(1);
  });

  it("works as before when this browser's storage fails: no error, nothing kept past the page", async () => {
    const store = page.memory.STORE;
    for (const method of ["getItem", "setItem", "removeItem"] as const) {
      const real = Storage.prototype[method] as (this: Storage, ...args: string[]) => unknown;
      vi.spyOn(Storage.prototype, method).mockImplementation(function (this: Storage, ...args: string[]) {
        if (args[0] === store) throw new DOMException("denied", "SecurityError");
        return real.apply(this, args);
      } as never);
    }
    await translate();
    expect(vi.mocked(Storage.prototype.setItem).mock.calls.some(([key]) => key === store)).toBe(true);
    expect(host!.querySelector("[role=alert]")).toBeNull();
    // Show original and Translate again still go as they did.
    await settle(() => button().click());
    expect(host!.querySelector("[data-reply-translation-slot]")).toBeNull();
    await settle(() => button().click());
    await until(() => expect(slotText("1")).toBe("安装"));
    expect(asked()).toBe(1);
    leave();
    page = await load();
    draw();
    await barShown();
    await settle();
    expect(button().getAttribute("aria-pressed")).toBe("false");
    expect(host!.querySelector("[data-reply-translation-slot]")).toBeNull();
    expect(asked()).toBe(1);
  });
});
