// @vitest-environment jsdom
// Inbox scopes (#21259, docs/assistant/inbox.md "Channels and scopes"): the scopes read defensively, sectioned by
// provider, the scope a session stands for, the waiting Agents a scope shows, what every scoped answer does to the state,
// and the store's requests: the scoped list asked whole (scope and sources=all, never since or cursor), the manager named
// only with several, pushes coalesced, an answer to an earlier pick dropped, and a pick never dropped for being missing
// from the scopes' list.
import { act, createElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Interaction } from "./types";

type Reply = { status: number; body?: unknown; etag?: string; code?: string; network?: boolean };
type Listener = (msg: Record<string, unknown>) => void;
const hub = vi.hoisted(() => ({
  calls: [] as { path: string; headers: Record<string, string> }[],
  // the hub's answer to each request; a test sets its own
  answer: (() => Promise.resolve({ status: 200, body: {} })) as (path: string) => Promise<Reply>,
  listeners: new Map<string, Listener[]>(),
}));
vi.mock("./store", async (orig) => ({
  ...(await orig<typeof import("./store")>()),
  onHubEvent: (type: string, l: Listener) => {
    hub.listeners.set(type, [...(hub.listeners.get(type) ?? []), l]);
    return () => void hub.listeners.set(type, (hub.listeners.get(type) ?? []).filter((x) => x !== l));
  },
}));
vi.mock("./api", async (orig) => {
  const m = await orig<typeof import("./api")>();
  return {
    ...m,
    api: async (path: string, init?: { headers?: Record<string, string>; onResponse?: (h: Headers, status: number) => void }) => {
      hub.calls.push({ path, headers: { ...init?.headers } });
      const r = await hub.answer(path);
      if (r.network) throw new TypeError("Failed to fetch");
      if (r.status >= 400) throw new m.ApiError(r.status, "refused", { error: "refused", ...(r.code && { code: r.code }) });
      init?.onResponse?.(new Headers(r.etag ? { ETag: r.etag } : {}), r.status);
      return r.status === 304 ? {} : r.body;
    },
  };
});

import { activateInboxScopes, chooseScope, getInboxScopes, loadScopes, parseScopes, parseUnavailable, reloadScoped, resetInboxScopesForTests, SCOPE_KEY, SCOPE_POLL_MS, scopedOutcome, scopeForSession, scopeSections, scopeWaiting, useInboxScopePolling, useInboxScopeRows, type InboxScope, type InboxScopeState, type ScopedResult } from "./inbox-scopes";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const flush = async () => {
  for (let i = 0; i < 30; i++) await Promise.resolve();
};
const reviewer: InboxScope = { id: "ext.id/agents/agent:reviewer", name: "Reviewer", provider: "Agents", provider_id: "ext.id/agents", session: { machine_id: "m1", session_id: "s1" } };
const release: InboxScope = { id: "ext.id/agents/agent:release", name: "Release bot", provider: "Agents", provider_id: "ext.id/agents" };
const projects: InboxScope = { id: "ext.id/projects/web", name: "Web app", provider: "Projects", provider_id: "ext.id/projects" };
const scoped = (ids: string[], name = "Reviewer") => ({ items: ids.map((id) => ({ id })), scope: { id: reviewer.id, name, channels: [] } });
/** The hub: the scopes listed, and the scoped list's answers in turn (the last one repeats). */
const serve = (scopes: unknown, ...lists: Reply[]) => {
  hub.answer = (path) => {
    if (path === "/inbox/scopes") return Promise.resolve({ status: 200, body: scopes });
    return Promise.resolve(lists.length > 1 ? lists.shift()! : lists[0] ?? { status: 200, body: scoped([]) });
  };
};
const scopedCalls = () => hub.calls.filter((c) => c.path.startsWith("/inbox?"));

beforeEach(() => {
  hub.calls = [];
  hub.listeners.clear();
  hub.answer = () => Promise.resolve({ status: 200, body: {} });
  localStorage.clear();
  resetInboxScopesForTests();
});

