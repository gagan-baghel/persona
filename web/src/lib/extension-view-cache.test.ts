// An extension page's last view (lib/extension-view-cache.ts, docs/web/web.md "Extension pages on reload"): kept under the
// feed cache's hub and sign-in scope, only ever given back for the same page, UI version and manager, size-capped and
// least recently drawn out, and gone with a sign-out, new credentials or another hub.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { UIView } from "./extension-ui";
import type { KeptKey } from "./extension-view-cache";

let cache: typeof import("./extension-view-cache");
let feed: typeof import("./feed-cache");
let stored: Map<string, string>;
const token = "jd_example_browser_credential";
const page = { extension: "example-today", ui: "today", state: "", language: "en" };
const key = (patch: Partial<KeptKey> = {}): KeptKey => ({ ...page, version: 8, manager: "m-1", ...patch });
const view = (text = "Weekly sync", patch: Partial<UIView> = {}): UIView => ({ title: "Today", sections: [{ title: "Calendar", items: [{ type: "text", text }] }], ...patch });
const kept = () => [...stored.keys()].filter((k) => k.includes(":ext-view"));

async function load() {
  feed = await import("./feed-cache");
  cache = await import("./extension-view-cache");
}

beforeEach(async () => {
  vi.resetModules();
  stored = new Map([["persona.token", token], ["persona.tokenId", "device-demo"]]);
  vi.stubGlobal("localStorage", {
    get length() { return stored.size; },
    key: (index: number) => [...stored.keys()][index] ?? null,
    getItem: (k: string) => stored.get(k) ?? null,
    setItem: (k: string, value: string) => stored.set(k, value),
    removeItem: (k: string) => stored.delete(k),
  });
  vi.stubGlobal("location", { origin: "https://hub.example.com", pathname: "/" });
  await load();
});
afterEach(() => vi.unstubAllGlobals());

