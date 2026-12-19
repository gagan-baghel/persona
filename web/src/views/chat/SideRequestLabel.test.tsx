// @vitest-environment jsdom
// A side-conversation message in an Agent chat (#24254): the bubble holds only the message, the label over it says it is a
// separate request and opens a sentence in plain words, then the note the Agent got. The marker never shows; a context
// block with no kind still folds above the bubble as before. On a phone the label folds its card open under the bubble.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Item, Session } from "../../lib/types";
import { initI18n, t } from "../../i18n";

await initI18n("zh-Hans");

const phone = vi.hoisted(() => ({ on: false }));
vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  // only the phone query (lib/viewport PHONE) can match, and only while `phone.on`
  g.matchMedia = (q: string) => ({ get matches() { return q === "(max-width: 639px)" && phone.on; }, addEventListener() {}, removeEventListener() {} });
  g.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
  g.IntersectionObserver = class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } };
});

const session = vi.hoisted(() => ({ machine_id: "hub", session_id: "c1", title: "Conversation", cwd: "/code", status: "idle", state: "idle" }) as Session);
const transcript = vi.hoisted(() => ({ items: [] as Item[], loading: false, error: "", hasMore: false, streaming: "" }));
vi.mock("./useTranscript", () => ({ useTranscript: () => transcript }));
vi.mock("../../lib/store", async (importOriginal) => {
  const store = await importOriginal<typeof import("../../lib/store")>();
  return {
    ...store,
    getSession: () => session,
    useStore: <T,>(select: (s: ReturnType<typeof store.getState>) => T) => select({ ...store.getState(), conn: "online", sessions: { hub: [session] } }),
  };
});
vi.mock("../../lib/panel", async (importOriginal) => ({ ...await importOriginal<typeof import("../../lib/panel")>(), usePanel: () => null }));
vi.mock("../../lib/router", async (importOriginal) => ({ ...await importOriginal<typeof import("../../lib/router")>(), useRoute: () => ({ name: "session", mid: "hub", id: "c1" }) }));

const { ChatView } = await import("../shell/chat/ChatView");
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const NOTE = "This message does not replace or complete your assigned task. Answer it separately, then continue that task.";
const WORDS = "顺便看一下设置页的加载提示为什么一直在转。";
let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  await act(() => vi.dynamicImportSettled());
  for (let i = 0; i < 6; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};
const user = (text: string): Item => ({ id: "u1#0", seq: 1, role: "user", kind: "text", text, ts: "2026-12-06T09:00:00Z" });
const bubble = () => host.querySelector<HTMLElement>("[data-user-bubble]")!;
const label = () => bubble().querySelector<HTMLButtonElement>("[data-side-request]");
const panel = () => document.querySelector<HTMLElement>("[data-side-request-panel]");

async function show(text: string) {
  transcript.items = [user(text)];
  act(() => root.render(<ChatView mid="hub" sid="c1" />));
  await flush();
}

beforeEach(() => {
  localStorage.clear();
  vi.stubGlobal("fetch", vi.fn(async () => new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } })));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  phone.on = false;
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("a side-conversation message (#24254)", () => {
  it("is the message alone under a label that opens the explanation and the note as the Agent got it", async () => {
    await show(`<persona-context kind="side-conversation">\n${NOTE}\n</persona-context>\n<persona-side-conversation />\n${WORDS}`);
    expect(host.textContent).not.toContain("persona-side-conversation");
    expect(host.textContent).not.toContain(NOTE);
    expect(bubble().querySelector("[data-context-group]")).toBeNull();
    expect(bubble().textContent).toContain(WORDS);
    expect(label()?.textContent).toBe(t("chat-messages.side_request"));

    await act(async () => label()!.click());
    await flush();
    expect(label()!.dataset.pinned).toBe("true");
    expect(panel()?.textContent).toContain(t("chat-messages.side_explain"));
    expect(panel()?.textContent).toContain(t("chat-messages.side_sent_note"));
    expect(panel()?.textContent).toContain(NOTE);
    expect(label()!.getAttribute("aria-describedby")).toBe(panel()!.id);

    // Escape puts it away
    await act(async () => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" })));
    expect(panel()).toBeNull();
  });

  it("with only the marker: no marker drawn, the label's card has the sentence alone", async () => {
    await show(`<persona-side-conversation />\n${WORDS}`);
    expect(host.textContent).not.toContain("persona-side-conversation");
    expect(label()).not.toBeNull();
    await act(async () => label()!.click());
    await flush();
    expect(panel()?.textContent).toBe(t("chat-messages.side_explain"));
  });

  it("a context block with no kind still folds above the bubble, beside the stripped marker", async () => {
    await show(`<persona-context>Source: another conversation.</persona-context>\n<persona-side-conversation />\n${WORDS}`);
    expect(host.textContent).not.toContain("persona-side-conversation");
    expect(bubble().querySelector("[data-context-group]")).not.toBeNull();
  });

  it("on a phone opens its card under the bubble, in the chat's flow, and folds it again", async () => {
    phone.on = true;
    await show(`<persona-context kind="side-conversation">\n${NOTE}\n</persona-context>\n<persona-side-conversation />\n${WORDS}`);
    expect(label()!.getAttribute("aria-expanded")).toBe("false");
    await act(async () => label()!.click());
    await flush();
    expect(label()!.getAttribute("aria-expanded")).toBe("true");
    const card = bubble().querySelector<HTMLElement>("[data-side-request-card]");
    expect(card?.textContent).toContain(t("chat-messages.side_explain"));
    expect(card?.textContent).toContain(NOTE);
    // under the bubble's words, never a card over the page
    const words = [...bubble().querySelectorAll<HTMLElement>("[data-hit-target]")].find((el) => el.textContent?.includes(WORDS))!;
    expect(words.compareDocumentPosition(card!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(panel()).toBeNull();
    expect(document.getElementById(label()!.getAttribute("aria-controls")!)?.contains(card!)).toBe(true);
    await act(async () => label()!.click());
    await flush();
    expect(label()!.getAttribute("aria-expanded")).toBe("false");
  });

  it("an ordinary message has no label", async () => {
    await show(WORDS);
    expect(label()).toBeNull();
  });
});