describe("what the hub says, read defensively", () => {
  it("takes only {scopes: [...]}, and leaves out an entry that does not hold", () => {
    for (const raw of [{}, null, "x", { scopes: "x" }, { scopes: null }, []]) expect(parseScopes(raw)).toEqual([]);
    expect(parseScopes({ scopes: [
      { id: reviewer.id, name: "Reviewer", provider: "Agents", provider_id: "ext.id/agents", session: { machine_id: "m1", session_id: "s1" } },
      { id: "no-name", provider: "Agents" },
      { name: "no id" },
      { id: "half-session", name: "Half", provider: "Agents", session: { machine_id: "m1" } },
      { id: "older", name: "Older hub", provider: "Agents" },
      "junk",
    ] })).toEqual([
      reviewer,
      { id: "half-session", name: "Half", provider: "Agents" },
      { id: "older", name: "Older hub", provider: "Agents" },
    ]);
    expect(parseUnavailable({ scopes: [], unavailable: [{ provider_id: "ext.id/agents", provider: "Agents" }, { provider: "no id" }] })).toEqual([{ provider_id: "ext.id/agents", provider: "Agents" }]);
    expect(parseUnavailable({ scopes: [] })).toEqual([]);
  });

  it("sections by provider_id, titled by provider, in the order they first show up; one provider has no titles", () => {
    expect(scopeSections([reviewer, release])).toEqual([{ key: "ext.id/agents", provider: null, scopes: [reviewer, release] }]);
    const twin = { ...projects, provider: "Agents", provider_id: "other.ext/agents" };
    expect(scopeSections([reviewer, twin, release]).map((s) => [s.key, s.provider, s.scopes.map((x) => x.name)])).toEqual([
      ["ext.id/agents", "Agents", ["Reviewer", "Release bot"]],
      ["other.ext/agents", "Agents", ["Web app"]],
    ]);
    // a hub without provider_id: by provider's name
    const bare = (s: InboxScope) => ({ ...s, provider_id: undefined });
    expect(scopeSections([bare(projects), bare(reviewer), bare(release)]).map((s) => [s.key, s.provider])).toEqual([["Projects", "Projects"], ["Agents", "Agents"]]);
    expect(scopeSections([])).toEqual([]);
  });

  it("finds the first scope that stands for a session", () => {
    const again = { ...release, id: "x", session: { machine_id: "m1", session_id: "s1" } };
    expect(scopeForSession([release, reviewer, again], "m1", "s1")).toBe(reviewer);
    expect(scopeForSession([release, reviewer], "m1", "s2")).toBeUndefined();
  });

  it("shows the waiting Agents of the session a scope stands for, and none under any other scope", () => {
    const own = { id: "a", machine_id: "m1", session_id: "s1" } as Interaction;
    const child = { id: "b", machine_id: "m1", session_id: "c1", folded_under: "s1" } as Interaction;
    const other = { id: "c", machine_id: "m2", session_id: "s1" } as Interaction;
    const agents = [own, child, other];
    expect(scopeWaiting(agents, null)).toBe(agents);
    expect(scopeWaiting(agents, reviewer)).toEqual([own, child]);
    expect(scopeWaiting(agents, release)).toEqual([]);
  });
});