describe("an extension page's last view", () => {
  const sensitive = { id: "copy", copy: { text: "private-clipboard", sensitive: true } };
  const thread = { side: "new", line: 1, comments: [] };
  it.each([
    { type: "scene", pins: [{ id: "pin", at: [0, 0], label: "Pin", action: sensitive }] },
    { type: "code", threads: [{ ...thread, reply: sensitive }] },
    { type: "diff", threads: [{ ...thread, resolve: sensitive }] },
    { type: "comment_thread", reply: sensitive },
  ])("evicts the page without writing a sensitive $type copy even without no_cache", (item) => {
    const current = key({ version: 18 });
    expect(cache.keepView(current, view("old-view", { state: "old-tab" }), undefined, true)).toBe(true);
    const write = vi.spyOn(localStorage, "setItem");
    expect(cache.keepView(current, { sections: [{ items: [item] }], state: "private-tab" }, undefined, true)).toBe(false);
    expect(JSON.stringify(write.mock.calls)).not.toContain("private-");
    expect(JSON.stringify([...stored.values()])).not.toMatch(/private-|old-/);
    expect(cache.readKeptState(current)).toBeNull();
  });

  it("drops a sensitive copy cached by an older client before rendering it", () => {
    expect(cache.keepView(key(), view())).toBe(true);
    const entry = kept().find((name) => name.includes(":ext-view:"))!;
    stored.set(entry, JSON.stringify({ sections: [{ items: [{ type: "comment_thread", reply: sensitive }] }] }));
    expect(cache.readKeptView(page, [8], "m-1")).toBeNull();
    expect(stored.has(entry)).toBe(false);
  });

  it("keeps ordinary clipboard actions", () => {
    const current = key({ version: 18 });
    const action = { id: "copy", copy: { text: "Public link", sensitive: false } };
    const ordinary = { sections: [{ items: [{ type: "button", title: "Copy", action }] }] };
    expect(cache.keepView(current, ordinary)).toBe(true);
    expect(cache.readKeptView(page, [18], current.manager)?.view).toEqual(ordinary);
  });

  it("makes no storage writes for a protected first draw and can remember a later ordinary draw", () => {
    const write = vi.spyOn(localStorage, "setItem");
    expect(cache.keepView(key(), view("protected", { no_cache: true, state: "private" }), undefined, true)).toBe(false);
    expect(write).not.toHaveBeenCalled();
    const ordinary = view("public", { no_cache: false, state: "overview" });
    expect(cache.keepView(key(), ordinary, undefined, true)).toBe(true);
    expect(cache.readKeptState(key())).toBe("overview");
    expect(cache.readKeptView({ ...page, state: "overview" }, [8], "m-1")?.view).toEqual(ordinary);
  });

  it("evicts every snapshot and remembered state for a protected page, but not its neighbors", () => {
    const owner = { extension: page.extension, ui: page.ui, manager: "m-1" };
    const other = { ...owner, ui: "other" };
    cache.keepState(owner, "old-tab");
    cache.keepState({ ...owner, manager: "m-2" }, "old-tab");
    cache.keepView(key({ state: "old-tab" }), view("old-value"));
    cache.keepView(key({ language: "ja", version: 7, manager: "m-2" }), view("old-value"));
    cache.keepState(other, "public");
    cache.keepView(key(other), view("public"));
    cache.keepView(key({ extension: "other" }), view("different extension"));

    const write = vi.spyOn(localStorage, "setItem");
    const protectedView = view("private-value", { no_cache: true, state: "private-state" });
    expect(cache.keepView(key({ state: "private-link" }), protectedView)).toBe(false);
    expect(JSON.stringify(write.mock.calls)).not.toMatch(/private-|old-/);
    expect(JSON.stringify([...stored.values()])).not.toMatch(/private-|old-/);
    expect(cache.readKeptState(owner)).toBeNull();
    expect(cache.readKeptView({ ...page, state: "old-tab" }, [8], "m-1")).toBeNull();
    expect(cache.readKeptState(other)).toBe("public");
    expect(cache.readKeptView(key(other), [8], "m-1")?.view).toEqual(view("public"));
    expect(cache.readKeptView({ ...page, extension: "other" }, [8], "m-1")?.view).toEqual(view("different extension"));
  });

  it("is given back after a reload for the same page, UI version and manager", async () => {
    expect(cache.keepView(key(), view())).toBe(true);
    vi.resetModules();
    await load();
    expect(cache.readKeptView(page, [7, 8], "m-1")).toEqual({ key: key(), view: view() });
    // another page, state or language has none
    expect(cache.readKeptView({ ...page, ui: "calendar" }, [7, 8], "m-1")).toBeNull();
    expect(cache.readKeptView({ ...page, state: "calendar" }, [7, 8], "m-1")).toBeNull();
    expect(cache.readKeptView({ ...page, language: "ja" }, [7, 8], "m-1")).toBeNull();
    // the keys say nothing of the credential
    expect(JSON.stringify([...stored.keys()])).not.toContain(token);
  });

  it("preserves View-level tabs, filter, search, and split layout across cache round-trip", async () => {
    const rich: UIView = {
      title: "Fleet Board",
      layout: "split",
      tabs: {
        name: "tab",
        value: "active",
        items: [
          { value: "active", title: "Active", badge: "3" },
          { value: "archived", title: "Archived" },
        ],
        action: { id: "switch-tab" },
      },
      search: { placeholder: "Filter nodes", value: "east", action: { id: "search" } },
      filter: {
        name: "env",
        title: "Environment",
        value: "prod",
        choices: [
          { value: "all", title: "All" },
          { value: "prod", title: "Production" },
        ],
        action: { id: "filter-env" },
      },
      sections: [
        { pane: "side", title: "Clusters", items: [{ type: "row", title: "us-east" }] },
        { title: "Nodes", items: [{ type: "text", text: "3 healthy" }] },
      ],
    };
    expect(cache.keepView(key(), rich)).toBe(true);
    vi.resetModules();
    await load();
    expect(cache.readKeptView(page, [8], "m-1")?.view).toEqual(rich);
  });

  it("is never shown for another manager, nor for a UI version the page is not drawn with now", () => {
    cache.keepView(key({ manager: "m-1" }), view("of m-1"));
    expect(cache.readKeptView(page, [7, 8], "m-2")).toBeNull();

    cache.keepView(key({ version: 7, manager: "m-2" }), view("native of m-2"));
    // a hub drawing over HTTP only: the socket's drawing is not its
    expect(cache.readKeptView(page, [8], "m-2")).toBeNull();
    expect(cache.readKeptView(page, [7, 8], "m-2")?.key.version).toBe(7);
    expect(cache.readKeptView(page, [7, 8], "m-1")?.view).toEqual(view("of m-1"));
    // an older or newer web's drawing never
    cache.keepView(key({ version: 6, manager: "m-3" }), view("old"));
    cache.keepView(key({ version: 9, manager: "m-3" }), view("new"));
    expect(cache.readKeptView(page, [7, 8], "m-3")).toBeNull();
  });

  it("prefers the most recently drawn of the versions the page may be drawn with", () => {
    cache.keepView(key({ version: 8 }), view("over HTTP"));
    cache.keepView(key({ version: 7 }), view("over the socket"));
    expect(cache.readKeptView(page, [7, 8], "m-1")?.key.version).toBe(7);
    cache.keepView(key({ version: 8 }), view("over HTTP again"));
    expect(cache.readKeptView(page, [7, 8], "m-1")?.key.version).toBe(8);
  });

  it("keeps at most VIEW_MAX_ENTRIES views, the least recently drawn going first", () => {
    for (let i = 0; i < cache.VIEW_MAX_ENTRIES; i++) cache.keepView(key({ ui: `page-${i}` }), view(`page ${i}`));
    // page-0 is drawn again: it is the most recent now, and page-1 the oldest
    cache.keepView(key({ ui: "page-0" }), view("page 0 again"));
    cache.keepView(key({ ui: "one-more" }), view("one more"));
    expect(kept().filter((k) => !k.endsWith(":ext-views"))).toHaveLength(cache.VIEW_MAX_ENTRIES);
    expect(cache.readKeptView({ ...page, ui: "page-1" }, [8], "m-1")).toBeNull();
    expect(cache.readKeptView({ ...page, ui: "page-0" }, [8], "m-1")?.view.sections[0].items[0]).toMatchObject({ text: "page 0 again" });
    expect(cache.readKeptView({ ...page, ui: "page-2" }, [8], "m-1")).not.toBeNull();
    expect(cache.readKeptView({ ...page, ui: "one-more" }, [8], "m-1")).not.toBeNull();
  });

  it("does not keep a view over VIEW_MAX_BYTES, and drops the older copy it would replace", () => {
    cache.keepView(key(), view("small"));
    expect(cache.keepView(key(), view("x".repeat(cache.VIEW_MAX_BYTES)))).toBe(false);
    expect(cache.readKeptView(page, [8], "m-1")).toBeNull();
    expect(kept()).toEqual([expect.stringMatching(/:ext-views$/)]);
    // UTF-8 bytes, not characters
    expect(cache.keepView(key(), view("界".repeat(Math.ceil(cache.VIEW_MAX_BYTES / 3))))).toBe(false);
  });

  it("never keeps a secret field's value or the sign-in token", () => {
    const form: UIView = { sections: [{ items: [{ type: "field", kind: "secret", name: "key", value: "sk-example" }, { type: "field", kind: "text", name: "user", value: "robin" }] }] };
    cache.keepView(key(), form);
    expect(JSON.stringify([...stored.values()])).not.toContain("sk-example");
    expect(JSON.stringify([...stored.values()])).toContain("robin");
    expect(cache.keepView(key(), view(`https://hub.example.com/img?token=${token}`))).toBe(false);
    expect(cache.readKeptView(page, [8], "m-1")).toBeNull();
  });

  it("is gone after signing out, with new credentials, and on another hub", async () => {
    cache.keepView(key(), view());
    feed.clearFeedCache();
    expect(kept()).toHaveLength(0);
    expect(cache.readKeptView(page, [8], "m-1")).toBeNull();

    cache.keepView(key(), view());
    stored.set("persona.token", "jd_other_account");
    expect(cache.readKeptView(page, [8], "m-1")).toBeNull();
    expect(kept()).toHaveLength(0);

    cache.keepView(key(), view("of hub one"));
    vi.stubGlobal("location", { origin: "https://other.example.com", pathname: "/" });
    vi.resetModules();
    await load();
    expect(cache.readKeptView(page, [8], "m-1")).toBeNull();
    expect(cache.keepView(key(), view("of hub two"))).toBe(true);
    vi.stubGlobal("location", { origin: "https://hub.example.com", pathname: "/" });
    vi.resetModules();
    await load();
    expect(cache.readKeptView(page, [8], "m-1")?.view.sections[0].items[0]).toMatchObject({ text: "of hub one" });
  });

  it("rejects reads and writes from a retired sign-in scope", () => {
    const oldScope = feed.feedCacheScope();
    cache.keepView(key(), view("previous sign-in"));
    stored.set("persona.token", "jd_other_account");
    expect(cache.keepView(key(), view("late answer"), oldScope)).toBe(false);
    expect(cache.readKeptView(page, [8], "m-1")).toBeNull();
    expect(cache.keepView(key(), view("new sign-in"))).toBe(true);
    expect(cache.readKeptView(page, [8], "m-1", oldScope)).toBeNull();
    expect(cache.readKeptView(page, [8], "m-1")?.view).toEqual(view("new sign-in"));
  });

  it("drops an unreadable entry and degrades quietly without storage", () => {
    cache.keepView(key(), view());
    const entry = kept().find((k) => !k.endsWith(":ext-views"))!;
    stored.set(entry, "{not json");
    expect(cache.readKeptView(page, [8], "m-1")).toBeNull();
    expect(kept()).toEqual([expect.stringMatching(/:ext-views$/)]);

    vi.stubGlobal("localStorage", {
      get length() { return 0; },
      key: () => null,
      getItem: (k: string) => (k === "persona.token" ? token : null),
      setItem: () => { throw new Error("QuotaExceededError"); },
      removeItem: () => {},
    });
    expect(cache.keepView(key(), view())).toBe(false);
    expect(cache.readKeptView(page, [8], "m-1")).toBeNull();
  });
});

