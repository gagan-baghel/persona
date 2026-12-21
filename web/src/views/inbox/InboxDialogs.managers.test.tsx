// @vitest-environment jsdom
// "Hand to AI" with several managers (docs/assistant/managers.md "Clients"): the item goes to its manager's main
// conversation by default (#1194), handed off through the item's manager so that conversation may write back to it, or
// to a new conversation with that manager, and the conversation's next requests go there too; the current assistant
// stays as it was, the conversation opening as itself on its own computer. An item stamped with the default (a hub with
// one manager stamps every item so) sends no header at all.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("../../lib/router", () => ({ navigate: vi.fn() }));
vi.mock("../../ui/atoms", async (orig) => ({ ...(await orig<typeof import("../../ui/atoms")>()), toast: vi.fn() }));

import { reloadInbox, resetInboxForTests, type InboxItem } from "../../lib/inbox";
import { chooseManager, chosenManager, managerHeaderFor, resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { adoptedConversation } from "../../lib/outbox";
import { navigate } from "../../lib/router";
import { HandOffDialog } from "./InboxDialogs";
import { handOffs as queue } from "./handoff-send";
import { HandOffToasts } from "./InboxHandOff";
import { getState } from "../../lib/store";
import type { Session } from "../../lib/types";
import { t } from "../../i18n";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const item = (manager: string): InboxItem => ({
  id: "lark:f1:1", manager, source: "lark", kind: "dm", account: "feishu", account_name: "Lark", title: "Example", preview: "text", count: 1,
  updated_at: "2026-11-01T09:00:00Z", tier: "action", lark: { feed_id: "f1", is_group: false },
});

const existingAgent = {
  machine_id: "mac", session_id: "s-agent", title: "Existing agent", cwd: "/work", status: "idle", updated_at: "2026-11-01T09:00:00Z",
} as Session;

let host: HTMLDivElement;
let root: Root;
type Call = { url: string; method: string; header: string | null; body: unknown };
const calls: Call[] = [];
// what GET /assistant answers, and where a hand-off goes, by the manager it names (none: the default's)
let mains: Record<string, string | undefined>;

beforeEach(() => {
  calls.length = 0;
  localStorage.clear();
  mains = { assistant: "main-a", "m-1": "main-m1" };
  resetManagerChoice();
  resetInboxForTests();
  setRosterDefault("assistant");
  Object.assign(getState(), {
    machines: [{ id: "mac", name: "Mac", online: true }],
    sessions: { mac: [existingAgent] },
  });
  vi.mocked(navigate).mockClear();
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    const header = new Headers(init?.headers).get("X-Persona-Manager");
    calls.push({ url, method: init?.method ?? "GET", header, body: init?.body ? JSON.parse(String(init.body)) : undefined });
    if (String(url).endsWith("/handoff/queue")) return new Response(null, { status: 404 });
    const main = mains[header ?? "assistant"];
    const body = url.endsWith("/assistant/conversations") ? { session: { machine_id: "mac", session_id: "s-new" } }
      : url.startsWith("/api/v1/sessions?") ? { sessions: [existingAgent] }
      : url.endsWith("/assistant") ? { machine_id: "mac", conversations: [], ...(main ? { main } : {}) }
      : url.endsWith("/handoff") ? { item: item("assistant"), session: { machine_id: "mac", session_id: main ?? "s-new" } }
      : url.includes("/inbox?") ? { items: [item("assistant")] }
      : url.includes("/inbox/") ? item("assistant") : {};
    return { ok: true, status: 200, text: async () => JSON.stringify(body), headers: new Headers() };
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  queue.reset();
  act(() => root.unmount());
  host.remove();
  Object.assign(getState(), { machines: [], sessions: {}, assistant: undefined });
  localStorage.clear();
  resetManagerChoice();
  resetInboxForTests();
  vi.unstubAllGlobals();
});

const pick = (label: string) => {
  const radio = [...document.body.querySelectorAll('[role="radio"]')].find((b) => b.textContent?.includes(label)) as HTMLButtonElement;
  act(() => radio.click());
};
const moreChats = () => act(() => [...document.querySelectorAll("button")].find((b) => b.textContent?.includes(t("inbox-quick.more_conversations")))!.click());
const doneBox = () => document.body.querySelector('input[type="checkbox"]') as HTMLInputElement;
const toggleDone = () => act(() => doneBox().click());
const send = async (done: (c: Call) => boolean) => {
  const button = [...document.body.querySelectorAll("button")].find((b) => b.textContent?.trim() === "发送")!;
  await act(async () => button.click());
  await vi.waitFor(() => expect(calls.some(done)).toBe(true));
};
const started = () => calls.find((c) => c.url.endsWith("/assistant/conversations"))!;
const sentTo = (sid: string) => (c: Call) => c.method === "POST" && c.url === `/api/v1/sessions/mac/${sid}/messages`;
const handedOff = (c: Call) => c.method === "POST" && c.url === "/api/v1/inbox/lark:f1:1/handoff" && typeof (c.body as { text?: unknown } | undefined)?.text === "string";
const handOffs = () => calls.filter(handedOff);
const filed = (c: Call) => c.url === "/api/v1/inbox/lark:f1:1/done";

/** Answers the requests match picks with status and body (recorded like the others); the rest as before. */
const answerWith = (match: (url: string) => boolean, reply: () => { status: number; body: unknown }) => {
  const fetcher = vi.mocked(fetch);
  const answer = fetcher.getMockImplementation()!;
  fetcher.mockImplementation(async (url, init) => {
    if (!match(String(url))) return answer(url, init);
    calls.push({ url: String(url), method: init?.method ?? "GET", header: new Headers(init?.headers).get("X-Persona-Manager"), body: init?.body ? JSON.parse(String(init.body)) : undefined });
    const r = reply();
    return { ok: r.status < 300, status: r.status, text: async () => JSON.stringify(r.body), headers: new Headers() } as Response;
  });
};
/** A hub or manager from before hand-offs: the route is not there. */
const olderHub = () => answerWith((url) => url.endsWith("/handoff"), () => ({ status: 404, body: { error: "not found" } }));

describe("Hand to AI: Persona's main conversation", () => {
  it("explains unavailable pins and archived message matches without changing the destination", async () => {
    const owner = item("assistant");
    const old = getState().features;
    Object.assign(getState(), { features: ["assistant_search"] });
    const rows = ["archived", "stopped", "read_only"].map((reason, i) => ({ machine_id: "mac", session_id: reason, title: "Note " + i, reason }));
    Object.assign(getState(), { assistant: { leaders: ["stopped", "read_only"] } });
    answerWith((url) => url.includes("handoff_conversations=all"), () => ({
      status: 200, body: { ...owner, handoff: { conversations: [] }, handoff_unavailable: rows },
    }));
    answerWith((url) => url.includes("/assistant/search?"), () => ({
      status: 200, body: { results: [{ ...rows[0], archived: true, hits: [{ snippet: "December", ranges: [[0, 8]] }] }] },
    }));
    const onClose = vi.fn();
    try {
      await act(async () => root.render(<HandOffDialog item={owner} onClose={onClose} />));
      const blocked = () => [...document.querySelectorAll<HTMLButtonElement>('[role="radio"]:disabled')];
      expect(blocked().map((b) => b.textContent)).toEqual(["Note 1已停止", "Note 2只读"]);
      act(() => blocked().forEach((b) => b.click()));
      expect(document.querySelector('[role="radio"][aria-checked="true"]')?.textContent).toContain("主对话");
      moreChats();
      const input = document.querySelector<HTMLInputElement>("input[placeholder]")!;
      act(() => {
        Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "December");
        input.dispatchEvent(new Event("input", { bubbles: true }));
      });
      await vi.waitFor(() => expect(blocked()[0]?.textContent).toBe("Note 0已归档December"));
      act(() => {
        blocked()[0].click();
        blocked()[0].dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
      });
      expect(blocked()[0].getAttribute("aria-checked")).toBe("false");
      expect(onClose).not.toHaveBeenCalled();
      expect(calls.some((c) => c.method === "POST")).toBe(false);
      expect(navigate).not.toHaveBeenCalled();
    } finally {
      Object.assign(getState(), { features: old });
    }
  });

  it("searches the item's own history and only changes the selected radio", async () => {
    chooseManager("m-1");
    const owner = item("assistant");
    const chat = { machine_id: "mac", session_id: "resting", title: "Project notes" };
    const old = getState().features;
    Object.assign(getState(), { features: ["assistant_search"] });
    answerWith((url) => url.includes("handoff_conversations=all"), () => ({
      status: 200, body: { ...owner, handoff: { conversations: [chat] } },
    }));
    answerWith((url) => url.includes("/assistant/search?"), () => ({
      status: 200, body: { results: [{ ...chat, hits: [{ snippet: "meeting notes", ranges: [[0, 7]] }] }] },
    }));
    const onClose = vi.fn();
    try {
      await act(async () => root.render(<HandOffDialog item={owner} onClose={onClose} />));
      const type = (el: HTMLInputElement | HTMLTextAreaElement, value: string) => act(() => {
        Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value")!.set!.call(el, value);
        el.dispatchEvent(new Event("input", { bubbles: true }));
      });
      const ask = document.querySelector("textarea")!;
      type(ask, "Read this first");
      moreChats();
      type(document.querySelector<HTMLInputElement>('input[placeholder]')!, "meeting");
      await vi.waitFor(() => expect(document.body.textContent).toContain("meeting notes"));
      expect(calls.find((c) => c.url.includes("/assistant/search?"))?.header).toBe("assistant");
      expect(document.querySelectorAll('[role="radio"]')).toHaveLength(1);
      pick("Project notes");
      expect(document.querySelector('[role="radio"][aria-checked="true"]')?.textContent).toContain("Project notes");
      expect(ask.value).toBe("Read this first");
      expect(calls.some((c) => c.method === "POST")).toBe(false);
      expect(navigate).not.toHaveBeenCalled();
      expect(onClose).not.toHaveBeenCalled();
    } finally {
      Object.assign(getState(), { features: old });
    }
  });

  it("is picked by default and checked, without marking the item done", () => {
    act(() => root.render(<HandOffDialog item={item("assistant")} onClose={() => {}} />));
    const radios = [...document.body.querySelectorAll('[role="radio"]')];
    expect(radios[0].textContent).toContain("Persona（主对话）");
    expect(radios[0].getAttribute("aria-checked")).toBe("true");
    expect(radios[1].textContent).toContain("Persona（新对话）");
    expect(doneBox().checked).toBe(false);
  });

  it("hands the item to the default's manager, which sends it to the main conversation, and opens it", async () => {
    const onClose = vi.fn();
    act(() => root.render(<HandOffDialog item={item("assistant")} onClose={onClose} />));
    await send(handedOff);
    const handOff = handOffs()[0];
    const body = handOff.body as { text: string; client_id: string };
    expect(body.text).toContain('kind="context" title="');
    expect(body.client_id).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/);
    await vi.waitFor(() => expect(navigate).toHaveBeenCalledWith({ name: "persona", sid: "main-a" }));
    expect(onClose).toHaveBeenCalled();
    expect(calls.every((c) => c.header === null)).toBe(true);
    expect(calls.some((c) => c.url.includes("/messages") || c.url.endsWith("/assistant/conversations"))).toBe(false);
    expect(calls.some(filed)).toBe(false);
    expect(chosenManager()).toBeNull();
  });

  it("hands another manager's item to that manager and opens its conversation, the current assistant unchanged", async () => {
    act(() => root.render(<HandOffDialog item={item("m-1")} onClose={() => {}} />));
    await send(handedOff);
    expect(handOffs()[0].header).toBe("m-1");
    await vi.waitFor(() => expect(navigate).toHaveBeenCalledWith({ name: "persona", sid: "main-m1" }));
    expect(chosenManager()).toBeNull();
    expect(managerHeaderFor("/assistant/conversations/main-m1/feed")).toBe("m-1");
    // its page finds it on its own computer
    expect(adoptedConversation("main-m1")).toEqual({ machine: "mac", manager: "m-1" });
  });

  it("hands the default's item to the default's manager while another assistant is current, which stays", async () => {
    chooseManager("m-1");
    act(() => root.render(<HandOffDialog item={item("assistant")} onClose={() => {}} />));
    await send(handedOff);
    expect(handOffs()[0].header).toBeNull();
    await vi.waitFor(() => expect(navigate).toHaveBeenCalledWith({ name: "persona", sid: "main-a" }));
    expect(chosenManager()).toBe("m-1");
    expect(adoptedConversation("main-a")).toEqual({ machine: "mac", manager: "assistant" });
  });

  it("marks the item done once handed off when the user asks", async () => {
    await reloadInbox();
    act(() => root.render(<HandOffDialog item={item("assistant")} onClose={() => {}} />));
    toggleDone();
    await send(handedOff);
    await vi.waitFor(() => expect(calls.some(filed)).toBe(true));
    expect(calls.findIndex(filed)).toBeGreaterThan(calls.findIndex(handedOff));
  });

  it("keeps the retryable toast and reuses the handoff ID after a lost answer", async () => {
    let reply = { status: 502, body: { code: "assistant_in_doubt", error: "It may have gone through", delivered: "unknown" } as Record<string, unknown> };
    answerWith((url) => url.endsWith("/handoff"), () => reply);
    const onClose = vi.fn();
    act(() => root.render(<><HandOffDialog item={item("assistant")} onClose={onClose} /><HandOffToasts /></>));
    await send(handedOff);
    await vi.waitFor(() => expect(document.body.textContent).toContain("It may have gone through"));
    expect(onClose).toHaveBeenCalled();
    expect(navigate).not.toHaveBeenCalled();
    reply = { status: 409, body: { code: "refused", error: "Refused for now" } };
    await act(async () => queue.retry(queue.snapshot()[0].id));
    await vi.waitFor(() => expect(handOffs()).toHaveLength(2));
    await vi.waitFor(() => expect(document.body.textContent).toContain("Refused for now"));
    const ids = handOffs().map((c) => (c.body as { client_id: string }).client_id);
    expect(ids[1]).toBe(ids[0]);
    // An answer the hub keeps under that id: trying again is a new hand-off.
    reply = { status: 200, body: { item: item("assistant"), session: { machine_id: "mac", session_id: "main-a" } } };
    await act(async () => queue.retry(queue.snapshot()[0].id));
    await vi.waitFor(() => expect(handOffs()).toHaveLength(3));
    expect((handOffs()[2].body as { client_id: string }).client_id).not.toBe(ids[0]);
    await vi.waitFor(() => expect(onClose).toHaveBeenCalled());
    expect(calls.some((c) => c.url.includes("/messages"))).toBe(false);
  });
});

