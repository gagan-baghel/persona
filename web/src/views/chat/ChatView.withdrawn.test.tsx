// @vitest-environment jsdom
// A message Claude Code took back before answering it (#24231, docs/protocol/protocol.md "Withdrawn messages"): Esc
// (or Persona's Interrupt) before any reply puts the words back into Claude's own box, and the hub marks every item of
// the message `withdrawn`. The chat stops drawing it and stops waiting for a reply; the tab that sent it gets the words
// back in its composer, once, with a short notice; any other tab only stops drawing it. A turn that had started keeps
// its reply and its "Interrupted" notice.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Item, Session } from "../../lib/types";
import { setQuotes } from "../../lib/drafts";
import { claimRestore, noteOwnSend, resetOwnSendsForTests } from "../../lib/own-sends";
import { resetMessageFeedback } from "../../lib/message-send";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  g.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
  g.IntersectionObserver = class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } };
});

const toast = vi.hoisted(() => vi.fn());
vi.mock("../../ui/atoms", async (orig) => ({ ...(await orig<typeof import("../../ui/atoms")>()), toast }));
const captured = vi.hoisted(() => ({
  session: { machine_id: "hub", session_id: "c1", title: "Conversation", cwd: "/code", status: "idle", state: "idle" } as Session,
}));
// one transcript object for every render, as the hook keeps one
const transcript = vi.hoisted(() => ({ items: [] as Item[], loading: false, firstRead: true, error: "", hasMore: false, streaming: "" }));
vi.mock("./useTranscript", () => ({ useTranscript: () => transcript }));
vi.mock("../../lib/store", async (importOriginal) => {
  const store = await importOriginal<typeof import("../../lib/store")>();
  return {
    ...store,
    getSession: () => captured.session,
    useStore: <T,>(select: (s: ReturnType<typeof store.getState>) => T) => select({ ...store.getState(), sessions: { hub: [captured.session] } }),
  };
});
vi.mock("../../lib/panel", async (importOriginal) => ({ ...await importOriginal<typeof import("../../lib/panel")>(), usePanel: () => null }));
vi.mock("../../lib/router", async (importOriginal) => ({ ...await importOriginal<typeof import("../../lib/router")>(), useRoute: () => ({ name: "session", mid: "hub", id: "c1" }) }));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }) }));

const { ChatView } = await import("../shell/chat/ChatView");
const { t } = await import("../../i18n");
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const CHAT = "hub/c1";
const WORDS = "Close the oldest issue";

let host: HTMLDivElement;
let root: Root;
let fetcher: ReturnType<typeof vi.fn>;
const flush = async () => {
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await vi.dynamicImportSettled();
      await new Promise((r) => setTimeout(r, 0));
    });
  }
};
const box = () => host.querySelector<HTMLTextAreaElement>("[data-chat-dock] textarea")!;
const typeInto = (text: string) =>
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(box(), text);
    box().dispatchEvent(new Event("input", { bubbles: true }));
  });