describe("an extension page's remembered state", () => {
  const stateKey = (patch: Partial<import("./extension-view-cache").KeptStateKey> = {}) => ({
    extension: "steam",
    ui: "steam",
    manager: "m-1",
    ...patch,
  });
  const keptStates = () => [...stored.keys()].filter((k) => k.includes(":ext-state"));

  it("persists and restores per extension, ui, and manager across reloads and clears on empty state", async () => {
    expect(cache.keepState(stateKey(), "tab=library")).toBe(true);
    vi.resetModules();
    await load();
    expect(cache.readKeptState(stateKey())).toBe("tab=library");
    expect(cache.readKeptState(stateKey({ ui: "other" }))).toBeNull();
    expect(cache.readKeptState(stateKey({ extension: "other" }))).toBeNull();
    expect(cache.readKeptState(stateKey({ manager: "m-2" }))).toBeNull();
    expect(JSON.stringify([...stored.keys()])).not.toContain(token);

    // Clearing via empty state or explicit clearKeptState removes the entry.
    expect(cache.keepState(stateKey(), "")).toBe(true);
    expect(cache.readKeptState(stateKey())).toBeNull();

    expect(cache.keepState(stateKey(), "tab=mahjong")).toBe(true);
    cache.clearKeptState(stateKey());
    expect(cache.readKeptState(stateKey())).toBeNull();
  });

  it("evicts least recently used state entries beyond STATE_MAX_ENTRIES", () => {
    for (let i = 0; i < cache.STATE_MAX_ENTRIES; i++) {
      expect(cache.keepState(stateKey({ ui: `page-${i}` }), `tab=${i}`)).toBe(true);
    }
    // Touch page-0 so page-1 becomes the oldest.
    expect(cache.keepState(stateKey({ ui: "page-0" }), "tab=0-again")).toBe(true);
    expect(cache.keepState(stateKey({ ui: "extra" }), "tab=extra")).toBe(true);
    expect(keptStates().filter((k) => !k.endsWith(":ext-states"))).toHaveLength(cache.STATE_MAX_ENTRIES);
    expect(cache.readKeptState(stateKey({ ui: "page-1" }))).toBeNull();
    expect(cache.readKeptState(stateKey({ ui: "page-0" }))).toBe("tab=0-again");
    expect(cache.readKeptState(stateKey({ ui: "extra" }))).toBe("tab=extra");
  });

  it("enforces STATE_MAX_BYTES (UTF-8), rejects credentials and secret field values, and drops stale copy", () => {
    expect(cache.keepState(stateKey(), "tab=library")).toBe(true);
    expect(cache.keepState(stateKey(), "x".repeat(cache.STATE_MAX_BYTES + 1))).toBe(false);
    expect(cache.readKeptState(stateKey())).toBeNull();
    expect(cache.keepState(stateKey(), "界".repeat(Math.ceil(cache.STATE_MAX_BYTES / 3) + 1))).toBe(false);

    expect(cache.keepState(stateKey(), "tab=library")).toBe(true);
    expect(cache.keepState(stateKey(), `token=${token}`)).toBe(false);
    expect(cache.readKeptState(stateKey())).toBeNull();

    const secretView: UIView = {
      sections: [{ items: [{ type: "field", kind: "secret", name: "api_key", value: "sk-secret-999" }] }],
    };
    const secrets = cache.secretFieldValues(secretView);
    expect(secrets).toEqual(["sk-secret-999"]);
    expect(cache.keepState(stateKey(), "tab=library")).toBe(true);
    expect(cache.keepState(stateKey(), "key=sk-secret-999", undefined, secrets)).toBe(false);
    expect(cache.readKeptState(stateKey())).toBeNull();
  });

  it("isolates remembered state across sign-out, credential changes, hubs, and retired scopes", async () => {
    const oldScope = feed.feedCacheScope();
    expect(cache.keepState(stateKey(), "tab=library", oldScope)).toBe(true);
    feed.clearFeedCache();
    expect(keptStates()).toHaveLength(0);
    expect(cache.readKeptState(stateKey())).toBeNull();

    const scopeA = feed.feedCacheScope();
    expect(cache.keepState(stateKey(), "tab=mahjong", scopeA)).toBe(true);
    stored.set("persona.token", "jd_other_account");
    expect(cache.keepState(stateKey(), "late", scopeA)).toBe(false);
    expect(cache.readKeptState(stateKey())).toBeNull();
    expect(cache.keepState(stateKey(), "tab=deals")).toBe(true);
    expect(cache.readKeptState(stateKey(), scopeA)).toBeNull();
    expect(cache.readKeptState(stateKey())).toBe("tab=deals");

    vi.stubGlobal("location", { origin: "https://other.example.com", pathname: "/" });
    vi.resetModules();
    await load();
    expect(cache.readKeptState(stateKey())).toBeNull();
  });
});