describe("Hand to AI: mark as done", () => {
  it("is off for every target until the user sets it, then keeps the user's choice", () => {
    act(() => root.render(<HandOffDialog item={item("assistant")} onClose={() => {}} />));
    expect(doneBox().checked).toBe(false);
    pick("Persona（新对话）");
    expect(doneBox().checked).toBe(false);
    pick("Existing agent");
    expect(doneBox().checked).toBe(false);
    pick("Persona（主对话）");
    expect(doneBox().checked).toBe(false);
    toggleDone();
    expect(doneBox().checked).toBe(true);
    pick("Persona（新对话）");
    pick("Existing agent");
    pick("Persona（主对话）");
    expect(doneBox().checked).toBe(true);
    toggleDone();
    pick("Persona（新对话）");
    pick("Existing agent");
    expect(doneBox().checked).toBe(false);
  });
});

describe("Hand to AI: an existing agent", () => {
  it("marks the item done once the message got there when the user asks", async () => {
    await reloadInbox();
    act(() => root.render(<HandOffDialog item={item("assistant")} onClose={() => {}} />));
    pick("Existing agent");
    expect(doneBox().checked).toBe(false);
    toggleDone();
    await send(sentTo("s-agent"));
    await vi.waitFor(() => expect(calls.some(filed)).toBe(true));
    expect(calls.findIndex(filed)).toBeGreaterThan(calls.findIndex(sentTo("s-agent")));
  });
});