describe("what a scoped answer does (scopedOutcome)", () => {
  const picked: InboxScopeState = { ...getInboxScopes(), manager: "", pick: reviewer, status: "loading", epoch: 4 };
  const shown = { ...picked, members: new Set(["a", "b"]), status: "ok" as const };
  const ok = (body: unknown, epoch = 4): ScopedResult => ({ kind: "ok", epoch, body });
  const failed = (status: number, code?: string, epoch = 4): ScopedResult => ({ kind: "error", epoch, status, code, error: "x" });

  it("200 with the scope: its items are the rows, and the pick takes its name", () => {
    const out = scopedOutcome(picked, { ...ok(scoped(["a", "c"], "Reviewer (renamed)")), etag: 'W/"s1"' } as ScopedResult);
    expect([...out.state.members!]).toEqual(["a", "c"]);
    expect([out.state.status, out.state.pick?.name, out.state.pick?.id, out.state.etag, out.reloadScopes]).toEqual(["ok", "Reviewer (renamed)", reviewer.id, 'W/"s1"', false]);
  });

  it("304: what was read stands", () => {
    const out = scopedOutcome(shown, { kind: "not_modified", epoch: 4 });
    expect(out.state.members).toBe(shown.members);
    expect(out.state.status).toBe("ok");
  });

  it("200 without the scope (a manager from before scopes): back to all channels, the scopes read again, and said", () => {
    const out = scopedOutcome(shown, ok({ items: [{ id: "a" }, { id: "z" }] }));
    expect([out.state.pick, out.state.members, out.state.status, out.state.gone, out.reloadScopes]).toEqual([null, null, "idle", { name: "Reviewer", seq: 1 }, true]);
    expect(out.state.epoch).toBe(5);
  });

  it("404 not_found (the scope is gone) or no_manager: back to all channels, the scopes read again, and said", () => {
    for (const code of ["not_found", "no_manager"]) {
      const out = scopedOutcome(shown, failed(404, code));
      expect([out.state.pick, out.state.members, out.state.gone?.name, out.reloadScopes]).toEqual([null, null, "Reviewer", true]);
    }
    // said again for each time it happens
    expect(scopedOutcome({ ...shown, gone: { name: "Old", seq: 3 } }, failed(404, "not_found")).state.gone).toEqual({ name: "Reviewer", seq: 4 });
  });

  it("503 scope_unavailable, a timeout, the network or another error: the rows stay, and it says so", () => {
    expect(scopedOutcome(shown, failed(503, "scope_unavailable")).state).toMatchObject({ pick: reviewer, members: shown.members, status: "unavailable" });
    for (const r of [failed(0), failed(500), failed(502), failed(404), failed(404, "other"), failed(401)]) {
      const out = scopedOutcome(shown, r);
      expect([out.state.pick, out.state.members, out.state.status, out.reloadScopes]).toEqual([reviewer, shown.members, "failed", false]);
    }
  });

  it("a first read that fails keeps the pick and no rows of its own: every row stays in sight", () => {
    const out = scopedOutcome(picked, failed(503, "scope_unavailable"));
    expect([out.state.pick, out.state.members, out.state.status]).toEqual([reviewer, null, "unavailable"]);
  });

  it("drops an answer to an earlier pick, and anything with nothing picked", () => {
    expect(scopedOutcome(shown, ok(scoped(["z"]), 3)).state).toBe(shown);
    expect(scopedOutcome(shown, failed(404, "not_found", 3)).state).toBe(shown);
    const none = { ...shown, pick: null };
    expect(scopedOutcome(none, ok(scoped(["z"]))).state).toBe(none);
  });
});

