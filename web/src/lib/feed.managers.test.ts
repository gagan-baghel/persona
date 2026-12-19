// @vitest-environment jsdom
// What a conversation's feed offers is its manager's (docs/assistant/managers.md "Clients"): a plan's Start / Don't start
// and a briefing question's Handled name the conversation's manager, since their routes name no conversation and the
// hub would otherwise take them to the default; the default's conversation names none, whichever assistant is current.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { conversationHeaders, getFeedState, loadEarlierFeed, loadFeed, type FeedItem, type FeedPage, type TaskPlan } from "./feed";
import { dismissPlan, handledLater, startPlan } from "./feed-actions";
import { chooseManager, noteConversation, resetManagerChoice, setRosterDefault } from "./manager-choice";
import { resetRoster, setRoster } from "./managers";
import { getState, reset } from "./store";
import type { Session } from "./types";

const calls: { url: string; method: string; header: string | null }[] = [];
const feedReplies: FeedPage[] = [];
const plan = (conversation: string, id = `p-${conversation}`): TaskPlan => ({ id, conversation, tasks: [], state: "open" });

beforeEach(() => {
  calls.length = 0;
  feedReplies.length = 0;
  reset();
  resetManagerChoice();
  setRosterDefault("assistant");
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    calls.push({ url, method: init?.method ?? "GET", header: new Headers(init?.headers).get("X-Persona-Manager") });
    let body = {};
    if (url.includes("/task-plans/")) body = { plan: { ...plan("c"), id: url.split("/")[4], state: "started" } };
    if (url.includes("/todos")) body = { todos: [] };
    if (url.split("?")[0].endsWith("/feed")) body = feedReplies.shift() ?? {};
    return { ok: true, status: 200, text: async () => JSON.stringify(body), headers: new Headers() } as Response;
  }));
});
afterEach(() => {
  reset();
  resetRoster();
  resetManagerChoice();
  vi.unstubAllGlobals();
});

const named = (path: string) => calls.find((c) => c.url === `/api/v1${path}` && c.method === "POST")?.header;

describe("a conversation's plans and questions", () => {
  it("name the manager a page noted for the conversation (the current assistant's own, or a hand-off's)", async () => {
    chooseManager("m-work");
    noteConversation("work-main", "m-work");
    await startPlan(plan("work-main"), false);
    await dismissPlan(plan("work-main", "p-2"));
    await handledLater("q-1", "work-main");
    expect(named("/task-plans/p-work-main/start")).toBe("m-work");
    expect(named("/task-plans/p-2/dismiss")).toBe("m-work");
    expect(named("/later/q-1/handled")).toBe("m-work");
  });

  it("name the manager the hub's sessions list has the conversation under (opened from a link)", async () => {
    Object.assign(getState(), { sessions: { mac: [{ machine_id: "mac", session_id: "listed", manager: "m-home", assistant: true } as Session] } });
    await startPlan(plan("listed"), false);
    expect(named("/task-plans/p-listed/start")).toBe("m-home");
  });

  it("name none for the default's conversation, even with another assistant current", async () => {
    chooseManager("m-work");
    Object.assign(getState(), { sessions: { hub: [{ machine_id: "hub", session_id: "default-main", manager: "assistant", assistant: true } as Session] } });
    await startPlan(plan("default-main"), false);
    expect(named("/task-plans/p-default-main/start")).toBeNull();
    expect(conversationHeaders("unknown")).toBeUndefined();
  });
});

describe("reading a conversation's feed", () => {
  const listed = (manager: string) => Object.assign(getState(), { sessions: { hub: [{ machine_id: "hub", session_id: "c1", manager, assistant: true } as Session] } });
  const feedHeader = () => calls.find((c) => c.url.startsWith("/api/v1/assistant/conversations/c1/feed"))?.header;

  it("names none with one assistant, whose row says it is the default's", async () => {
    listed("assistant");
    await loadFeed("c1");
    expect(feedHeader()).toBeNull();
  });

  it("names none for the default's conversation among several assistants", async () => {
    chooseManager("m-work");
    listed("assistant");
    await loadFeed("c1");
    expect(feedHeader()).toBeNull();
  });

  it("names the manager of another assistant's conversation", async () => {
    listed("m-home");
    await loadFeed("c1");
    expect(feedHeader()).toBe("m-home");
  });

  const tailRoster = {
    default: "assistant",
    managers: [
      { id: "assistant", name: "Default", online: true, feed_tail: true },
      { id: "m-home", name: "Home", online: true, feed_tail: true },
      { id: "m-work", name: "Work", online: true },
    ],
  };
  const feedPath = "/api/v1/assistant/conversations/c1/feed";
  const feedRequests = () => calls.filter(({ url }) => url.startsWith(`${feedPath}?`)).map(({ url, header }) => [url, header] as const);
  const at = "2026-11-10T08:31:00Z";

  it("takes 40 timeline entries when the hub identifies the main conversation", async () => {
    setRoster(tailRoster);
    listed("m-home");
    getState().assistant = { machine_id: "hub", main: "c1", conversations: [] };
    feedReplies.push({ items: [], watermark: at, older_cursor: "history" }, { items: [] });
    await loadFeed("c1");
    await loadEarlierFeed("c1", Date.parse(at));
    expect(feedRequests().map(([url, manager]) => {
      const { searchParams: params } = new URL(url, "http://localhost");
      return { tail: params.get("tail"), older: params.get("older_cursor"), manager };
    })).toEqual([
      { tail: "40", older: null, manager: "m-home" },
      { tail: null, older: "history", manager: "m-home" },
    ]);
  });

  it.each(["assistant", "m-home"])("pins every tail page to the conversation's manager %s across a default change", async (manager) => {
    setRoster(tailRoster);
    chooseManager("m-work");
    listed(manager);
    feedReplies.push(
      { items: [], watermark: at, pending_cursor: "pending", older_cursor: "history" },
      { items: [] },
      { items: [], next_cursor: "" },
      { items: [] },
    );
    await loadFeed("c1");
    setRoster({ ...tailRoster, default: "m-work" });
    await loadFeed("c1");
    await loadEarlierFeed("c1", Date.parse(at));
    expect(feedRequests()).toEqual([
      [`${feedPath}?tail=200&plans=ref`, manager],
      [`${feedPath}?pending_cursor=pending&plans=ref`, manager],
      [`${feedPath}?paginate=1&since=${encodeURIComponent(at)}`, manager],
      [`${feedPath}?older_cursor=history&plans=ref`, manager],
    ]);
  });

  it("falls back to the legacy request when the advertised tail responds without a watermark", async () => {
    setRoster(tailRoster);
    listed("assistant");
    const item: FeedItem = { id: "legacy", conversation: "c1", at, kind: "notice" };
    feedReplies.push(
      { items: [{ ...item, id: "ignored-tail" }], older_cursor: "ignored" },
      { items: [item], next_cursor: "" },
      { items: [], next_cursor: "" },
    );
    await loadFeed("c1");
    await loadEarlierFeed("c1", Date.parse(at));
    await loadFeed("c1");
    expect(getFeedState().feeds.c1).toEqual([item]);
    expect(feedRequests()).toEqual([
      [`${feedPath}?tail=200&plans=ref`, "assistant"],
      [`${feedPath}?paginate=1`, null],
      [`${feedPath}?paginate=1&since=${encodeURIComponent(at)}`, null],
    ]);
  });
});