describe("Hand to AI: an older hub or manager", () => {
  it("sends the item to the main conversation as before and opens it", async () => {
    olderHub();
    act(() => root.render(<HandOffDialog item={item("m-1")} onClose={() => {}} />));
    await send(sentTo("main-m1"));
    const message = calls.find(sentTo("main-m1"))!;
    expect((message.body as { text: string }).text).toContain('kind="context" title="');
    expect(calls.find((c) => c.url === "/api/v1/assistant")).toMatchObject({ header: "m-1" });
    expect(calls.some((c) => c.url.endsWith("/assistant/conversations"))).toBe(false);
    expect(navigate).toHaveBeenCalledWith({ name: "persona", sid: "main-m1" });
    expect(chosenManager()).toBeNull();
  });

  it("marks the item done only once the message got there, when asked to", async () => {
    await reloadInbox();
    olderHub();
    const fetcher = vi.mocked(fetch);
    const answer = fetcher.getMockImplementation()!;
    let deliver!: () => void;
    const delivered = new Promise<void>((r) => (deliver = r));
    fetcher.mockImplementation(async (url, init) => {
      const reply = await answer(url, init);
      if (String(url) === "/api/v1/sessions/mac/main-a/messages") await delivered;
      return reply;
    });
    act(() => root.render(<HandOffDialog item={item("assistant")} onClose={() => {}} />));
    toggleDone();
    await send(sentTo("main-a"));
    await act(async () => {});
    expect(calls.some(filed)).toBe(false);
    deliver();
    await vi.waitFor(() => expect(calls.some(filed)).toBe(true));
  });

  it("leaves the item open when the message didn't get there", async () => {
    await reloadInbox();
    olderHub();
    answerWith((url) => url === "/api/v1/sessions/mac/main-a/messages", () => ({ status: 409, body: { code: "refused", error: "Refused" } }));
    act(() => root.render(<HandOffDialog item={item("assistant")} onClose={() => {}} />));
    toggleDone();
    await send(sentTo("main-a"));
    await vi.waitFor(() => expect(navigate).toHaveBeenCalledWith({ name: "persona", sid: "main-a" }));
    await act(async () => {});
    expect(calls.some(filed)).toBe(false);
  });

  it("starts the manager's main conversation with the item when it has none", async () => {
    olderHub();
    mains["m-1"] = undefined;
    act(() => root.render(<HandOffDialog item={item("m-1")} onClose={() => {}} />));
    await send((c) => c.url.endsWith("/assistant/conversations"));
    expect(started()).toMatchObject({ method: "POST", header: "m-1", body: { main: true } });
    expect((started().body as { prompt: string }).prompt).toContain('kind="context" title="');
    await vi.waitFor(() => expect(navigate).toHaveBeenCalledWith({ name: "persona", sid: "s-new" }));
    expect(managerHeaderFor("/assistant/conversations/s-new/feed")).toBe("m-1");
  });

  it("shows a retryable failure when the manager cannot be read", async () => {
    olderHub();
    answerWith((url) => url.endsWith("/assistant"), () => ({ status: 503, body: { code: "assistant_offline", error: "Assistant temporarily unavailable" } }));
    const onClose = vi.fn();
    act(() => root.render(<><HandOffDialog item={item("m-1")} onClose={onClose} /><HandOffToasts /></>));
    await send((c) => c.url === "/api/v1/assistant");
    await vi.waitFor(() => expect(document.body.textContent).toContain(t("lib-api.manager_offline")));
    expect(onClose).toHaveBeenCalled();
    expect(navigate).not.toHaveBeenCalled();
    expect(chosenManager()).toBeNull();
    expect(calls.some((c) => c.url.includes("/messages") || c.url.endsWith("/assistant/conversations"))).toBe(false);
  });
});