describe("the store", () => {
  it("reads the scopes without naming a manager when there is one, and its scoped list whole", async () => {
    serve({ scopes: [reviewer, release] }, { status: 200, body: scoped(["a"]) });
    activateInboxScopes("");
    await flush();
    expect(hub.calls).toEqual([{ path: "/inbox/scopes", headers: {} }]);
    expect(getInboxScopes()).toMatchObject({ manager: "", scopes: [reviewer, release], support: "yes", pick: null, status: "idle" });
    chooseScope(reviewer);
    expect(getInboxScopes().status).toBe("loading");
    await flush();
    const [call] = scopedCalls();
    expect(call.path).toBe("/inbox?sources=all&scope=ext.id%2Fagents%2Fagent%3Areviewer");
    const q = new URLSearchParams(call.path.slice(call.path.indexOf("?") + 1));
    expect([q.get("scope"), q.get("sources"), q.has("since"), q.has("cursor")]).toEqual([reviewer.id, "all", false, false]);
    expect(call.headers).toEqual({});
    expect(getInboxScopes()).toMatchObject({ status: "ok", busy: false });
    expect([...getInboxScopes().members!]).toEqual(["a"]);
    // kept on this device, by manager ("" with one)
    expect(JSON.parse(localStorage.getItem(SCOPE_KEY)!)).toEqual({ "": reviewer });
  });

  it("names the manager on both requests when there are several", async () => {
    serve({ scopes: [reviewer] }, { status: 200, body: scoped(["a"]) });
    activateInboxScopes("m-1");
    await flush();
    chooseScope(reviewer);
    await flush();
    expect(hub.calls.map((c) => [c.path.split("?")[0], c.headers["X-Persona-Manager"]])).toEqual([["/inbox/scopes", "m-1"], ["/inbox", "m-1"]]);
    expect(JSON.parse(localStorage.getItem(SCOPE_KEY)!)).toEqual({ "m-1": reviewer });
  });

  it("brings the kept pick back, and keeps it while the scopes' list lacks it (its provider not there just now)", async () => {
    localStorage.setItem(SCOPE_KEY, JSON.stringify({ "": reviewer, "m-2": release }));
    serve({ scopes: [projects], unavailable: [{ provider_id: "ext.id/agents", provider: "Agents" }] }, { status: 200, body: scoped(["a", "b"]) });
    activateInboxScopes("");
    expect(getInboxScopes()).toMatchObject({ pick: reviewer, status: "loading" });
    await flush();
    expect(getInboxScopes()).toMatchObject({ pick: reviewer, status: "ok", scopes: [projects], unavailable: [{ provider_id: "ext.id/agents", provider: "Agents" }] });
    expect(scopedCalls()).toHaveLength(1);
    // the scopes read again without it: still picked
    serve({ scopes: [] }, { status: 200, body: scoped(["a", "b"]) });
    await loadScopes(true);
    await flush();
    expect(getInboxScopes().pick).toEqual(reviewer);
    expect(JSON.parse(localStorage.getItem(SCOPE_KEY)!)).toEqual({ "": reviewer, "m-2": release });
  });

  it("a hub without scopes (404 / 405): none offered, and a kept pick stays; only the scoped list's answer drops it", async () => {
    for (const status of [404, 405]) {
      resetInboxScopesForTests();
      localStorage.setItem(SCOPE_KEY, JSON.stringify({ "": reviewer }));
      hub.answer = (path) => Promise.resolve(path === "/inbox/scopes" ? { status } : { status: 200, body: scoped(["a"]) });
      activateInboxScopes("");
      await flush();
      expect(getInboxScopes()).toMatchObject({ support: "no", scopes: [], pick: reviewer, status: "ok", gone: null });
      expect([...getInboxScopes().members!]).toEqual(["a"]);
      expect(JSON.parse(localStorage.getItem(SCOPE_KEY)!)).toEqual({ "": reviewer });
    }
    // a manager from before scopes answers the scoped list whole, without `scope`: that is what drops it
    resetInboxScopesForTests();
    hub.answer = (path) => Promise.resolve(path === "/inbox/scopes" ? { status: 404 } : { status: 200, body: { items: [{ id: "a" }] } });
    activateInboxScopes("");
    await flush();
    expect(getInboxScopes()).toMatchObject({ support: "no", scopes: [], pick: null, members: null, status: "idle", gone: { name: "Reviewer", seq: 1 } });
    expect(localStorage.getItem(SCOPE_KEY)).toBeNull();
  });

  it("another failure of the scopes' read keeps the list read last", async () => {
    serve({ scopes: [reviewer] });
    activateInboxScopes("");
    await flush();
    hub.answer = () => Promise.resolve({ status: 503 });
    await loadScopes(true);
    expect(getInboxScopes()).toMatchObject({ scopes: [reviewer], support: "yes" });
  });

  it("goes back to all channels when the scope is gone, reads the scopes again and forgets the pick", async () => {
    localStorage.setItem(SCOPE_KEY, JSON.stringify({ "": reviewer }));
    serve({ scopes: [reviewer] }, { status: 404, code: "not_found" });
    activateInboxScopes("");
    await flush();
    expect(getInboxScopes()).toMatchObject({ pick: null, status: "idle", gone: { name: "Reviewer", seq: 1 } });
    expect(hub.calls.filter((c) => c.path === "/inbox/scopes")).toHaveLength(2);
    expect(localStorage.getItem(SCOPE_KEY)).toBeNull();
  });

  it("sends the list's validator back and keeps the rows on a 304", async () => {
    serve({ scopes: [reviewer] }, { status: 200, body: scoped(["a"]), etag: 'W/"s1"' }, { status: 304 });
    activateInboxScopes("");
    chooseScope(reviewer);
    await flush();
    expect(scopedCalls()[0].headers["If-None-Match"]).toBeUndefined();
    await reloadScoped();
    await flush();
    expect(scopedCalls()[1].headers["If-None-Match"]).toBe('W/"s1"');
    expect([...getInboxScopes().members!]).toEqual(["a"]);
    expect(getInboxScopes().status).toBe("ok");
  });

  it("collapses a burst of reads into one more after the one out", async () => {
    let release1!: () => void;
    hub.answer = (path) => (path === "/inbox/scopes" ? Promise.resolve({ status: 200, body: { scopes: [reviewer] } })
      : scopedCalls().length === 1 ? new Promise<Reply>((done) => (release1 = () => done({ status: 200, body: scoped(["a"]) }))) : Promise.resolve({ status: 200, body: scoped(["a", "b"]) }));
    activateInboxScopes("");
    chooseScope(reviewer);
    await flush();
    expect(scopedCalls()).toHaveLength(1);
    expect(getInboxScopes().busy).toBe(true);
    void reloadScoped();
    void reloadScoped();
    void reloadScoped();
    await flush();
    expect(scopedCalls()).toHaveLength(1);
    release1();
    await flush();
    expect(scopedCalls()).toHaveLength(2);
    expect([...getInboxScopes().members!]).toEqual(["a", "b"]);
    expect(getInboxScopes().busy).toBe(false);
  });

  it("drops the answer to a scope picked before, and asks for the one picked now", async () => {
    let first!: () => void;
    hub.answer = (path) => (path === "/inbox/scopes" ? Promise.resolve({ status: 200, body: { scopes: [reviewer, release] } })
      : path.includes(encodeURIComponent(reviewer.id)) ? new Promise<Reply>((done) => (first = () => done({ status: 200, body: scoped(["old"]) })))
      : Promise.resolve({ status: 200, body: { items: [{ id: "new" }], scope: { id: release.id, name: release.name, channels: [] } } }));
    activateInboxScopes("");
    chooseScope(reviewer);
    await flush();
    chooseScope(release);
    first();
    await flush();
    expect(getInboxScopes().pick?.id).toBe(release.id);
    expect([...getInboxScopes().members!]).toEqual(["new"]);
    expect(scopedCalls().map((c) => c.path.includes(encodeURIComponent(release.id)))).toEqual([false, true]);
    // All channels: nothing more is asked, and nothing is kept
    chooseScope(null);
    await reloadScoped();
    expect(scopedCalls()).toHaveLength(2);
    expect(getInboxScopes()).toMatchObject({ pick: null, members: null, status: "idle" });
    expect(localStorage.getItem(SCOPE_KEY)).toBeNull();
  });

  it("keeps the rows shown when the provider can't be asked, and Retry reads again", async () => {
    serve({ scopes: [reviewer] }, { status: 200, body: scoped(["a"]) }, { status: 503, code: "scope_unavailable" }, { status: 200, body: scoped(["a", "c"]) });
    activateInboxScopes("");
    chooseScope(reviewer);
    await flush();
    await reloadScoped();
    await flush();
    expect(getInboxScopes()).toMatchObject({ pick: reviewer, status: "unavailable" });
    expect([...getInboxScopes().members!]).toEqual(["a"]);
    await reloadScoped();
    await flush();
    expect(getInboxScopes().status).toBe("ok");
    expect([...getInboxScopes().members!]).toEqual(["a", "c"]);
  });

  it("a network failure is a failed read that keeps the pick", async () => {
    serve({ scopes: [reviewer] }, { status: 0, network: true });
    activateInboxScopes("");
    chooseScope(reviewer);
    await flush();
    expect(getInboxScopes()).toMatchObject({ pick: reviewer, members: null, status: "failed" });
  });
});