const sendButton = () => host.querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-composer.send")}"]`)!;
const posts = () => fetcher.mock.calls.filter(([url]) => String(url).endsWith("/sessions/hub/c1/messages")).map(([, init]) => JSON.parse(String((init as RequestInit).body)));
const stopControl = () => host.querySelector(`button[aria-label="${t("chat-composer.interrupt")}"], button[aria-label="${t("chat-composer.stopping")}"]`);
const bubbles = () => [...host.querySelectorAll("[data-user-bubble]")].map((b) => b.textContent ?? "");
const restoredNotice = () => toast.mock.calls.filter(([text]) => text === t("chat-queuestrip.withdrawn_restored"));
const render = async () => {
  act(() => root.render(<ChatView mid="hub" sid="c1" />));
  await flush();
};

const earlier: Item[] = [
  { id: "u1#0", seq: 1, role: "user", kind: "text", text: "List the open issues", ts: new Date(Date.now() - 60_000).toISOString() },
  { id: "a1#0", seq: 2, role: "assistant", kind: "text", text: "There are three.", ts: new Date(Date.now() - 50_000).toISOString() },
];
const message = (id: string | undefined, extra: Partial<Item> = {}): Item =>
  ({ id: "u2#0", seq: 3, role: "user", kind: "text", text: WORDS, ts: new Date().toISOString(), client_msg_id: id, ...extra });

/** Types the words, sends them, and has the transcript echo them under the send's client_msg_id: Claude has not answered. */
const sendAndEcho = async () => {
  await render();
  typeInto(WORDS);
  act(() => sendButton().click());
  await flush();
  expect(posts()).toHaveLength(1);
  const id = String(posts()[0].client_msg_id);
  transcript.items = [...earlier, message(id)];
  await render();
  expect(bubbles().filter((b) => b.includes(WORDS))).toHaveLength(1);
  expect(box().value).toBe("");
  return id;
};
/** The hub marks the message withdrawn and the session idle (the history token moved: the page reads it again). */
const withdraw = async (id: string | undefined) => {
  transcript.items = [...earlier, message(id, { withdrawn: true })];
  captured.session = { ...captured.session, state: "idle", status: "idle", state_since: new Date().toISOString() };
  await render();
};
const expectNotDrawnNorAwaited = () => {
  expect(bubbles().some((b) => b.includes(WORDS))).toBe(false);
  expect(bubbles().some((b) => b.includes("List the open issues"))).toBe(true);
  expect(stopControl()).toBeNull();
  expect(host.querySelector("[data-message-feedback]")).toBeNull();
  expect(host.textContent).not.toContain(t("chat-empty-response.no_response"));
};

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  resetOwnSendsForTests();
  resetMessageFeedback();
  setQuotes(CHAT, []);
  toast.mockClear();
  captured.session = { machine_id: "hub", session_id: "c1", title: "Conversation", cwd: "/code", status: "idle", state: "idle", agent: "claude" } as Session;
  transcript.items = [...earlier];
  transcript.firstRead = true;
  fetcher = vi.fn(async () => new Response(JSON.stringify({ ok: true }), { status: 200, headers: { "Content-Type": "application/json" } }));
  vi.stubGlobal("fetch", fetcher);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("a message Claude Code took back before answering it (#24231)", () => {
  it("in the tab that sent it: stops drawing and waiting for it, and puts the words back in the box once, with a notice", async () => {
    const id = await sendAndEcho();
    // before the withdrawal, the message waits for its turn: Interrupt is offered
    expect(stopControl()).not.toBeNull();
    await withdraw(id);
    expectNotDrawnNorAwaited();
    expect(box().value).toBe(WORDS);
    expect(restoredNotice()).toHaveLength(1);
    // the next push of the same transcript puts nothing back again
    transcript.items = [...transcript.items];
    captured.session = { ...captured.session, updated_at: new Date().toISOString() };
    await render();
    expect(box().value).toBe(WORDS);
    expect(restoredNotice()).toHaveLength(1);
  });

  it("is not put back again after a reload of the tab that already got it back", async () => {
    const id = await sendAndEcho();
    await withdraw(id);
    expect(box().value).toBe(WORDS);
    act(() => root.unmount());
    resetOwnSendsForTests(); // the page's memory goes; its sessionStorage and saved draft stay
    root = createRoot(host);
    await render();
    expect(box().value).toBe(WORDS); // the saved draft, once: not the words twice
    expect(restoredNotice()).toHaveLength(1);
    expect(bubbles().some((b) => b.includes(WORDS))).toBe(false);
  });

  it("in a tab that did not send it: only stops drawing it, the box stays empty", async () => {
    noteOwnSend(CHAT, "this-tab", { text: "Something else", images: [] });
    await withdraw("sent-elsewhere");
    expectNotDrawnNorAwaited();
    expect(box().value).toBe("");
    expect(restoredNotice()).toHaveLength(0);
  });

  it("typed at the computer (no client_msg_id): nothing goes back anywhere, its words are still in Claude's box", async () => {
    await withdraw(undefined);
    expectNotDrawnNorAwaited();
    expect(box().value).toBe("");
    expect(restoredNotice()).toHaveLength(0);
  });

  it("puts back nothing once it is no longer the newest message of the chat", async () => {
    noteOwnSend(CHAT, "send-2", { text: WORDS, images: [] }, Date.now() - 5_000);
    transcript.items = [...earlier, message("send-2", { withdrawn: true }),
      { id: "u3#0", seq: 4, role: "user", kind: "text", text: "Close the newest one instead", ts: new Date().toISOString(), client_msg_id: "send-3" }];
    await render();
    expect(box().value).toBe("");
    expect(restoredNotice()).toHaveLength(0);
    expect(bubbles().some((b) => b.includes(WORDS))).toBe(false);
    expect(bubbles().some((b) => b.includes("Close the newest one instead"))).toBe(true);
  });

  it("an already put-back message is not put back by a fresh page", async () => {
    noteOwnSend(CHAT, "send-2", { text: WORDS, images: [] });
    expect(claimRestore(CHAT, "send-2")).toBe(true);
    resetOwnSendsForTests();
    await withdraw("send-2");
    expect(box().value).toBe("");
    expect(restoredNotice()).toHaveLength(0);
  });

  it("leaves a turn that had started as it was: its reply and the Interrupted notice stay, nothing goes back", async () => {
    noteOwnSend(CHAT, "send-2", { text: WORDS, images: [] });
    transcript.items = [...earlier, message("send-2"),
      { id: "a2#0", seq: 4, role: "assistant", kind: "text", text: "Closing issue one", ts: new Date().toISOString() },
      { id: "n2#0", seq: 5, role: "system", kind: "notice", text: "Interrupted", ts: new Date().toISOString() }, // i18n-ignore: transcript marker
    ];
    await render();
    expect(bubbles().filter((b) => b.includes(WORDS))).toHaveLength(1);
    expect(host.textContent).toContain("Closing issue one");
    expect(host.textContent).toContain(t("chat-chatview.interrupted"));
    expect(box().value).toBe("");
    expect(restoredNotice()).toHaveLength(0);
  });
});

describe("the turn ends the moment the withdrawal arrives (#24231)", () => {
  it("stops the thinking row before the hub's idle status lands", async () => {
    const id = await sendAndEcho();
    // the items say withdrawn while the session still says working: the two come on their own streams
    transcript.items = [...earlier, message(id, { withdrawn: true })];
    captured.session = { ...captured.session, state: "working", status: "working", state_since: new Date().toISOString() };
    await render();
    expect(bubbles().filter((b) => b.includes(WORDS))).toHaveLength(0);
    expect(host.textContent).not.toContain(t("chat-runningstatusbar.thinking"));
    expect(host.textContent).not.toContain(t("chat-runningstatusbar.done"));
    expect(stopControl()).toBeNull();
    expect(box().value).toBe(WORDS);
  });
});
