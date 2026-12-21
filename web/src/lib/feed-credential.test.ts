// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { credentialOwner, getToken, handleUnauthorized, setPairedToken, setToken } from "./api";
import { applyBlock, getCards, resetCards, setHub, submitAction, updateDraft } from "./assistant-views";
import { dismissMessage, sendRoutedAnswer } from "./feed-actions";
import { getFeedState, loadEarlierFeed, loadFeed, receiveFeedItems, recordPlanDecision, retainFeedConversation, setRoute, type FeedItem } from "./feed";
import { BUILTIN_MANAGER, noteConversation, resetManagerChoice } from "./manager-choice";
import { resetRoster, setRoster, type Manager } from "./managers";

const legacy: Manager = { id: BUILTIN_MANAGER, name: "Assistant", online: true };
const tailManager: Manager = { id: "tail", name: "Tail", online: true, feed_tail: true };
const item = (conversation: string, id: string, at = "2026-12-14T00:00:00Z"): FeedItem => ({ id, conversation, at, kind: "notice", body: { text: id } });
const items = (conversation: string, count: number) => Array.from({ length: count }, (_, i) => item(conversation, `item-${i}`, new Date(Date.UTC(2026, 11, 14, 0, 0, i)).toISOString()));
const defer = <T,>() => {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((r) => { resolve = r; });
  return { promise, resolve };
};
let offUnauthorized: () => void;

beforeEach(() => {
  localStorage.clear();
  resetCards();
  resetRoster();
  resetManagerChoice();
  setPairedToken("test");
  credentialOwner();
  offUnauthorized = handleUnauthorized(() => setToken(""));
});

afterEach(() => {
  offUnauthorized();
  resetCards();
  resetRoster();
  resetManagerChoice();
  vi.unstubAllGlobals();
  localStorage.clear();
});

function roster(conversation: string, manager: Manager = legacy) {
  setRoster({ managers: [manager], default: manager.id });
  noteConversation(conversation, manager.id);
}

describe("feed and card credential isolation", () => {
  it.each(["logout", "same-token pairing"] as const)("clears every private projection on %s", async (mode) => {
    const conversation = `private-${mode}`;
    roster(conversation);
    vi.stubGlobal("fetch", vi.fn(() => Promise.resolve(Response.json({ items: [item(conversation, "private-feed")], next_cursor: "" }))));
    await loadFeed(conversation);
    recordPlanDecision({ id: `plan-${mode}`, conversation, tasks: [], state: "open" }, BUILTIN_MANAGER);
    setRoute(conversation, "todo-private");
    setHub("hub-a");
    applyBlock(conversation, "private-block");
    updateDraft(conversation, "private-card", (draft) => ({ ...draft, values: { secret: "private words" } }));
    expect(getFeedState().feeds[conversation]).toHaveLength(1);
    expect(getCards().drafts).not.toEqual({});

    if (mode === "logout") setToken("");
    else setPairedToken("test");
    expect(getFeedState()).toEqual({ feeds: {}, beforeClearFeeds: {}, plans: {}, taskCards: {}, trays: {}, routes: {}, busy: {}, later: {} });
    expect(getCards()).toEqual({ hub: "", conversations: {}, drafts: {} });
  });

  it("does not resurrect a card draft when its old submit ends in 401", async () => {
    const conversation = "submit-401";
    const response = defer<Response>();
    vi.stubGlobal("fetch", vi.fn(() => response.promise));
    setHub("hub-a");
    const submitted = submitAction(conversation, "card", { action: "reply", page: "", values: { secret: "old login" }, expectedVersion: 1, confirmed: false });
    await Promise.resolve();
    response.resolve(Response.json({ error: "expired" }, { status: 401 }));
    expect(await submitted).toBe("failed");
    expect(getCards()).toEqual({ hub: "", conversations: {}, drafts: {} });
  });

  it("lets a new credential load the same conversation and drops the older response", async () => {
    const conversation = "credential-aba";
    roster(conversation);
    const reads: { resolve: (value: Response) => void }[] = [];
    vi.stubGlobal("fetch", vi.fn(() => {
      const pending = defer<Response>();
      reads.push(pending);
      return pending.promise;
    }));
    const oldRead = loadFeed(conversation);
    await Promise.resolve();
    expect(reads).toHaveLength(1);

    setPairedToken("replacement");
    const newRead = loadFeed(conversation);
    await Promise.resolve();
    expect(reads).toHaveLength(2);
    reads[1].resolve(Response.json({ items: [item(conversation, "new-login")], next_cursor: "" }));
    await newRead;
    reads[0].resolve(Response.json({ items: [item(conversation, "old-login")], next_cursor: "" }));
    await oldRead;
    expect(getFeedState().feeds[conversation]?.map((entry) => entry.id)).toEqual(["new-login"]);
  });
  it("does not revive an old draft when its dismiss response arrives after logout", async () => {
    const conversation = "dismiss-after-logout";
    roster(conversation);
    const response = defer<Response>();
    vi.stubGlobal("fetch", vi.fn(() => response.promise));
    const card: FeedItem = { ...item(conversation, "draft-card"), kind: "message", ref: "inbox-private", body: { draft: "private draft" } };
    const dismissed = dismissMessage(card);
    await Promise.resolve();
    setToken("");
    response.resolve(Response.json({ item: { ...card, body: { dismissed_at: "2026-12-14T01:00:00Z", dismissal_id: "receipt" } }, dismissal_id: "receipt" }));
    expect(await dismissed).toBeUndefined();
    expect(getFeedState()).toEqual({ feeds: {}, beforeClearFeeds: {}, plans: {}, taskCards: {}, trays: {}, routes: {}, busy: {}, later: {} });
  });
  it("does not post a routed reply after its click credential retires", async () => {
    const conversation = "route-after-logout";
    const owner = credentialOwner(), token = getToken();
    setPairedToken("replacement");
    const fetcher = vi.fn();
    vi.stubGlobal("fetch", fetcher);
    const route = { todoId: "todo-old", askedAt: "2026-12-14T00:00:00Z" };
    expect(await sendRoutedAnswer(conversation, "old words", undefined, route, owner, token)).toBeUndefined();
    expect(fetcher).not.toHaveBeenCalled();
  });
});