describe("the page's hooks", () => {
  let host: HTMLDivElement;
  let root: Root;
  let rows: string[] = [];
  const all = [{ id: "a" }, { id: "b" }, { id: "c" }];
  function Page({ manager }: { manager: string }) {
    useInboxScopePolling(manager);
    rows = useInboxScopeRows(all).map((x) => x.id);
    return null;
  }
  const emit = async (type: string, msg: Record<string, unknown> = {}) => {
    await act(async () => (hub.listeners.get(type) ?? []).forEach((l) => l({ type, ...msg })));
    await act(flush);
  };
  const setVisibility = (state: "visible" | "hidden") => Object.defineProperty(document, "visibilityState", { configurable: true, get: () => state });

  beforeEach(() => {
    rows = [];
    setVisibility("visible");
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });
  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.useRealTimers();
  });

  it("draws every row without a pick, and the scope's once it answers", async () => {
    serve({ scopes: [reviewer] }, { status: 200, body: scoped(["b"]) });
    await act(async () => root.render(createElement(Page, { manager: "" })));
    await act(flush);
    expect(rows).toEqual(["a", "b", "c"]);
    await act(async () => chooseScope(reviewer));
    await act(flush);
    expect(rows).toEqual(["b"]);
  });

  it("reads the scope again on an inbox push, a hello that is not a resume, coming back into sight and every minute", async () => {
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
    localStorage.setItem(SCOPE_KEY, JSON.stringify({ "": reviewer }));
    serve({ scopes: [reviewer] }, { status: 200, body: scoped(["b"]) });
    await act(async () => root.render(createElement(Page, { manager: "" })));
    await act(flush);
    expect(scopedCalls()).toHaveLength(1);
    await emit("inbox");
    expect(scopedCalls()).toHaveLength(2);
    await emit("hello", { resumed: true });
    expect(scopedCalls()).toHaveLength(2);
    await emit("hello", { resumed: false });
    expect(scopedCalls()).toHaveLength(3);
    // out of sight: pushes wait for the page to come back
    setVisibility("hidden");
    await emit("inbox");
    expect(scopedCalls()).toHaveLength(3);
    setVisibility("visible");
    await act(async () => document.dispatchEvent(new Event("visibilitychange")));
    await act(flush);
    expect(scopedCalls()).toHaveLength(4);
    await act(async () => void vi.advanceTimersByTime(SCOPE_POLL_MS));
    await act(flush);
    expect(scopedCalls()).toHaveLength(5);
    // All channels: none of it any more
    await act(async () => chooseScope(null));
    await emit("inbox");
    await act(async () => void vi.advanceTimersByTime(SCOPE_POLL_MS));
    await act(flush);
    expect(scopedCalls()).toHaveLength(5);
  });

  it("tries a failed read of the scopes again on a hello that is not a resume and on coming back into sight, nothing picked", async () => {
    hub.answer = () => Promise.resolve({ status: 503 });
    await act(async () => root.render(createElement(Page, { manager: "" })));
    await act(flush);
    const reads = () => hub.calls.filter((c) => c.path === "/inbox/scopes").length;
    expect(reads()).toBe(1);
    expect(getInboxScopes()).toMatchObject({ scopes: null, support: "unknown", pick: null });
    await emit("hello", { resumed: true });
    expect(reads()).toBe(1);
    await emit("hello", { resumed: false });
    expect(reads()).toBe(2);
    // out of sight: nothing; back in sight: read again, and it answers this time
    setVisibility("hidden");
    await act(async () => document.dispatchEvent(new Event("visibilitychange")));
    await act(flush);
    expect(reads()).toBe(2);
    serve({ scopes: [reviewer] });
    setVisibility("visible");
    await act(async () => document.dispatchEvent(new Event("visibilitychange")));
    await act(flush);
    expect(reads()).toBe(3);
    expect(getInboxScopes()).toMatchObject({ scopes: [reviewer], support: "yes", pick: null });
    // nothing picked: no scoped list is asked, a push included
    await emit("inbox");
    expect(scopedCalls()).toHaveLength(0);
  });
});