describe("Hand to AI: a new conversation", () => {
  it("names nothing for an item stamped with the default and nothing picked (one manager)", async () => {
    act(() => root.render(<HandOffDialog item={item("assistant")} onClose={() => {}} />));
    pick("Persona（新对话）");
    await send((c) => c.url.endsWith("/assistant/conversations"));
    expect(calls.every((c) => c.header === null)).toBe(true);
    expect(started().body).toEqual({ prompt: expect.any(String) });
    expect(chosenManager()).toBeNull();
    expect(handOffs()).toHaveLength(0);
  });

  it("starts with the item's manager and sends the conversation's requests there, the current assistant unchanged", async () => {
    act(() => root.render(<HandOffDialog item={item("m-1")} onClose={() => {}} />));
    pick("Persona（新对话）");
    await send((c) => c.url.endsWith("/assistant/conversations"));
    expect(calls[0]).toMatchObject({ url: "/api/v1/inbox/lark:f1:1?handoff_conversations=all&handoff_resume=1", header: "m-1" });
    expect(started().header).toBe("m-1");
    await vi.waitFor(() => expect(navigate).toHaveBeenCalledWith({ name: "persona", sid: "s-new" }));
    expect(chosenManager()).toBeNull();
    expect(managerHeaderFor("/assistant/conversations/s-new/feed")).toBe("m-1");
    expect(adoptedConversation("s-new")).toEqual({ machine: "mac", manager: "m-1" });
  });

  it("starts another manager's while a third is current, which stays", async () => {
    chooseManager("m-2");
    act(() => root.render(<HandOffDialog item={item("m-1")} onClose={() => {}} />));
    pick("Persona（新对话）");
    await send((c) => c.url.endsWith("/assistant/conversations"));
    expect(started().header).toBe("m-1");
    await vi.waitFor(() => expect(navigate).toHaveBeenCalledWith({ name: "persona", sid: "s-new" }));
    expect(chosenManager()).toBe("m-2");
  });

  it("leaves the item open by default", async () => {
    await reloadInbox();
    act(() => root.render(<HandOffDialog item={item("assistant")} onClose={() => {}} />));
    pick("Persona（新对话）");
    expect(doneBox().checked).toBe(false);
    await send((c) => c.url.endsWith("/assistant/conversations"));
    await vi.waitFor(() => expect(navigate).toHaveBeenCalledWith({ name: "persona", sid: "s-new" }));
    expect(calls.some(filed)).toBe(false);
  });

  it("marks the item done when the user asks", async () => {
    await reloadInbox();
    act(() => root.render(<HandOffDialog item={item("assistant")} onClose={() => {}} />));
    pick("Persona（新对话）");
    toggleDone();
    await send((c) => c.url.endsWith("/assistant/conversations"));
    await vi.waitFor(() => expect(calls.some(filed)).toBe(true));
    expect(calls.findIndex(filed)).toBeGreaterThan(calls.findIndex((c) => c.url.endsWith("/assistant/conversations")));
  });
});