describe("feed lifecycle memory bounds", () => {
  it("caps an unmounted conversation when its large initial load finishes", async () => {
    const conversation = "cap-after-load";
    roster(conversation);
    vi.stubGlobal("fetch", vi.fn(() => Promise.resolve(Response.json({ items: items(conversation, 2001), next_cursor: "" }))));
    await loadFeed(conversation);
    expect(getFeedState().feeds[conversation]).toHaveLength(2000);
    expect(getFeedState().feeds[conversation][0].id).toBe("item-1");
  });

  it("caps a mounted tail without losing its older cursor", async () => {
    const conversation = "cap-mounted-tail";
    roster(conversation, tailManager);
    const original = items(conversation, 2001);
    const fetcher = vi.fn((input: string) => {
      const url = new URL(String(input), "http://hub");
      if (url.searchParams.get("older_cursor")) return Promise.resolve(Response.json({ items: [item(conversation, "older-history", "2026-12-13T23:00:00Z")], next_cursor: "" }));
      return Promise.resolve(Response.json({ items: original, watermark: "2026-12-14T00:40:00Z", older_cursor: "older-1" }));
    });
    vi.stubGlobal("fetch", fetcher);
    const release = retainFeedConversation(conversation);
    await loadFeed(conversation);
    expect(getFeedState().feeds[conversation]).toHaveLength(2000);
    expect(getFeedState().feeds[conversation][0].id).toBe("item-1");

    await loadEarlierFeed(conversation, Date.parse(original[0].at));
    expect(fetcher.mock.calls.some(([input]) => String(input).includes("older_cursor=older-1"))).toBe(true);
    expect(getFeedState().feeds[conversation]).toHaveLength(2001);
    expect(getFeedState().feeds[conversation][0].id).toBe("older-history");

    receiveFeedItems([item(conversation, "new-live", "2026-12-14T01:00:00Z")]);
    expect(getFeedState().feeds[conversation]).toHaveLength(2002);
    expect(getFeedState().feeds[conversation][0].id).toBe("older-history");
    expect(getFeedState().feeds[conversation].at(-1)?.id).toBe("new-live");
    release();
    expect(getFeedState().feeds[conversation].length).toBeLessThanOrEqual(2000);
  });

  it("keeps legacy history readable while mounted and caps after the last release", async () => {
    const conversation = "cap-legacy-release";
    roster(conversation);
    vi.stubGlobal("fetch", vi.fn(() => Promise.resolve(Response.json({ items: items(conversation, 2001), next_cursor: "" }))));
    const first = retainFeedConversation(conversation);
    const second = retainFeedConversation(conversation);
    await loadFeed(conversation);
    expect(getFeedState().feeds[conversation]).toHaveLength(2001);
    first();
    expect(getFeedState().feeds[conversation]).toHaveLength(2001);
    second();
    expect(getFeedState().feeds[conversation]).toHaveLength(2000);
  });
});
