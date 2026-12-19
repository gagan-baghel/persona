// @vitest-environment jsdom
// Inbox scopes on the page (#21259, docs/assistant/inbox.md "Channels and scopes"): no switcher without scopes (or on an
// older hub), each provider's scopes under its name, a scope narrowing the rows, the section bar's counts and Clean up
// all, a provider that can't be asked keeping the rows with Retry and All channels, a scope gone going back to all
// channels with a toast, pushes reading the scope again, its own empty state, no first-run page, Done without Show older,
// the waiting Agents of the session a scope stands for, and `/inbox?session=` picking that scope.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});

type Reply = { status: number; body?: unknown; code?: string };
type Listener = (msg: Record<string, unknown>) => void;
const hub = vi.hoisted(() => ({
  calls: [] as { path: string; method: string; headers?: Record<string, string>; json?: unknown }[],
  items: [] as { id: string }[],
  scopes: { scopes: [] } as unknown,
  scopesStatus: 200,
  // the scoped list's answer for a scope id (or one to wait for); null: the hub's own (the scope's members)
  scoped: null as ((id: string) => Reply | Promise<Reply>) | null,
  members: {} as Record<string, string[]>,
  history: false,
  interactions: [] as unknown[],
  // the roster's read never answers: a test puts the roster in place itself (setRoster), when it wants it there
  rosterHeld: false,
  listeners: new Map<string, Listener[]>(),
}));
vi.mock("../../lib/api", async (orig) => {
  const m = await orig<typeof import("../../lib/api")>();
  const refuse = (status: number, code?: string) => Promise.reject(new m.ApiError(status, "refused", { error: "refused", ...(code && { code }) }));
  return {
    ...m,
    api: (path: string, init?: { method?: string; headers?: Record<string, string>; json?: { items?: { id: string }[] } }) => {
      hub.calls.push({ path, method: init?.method ?? "GET", headers: init?.headers, json: init?.json });
      const q = new URLSearchParams(path.slice(path.indexOf("?") + 1));
      if (path === "/inbox/scopes") return hub.scopesStatus === 200 ? Promise.resolve(hub.scopes) : refuse(hub.scopesStatus);
      if (path.startsWith("/inbox?") && q.has("scope")) {
        const id = q.get("scope")!;
        const own: Reply = { status: 200, body: { items: hub.items.filter((it) => hub.members[id]?.includes(it.id)), scope: { id, name: id.split(":").pop(), channels: [] } } };
        return Promise.resolve(hub.scoped?.(id) ?? own).then((r) => (r.status === 200 ? r.body : refuse(r.status, r.code)));
      }
      if (path === "/managers" && hub.rosterHeld) return new Promise(() => {});
      if (path.startsWith("/inbox?")) return Promise.resolve({ items: hub.items });
      // Done's history: no day counts (an older hub), and a page with more after it
      if (path.startsWith("/inbox/done/days?")) return refuse(404);
      if (path.startsWith("/inbox/done?")) {
        return hub.history ? Promise.resolve({ items: [{ ...chat("h1", "oc_release"), done_at: "2026-11-01T09:00:00Z", done_by: "user" }], next: { before: "2026-11-01T09:00:00Z", before_id: "h1" } }) : Promise.resolve({ items: [] });
      }
      if (path === "/mail/accounts") return Promise.resolve({ accounts: [] });
      if (path === "/inbox/bulk") {
        const ids = new Set((init?.json?.items ?? []).map((x) => x.id));
        return Promise.resolve({ changed: hub.items.filter((x) => ids.has(x.id)).map((x) => ({ ...x, done_at: new Date().toISOString(), done_by: "dismissed" })), unchanged: [], skipped: [] });
      }
      return Promise.resolve({});
    },
  };
});
vi.mock("../../lib/store", async (orig) => {
  const m = await orig<typeof import("../../lib/store")>();
  return {
    ...m,
    useStore: <T,>(sel: (s: ReturnType<typeof m.getState>) => T) => m.useStore((s) => sel({ ...s, loaded: true, interactions: hub.interactions as never })),
    onHubEvent: (type: string, l: Listener) => {
      hub.listeners.set(type, [...(hub.listeners.get(type) ?? []), l]);
      return () => void hub.listeners.set(type, (hub.listeners.get(type) ?? []).filter((x) => x !== l));
    },
  };
});
vi.mock("../../ui/atoms", async (orig) => ({ ...(await orig<typeof import("../../ui/atoms")>()), toast: vi.fn() }));

import { t } from "../../i18n";
import { resetInboxForTests, type InboxItem } from "../../lib/inbox";
import { activateInboxScopes, getInboxScopes, reloadScoped, resetInboxScopesForTests, SCOPE_KEY, type InboxScope } from "../../lib/inbox-scopes";
import { resetMailForTests } from "../../lib/mail";
import { BUILTIN_MANAGER, resetManagerChoice } from "../../lib/manager-choice";
import { resetRoster, setRoster } from "../../lib/managers";
import { toast } from "../../ui/atoms";
import { Inbox } from "./Inbox";
import { InboxList } from "./InboxList";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const REVIEWER: InboxScope = { id: "ext.id/agents/agent:Reviewer", name: "Reviewer", provider: "Agents", provider_id: "ext.id/agents", session: { machine_id: "m1", session_id: "s1" } };
const RELEASE: InboxScope = { id: "ext.id/agents/agent:Release bot", name: "Release bot", provider: "Agents", provider_id: "ext.id/agents" };
const WEB: InboxScope = { id: "ext.id/projects/web:Web app", name: "Web app", provider: "Projects", provider_id: "ext.id/projects" };
const at = (hours: number) => new Date(Date.now() - hours * 3_600_000).toISOString();
function chat(id: string, channel: string | null, patch: Partial<InboxItem> = {}): InboxItem {
  return {
    id, source: "examplechat", kind: "group", account: "examplechat", account_name: "Example chat", title: `chat ${id}`, preview: "text", count: 1,
    updated_at: at(1), tier: "action", version: `v-${id}`,
    connector: { thread: id, ...(channel && { channel: { id: channel, kind: "group", name: `Room ${channel}` } }) }, ...patch,
  };
}

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 20; i++) await act(async () => { await Promise.resolve(); });
};
const click = async (el: Element | null | undefined) => {
  expect(el).toBeTruthy();
  await act(async () => (el as HTMLElement).click());
  await flush();
};
const mount = async () => {
  act(() => root.render(<Inbox onToggleSidebar={() => {}} />));
  await flush();
};
const remount = async () => {
  act(() => root.unmount());
  hub.calls = [];
  hub.listeners.clear();
  resetInboxForTests();
  resetInboxScopesForTests();
  root = createRoot(host);
  await mount();
};
const emit = async (type: string, msg: Record<string, unknown> = {}) => {
  await act(async () => (hub.listeners.get(type) ?? []).forEach((l) => l({ type, ...msg })));
  await flush();
};
const switcher = () => host.querySelector<HTMLButtonElement>("[data-inbox-scope-menu]");
const radios = () => [...document.querySelectorAll<HTMLElement>('[role="menuitemradio"]')];
const pickScope = async (name: string) => {
  await click(switcher());
  await click(radios().find((el) => el.textContent?.trim() === name));
};
// the rows in sight (the section bar opens on Needs you)
const rows = () => [...host.querySelectorAll<HTMLElement>("[data-item]")].filter((el) => !el.closest("[inert]")).map((el) => el.dataset.item).sort();
const badge = (id: string) => host.querySelector(`[data-bar-choice="${id}"] [data-count-badge]`)?.textContent ?? "";
const scopedCalls = () => hub.calls.filter((c) => c.path.includes("scope="));
const keep = (pick: InboxScope) => localStorage.setItem(SCOPE_KEY, JSON.stringify({ "": pick }));

beforeEach(async () => {
  hub.calls = [];
  hub.listeners.clear();
  // Needs you: r1 (Release room), d1 (Design), n1 (no channel); FYI: r2; Done: x1
  hub.items = [chat("r1", "oc_release"), chat("d1", "oc_design", { updated_at: at(2) }), chat("n1", null, { updated_at: at(3) }), chat("r2", "oc_release", { tier: "fyi" }),
    chat("x1", "oc_release", { done_at: at(0.5), done_by: "user" })];
  hub.members = { [REVIEWER.id]: ["r1", "r2", "x1"], [RELEASE.id]: ["d1"], [WEB.id]: ["r1", "d1", "n1", "r2", "x1"] };
  hub.scopes = { scopes: [REVIEWER, RELEASE, WEB] };
  hub.scopesStatus = 200;
  hub.scoped = null;
  hub.history = false;
  hub.interactions = [];
  vi.mocked(toast).mockClear();
  localStorage.clear();
  resetInboxForTests();
  resetInboxScopesForTests();
  resetMailForTests();
  vi.stubGlobal("CSS", { escape: (v: string) => v });
  Element.prototype.scrollIntoView = vi.fn();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
  if (hub.rosterHeld) {
    // back to one manager, its default known, as the roster's first read here leaves it
    hub.rosterHeld = false;
    resetRoster();
    resetManagerChoice();
    setRoster({ managers: [], default: BUILTIN_MANAGER });
  }
});

describe("the scope switcher", () => {
  it("is not there without scopes, or on a hub that has none (404 / 405)", async () => {
    for (const [scopes, status] of [[{ scopes: [] }, 200], [{}, 200], [{}, 404], [{}, 405]] as const) {
      hub.scopes = scopes;
      hub.scopesStatus = status;
      await remount();
      expect(hub.calls.some((c) => c.path === "/inbox/scopes")).toBe(true);
      expect(switcher()).toBeNull();
      expect(rows()).toEqual(["d1", "n1", "r1"]);
    }
  });

  it("names what the list shows, and lists each provider's scopes under its name after All channels", async () => {
    await mount();
    expect(switcher()?.textContent).toBe(t("inbox-scopes.all"));
    expect(switcher()?.getAttribute("aria-label")).toBe(t("inbox-scopes.menu_label", { name: t("inbox-scopes.all") }));
    await click(switcher());
    expect(radios().map((el) => [el.textContent?.trim(), el.getAttribute("aria-checked")])).toEqual([
      [t("inbox-scopes.all"), "true"], ["Reviewer", "false"], ["Release bot", "false"], ["Web app", "false"],
    ]);
    expect([...document.querySelectorAll('[role="menu"] [role="presentation"]')].map((el) => el.textContent)).toEqual(["Agents", "Projects"]);
  });

  it("draws no provider titles when every scope is one provider's", async () => {
    hub.scopes = { scopes: [REVIEWER, RELEASE] };
    await mount();
    await click(switcher());
    expect(radios().map((el) => el.textContent?.trim())).toEqual([t("inbox-scopes.all"), "Reviewer", "Release bot"]);
    expect(document.querySelectorAll('[role="menu"] [role="presentation"]')).toHaveLength(0);
  });
});

describe("a scope picked", () => {
  it("narrows the rows and the section bar's counts, and is kept on this device", async () => {
    await mount();
    expect([badge("action"), badge("fyi")]).toEqual(["3", "1"]);
    await pickScope("Reviewer");
    const ask = new URLSearchParams(scopedCalls()[0].path.split("?")[1]);
    expect([ask.get("scope"), ask.get("sources"), ask.has("since")]).toEqual([REVIEWER.id, "all", false]);
    expect(rows()).toEqual(["r1"]);
    expect([badge("action"), badge("fyi")]).toEqual(["1", "1"]);
    expect(switcher()?.textContent).toContain("Reviewer");
    expect(JSON.parse(localStorage.getItem(SCOPE_KEY)!)[""].id).toBe(REVIEWER.id);
    // another scope: its own rows
    await pickScope("Release bot");
    expect(rows()).toEqual(["d1"]);
  });

  it("combines with the search, whose empty state comes first, and clearing it keeps the scope", async () => {
    await mount();
    await pickScope("Reviewer");
    const input = host.querySelector<HTMLInputElement>(`input[aria-label="${t("inbox-inboxlist.search_label")}"]`)!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "nothing like it");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await flush();
    expect(host.querySelector("[data-inbox-filtered-empty]")).not.toBeNull();
    expect(host.querySelector("[data-inbox-scoped-empty]")).toBeNull();
    await click(host.querySelector("[data-inbox-filtered-empty] button"));
    expect(rows()).toEqual(["r1"]);
    expect(getInboxScopes().pick?.id).toBe(REVIEWER.id);
  });

  it("Clean up all covers only the scope's rows, and names the scope", async () => {
    await mount();
    await pickScope("Reviewer");
    const clean = host.querySelector<HTMLButtonElement>("[data-clean-all]")!;
    expect(clean.textContent).toContain("Reviewer");
    await click(clean);
    const bulk = hub.calls.find((c) => c.path === "/inbox/bulk");
    expect((bulk?.json as { items: { id: string }[] }).items.map((x) => x.id).sort()).toEqual(["r1", "r2"]);
  });

  it("keeps its rows when the provider can't be asked, says so, and offers Retry and All channels", async () => {
    await mount();
    await pickScope("Reviewer");
    hub.scoped = () => ({ status: 503, code: "scope_unavailable" });
    await emit("inbox");
    expect(rows()).toEqual(["r1"]);
    const notice = host.querySelector<HTMLElement>("[data-inbox-scope-notice]")!;
    expect(notice.dataset.inboxScopeNotice).toBe("unavailable");
    expect(notice.getAttribute("role")).toBe("status");
    expect(notice.textContent).toContain(t("inbox-scopes.unavailable", { name: "Reviewer" }));
    expect(switcher()?.querySelector("[data-inbox-scope-trouble]")).not.toBeNull();
    // the switcher's name says it too, so a screen reader hears it (its mark's title alone is not read out)
    expect(switcher()?.getAttribute("aria-label")).toBe(t("inbox-scopes.unavailable_mark", { name: "Reviewer" }));
    // Retry: read again
    hub.scoped = null;
    await click(host.querySelector('[data-testid="inbox-scope-retry"]'));
    expect(host.querySelector("[data-inbox-scope-notice]")).toBeNull();
    expect(rows()).toEqual(["r1"]);
    expect(switcher()?.getAttribute("aria-label")).toBe(t("inbox-scopes.menu_label", { name: "Reviewer" }));
    // All channels: every row, nothing picked any more
    hub.scoped = () => ({ status: 503, code: "scope_unavailable" });
    await emit("inbox");
    await click(host.querySelector('[data-testid="inbox-scope-all"]'));
    expect(rows()).toEqual(["d1", "n1", "r1"]);
    expect(host.querySelector("[data-inbox-scope-notice]")).toBeNull();
    expect(switcher()?.textContent).toBe(t("inbox-scopes.all"));
    expect(localStorage.getItem(SCOPE_KEY)).toBeNull();
  });

  it("shows every row when its first read fails, with the notice, and keeps the pick", async () => {
    keep(REVIEWER);
    hub.scoped = () => ({ status: 503, code: "scope_unavailable" });
    await mount();
    expect(rows()).toEqual(["d1", "n1", "r1"]);
    expect(host.querySelector("[data-inbox-scope-notice]")?.textContent).toContain(t("inbox-scopes.unavailable_all", { name: "Reviewer" }));
    expect(getInboxScopes().pick?.id).toBe(REVIEWER.id);
  });

  it("narrows nothing before its first answer: no bulk action in its name or at all, every waiting Agent, Done's history", async () => {
    keep(REVIEWER);
    hub.scoped = () => ({ status: 503, code: "scope_unavailable" });
    hub.history = true;
    hub.interactions = [
      { id: "ix1", machine_id: "m1", session_id: "s1", session_title: "Fix the login page", kind: "question" },
      { id: "ix2", machine_id: "m2", session_id: "s2", session_title: "Write the notes", kind: "question" },
    ];
    await mount();
    expect(rows()).toEqual(["d1", "n1", "r1"]);
    // Clean up all is held (every row is shown, none of them known to be the scope's), and says nothing of the scope
    const clean = host.querySelector<HTMLButtonElement>("[data-clean-all]")!;
    expect(clean.disabled).toBe(true);
    expect(clean.textContent).not.toContain("Reviewer");
    expect(clean.title).not.toContain("Reviewer");
    // the waiting Agents as under All channels, not only the session's the scope stands for
    expect(host.querySelectorAll('[data-group="|action|agents"] a').length).toBe(2);
    // FYI's Mark all seen is held as well
    await click(host.querySelector('[data-bar-choice="fyi"]'));
    expect(rows()).toEqual(["r2"]);
    expect([...host.querySelectorAll('[data-section="fyi"] button')].some((b) => b.textContent?.trim() === t("inbox-inboxlist.clear_fyi"))).toBe(false);
    // Done's history is read, with Show older, and without the scope's line
    await click(host.querySelector('[data-bar-choice="done"]'));
    expect(hub.calls.some((c) => c.path.startsWith("/inbox/done?"))).toBe(true);
    expect([...host.querySelectorAll("button")].some((b) => b.textContent?.trim() === t("inbox-inboxlist.load_older"))).toBe(true);
    expect(host.querySelector("[data-inbox-scope-done-hint]")).toBeNull();
    // and the ⋯ menu's Clean up all is held too
    await click(host.querySelector(`[aria-label="${t("inbox-inboxlist.more")}"]`));
    const menuClean = [...document.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')].find((el) => el.textContent?.includes(t("inbox-inboxlist.clean_all")));
    expect(menuClean?.disabled).toBe(true);
    expect(hub.calls.some((c) => c.path === "/inbox/bulk")).toBe(false);
  });

  it("holds the bulk actions while its first read is out", async () => {
    keep(REVIEWER);
    let answer!: () => void;
    hub.scoped = (id) => new Promise<Reply>((done) => (answer = () => done({ status: 200, body: { items: hub.items.filter((it) => hub.members[id]?.includes(it.id)), scope: { id, name: "Reviewer", channels: [] } } })));
    await mount();
    expect(getInboxScopes().status).toBe("loading");
    const clean = () => host.querySelector<HTMLButtonElement>("[data-clean-all]")!;
    expect(clean().disabled).toBe(true);
    expect(clean().textContent).not.toContain("Reviewer");
    await act(async () => answer());
    await flush();
    expect(getInboxScopes().status).toBe("ok");
    expect(clean().disabled).toBe(false);
    expect(clean().textContent).toContain("Reviewer");
  });

  it("holds a retained selection until the scope answers, and closes its menu if a later answer fails", async () => {
    keep(REVIEWER);
    let answer!: () => void;
    hub.scoped = (id) => new Promise<Reply>((resolve) => {
      answer = () => resolve({ status: 200, body: { items: [hub.items[0]], scope: { id, name: "Reviewer" } } });
    });
    activateInboxScopes("");
    // Pass the selection directly so the list also covers a parent that has not cleared it yet.
    act(() => root.render(<InboxList picked={new Set(["r1"])} onPicked={vi.fn()} />));
    await flush();
    expect(host.querySelector("[data-pick-bar]")).toBeNull();
    await act(async () => answer());
    await flush();
    const row = host.querySelector<HTMLElement>('[data-item="r1"][data-picked]')!;
    expect(host.querySelector("[data-pick-bar]")).not.toBeNull();
    act(() => { row.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true })); });
    expect(document.querySelector('[role="menu"]')?.textContent).toContain(t("inbox-inboxlist.mark_done_title"));

    hub.scoped = () => ({ status: 503, code: "scope_unavailable" });
    await act(async () => reloadScoped());
    expect(rows()).toEqual(["r1"]);
    expect(host.querySelector("[data-pick-bar], [data-picked]")).toBeNull();
    expect(document.querySelector('[role="menu"]')).toBeNull();
    expect(host.querySelector<HTMLButtonElement>("[data-clean-all]")!.disabled).toBe(true);

    hub.scoped = null;
    await click(host.querySelector('[data-testid="inbox-scope-retry"]'));
    expect(host.querySelector("[data-pick-bar]")).not.toBeNull();
    expect(document.querySelector('[role="menu"]')).toBeNull();
    expect(hub.calls.some((c) => c.path === "/inbox/bulk")).toBe(false);
  });

  it("drops an existing bulk confirmation when its cached scope is no longer verified", async () => {
    keep(REVIEWER);
    hub.items[0] = chat("r1", "oc_release", { updated_at: at(24 * 10) });
    await mount();
    const stale = t("inbox-inboxlist.stale_action", { days: 7 });
    await click([...host.querySelectorAll("button")].find((button) => button.textContent?.trim() === stale));
    expect(document.querySelector('[role="dialog"]')).not.toBeNull();
    hub.scoped = () => ({ status: 500 });
    await emit("inbox");
    expect(getInboxScopes().status).toBe("failed");
    expect(host.querySelector<HTMLButtonElement>("[data-clean-all]")!.disabled).toBe(true);
    hub.scoped = null;
    await click(host.querySelector('[data-testid="inbox-scope-retry"]'));
    expect(document.querySelector('[role="dialog"]:not([inert]):not([data-closing])')).toBeNull();
    expect(hub.calls.some((c) => c.path === "/inbox/bulk")).toBe(false);
  });

  it("goes back to all channels when the scope is gone, reads the scopes again and says so", async () => {
    keep(REVIEWER);
    hub.scoped = () => ({ status: 404, code: "not_found" });
    await mount();
    expect(getInboxScopes().pick).toBeNull();
    expect(rows()).toEqual(["d1", "n1", "r1"]);
    expect(hub.calls.filter((c) => c.path === "/inbox/scopes")).toHaveLength(2);
    expect(toast).toHaveBeenCalledWith(t("inbox-scopes.gone", { name: "Reviewer" }));
    expect(switcher()?.textContent).toBe(t("inbox-scopes.all"));
  });

  it("reads the scope again on an inbox push", async () => {
    await mount();
    await pickScope("Reviewer");
    const before = scopedCalls().length;
    hub.members[REVIEWER.id] = ["r1", "r2", "d1", "x1"];
    await emit("inbox");
    expect(scopedCalls().length).toBe(before + 1);
    expect(rows()).toEqual(["d1", "r1"]);
  });

  it("says nothing is open in the scope, never all caught up, with the way back to all channels", async () => {
    hub.members[REVIEWER.id] = [];
    await mount();
    await pickScope("Reviewer");
    const empty = host.querySelector<HTMLElement>("[data-inbox-scoped-empty]")!;
    expect(empty.textContent).toContain(t("inbox-scopes.empty_title", { name: "Reviewer" }));
    expect(empty.querySelector("[data-inbox-empty-hint]")?.textContent).toBe(t("inbox-scopes.empty_hint"));
    expect(host.textContent).not.toContain(t("inbox-inboxlist.empty_all_done"));
    expect(host.querySelector(".bg-green-tint")).toBeNull();
    await click(empty.querySelector("button"));
    expect(rows()).toEqual(["d1", "n1", "r1"]);
  });

  it("shows no first-run page for an empty scope of an empty Inbox", async () => {
    hub.items = [];
    keep(REVIEWER);
    await mount();
    expect(host.querySelector("[data-inbox-no-sources]")).toBeNull();
    expect(host.querySelector("[data-inbox-scoped-empty]")).not.toBeNull();
  });

  it("Done has only the list's done rows of the scope, without Show older", async () => {
    hub.history = true;
    await mount();
    const older = () => [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("inbox-inboxlist.load_older"));
    await click(host.querySelector('[data-bar-choice="done"]'));
    expect(older()).toBeTruthy();
    await pickScope("Reviewer");
    expect(host.querySelector('[data-bar-choice="done"]')?.getAttribute("aria-checked")).toBe("true");
    expect(rows()).toEqual(["x1"]);
    expect(older()).toBeUndefined();
    expect(host.querySelector("[data-inbox-scope-done-hint]")?.textContent).toBe(t("inbox-scopes.done_hint"));
  });

  it("shows the waiting Agents of the session a scope stands for, and none under another scope", async () => {
    hub.interactions = [
      { id: "ix1", machine_id: "m1", session_id: "s1", session_title: "Fix the login page", kind: "question" },
      { id: "ix2", machine_id: "m2", session_id: "s2", session_title: "Write the notes", kind: "question" },
    ];
    await mount();
    const waiting = () => host.querySelectorAll('[data-group="|action|agents"] a').length;
    expect(waiting()).toBe(2);
    await pickScope("Reviewer");
    expect(waiting()).toBe(1);
    await pickScope("Release bot");
    expect(host.querySelector('[data-group="|action|agents"]')).toBeNull();
    expect(rows()).toEqual(["d1"]);
  });

  it("picks the scope of the session /inbox?session= names, and drops the query", async () => {
    window.history.replaceState(null, "", "/inbox?session=m1/s1");
    await mount();
    expect(getInboxScopes().pick?.id).toBe(REVIEWER.id);
    expect([location.pathname, location.search]).toEqual(["/inbox", ""]);
    expect(rows()).toEqual(["r1"]);
  });

  it("with several managers, picks it for /inbox?session= once the roster is in, and keeps it under the manager it gives", async () => {
    // the roster not read yet: the default is not known, and the scopes are read without naming a manager
    hub.rosterHeld = true;
    resetRoster();
    resetManagerChoice();
    window.history.replaceState(null, "", "/inbox?session=m1/s1");
    await mount();
    expect(getInboxScopes()).toMatchObject({ manager: "", scopes: [REVIEWER, RELEASE, WEB], pick: null });
    expect(location.search).toBe("?session=m1/s1");
    // the roster comes, with another manager as the default: the page is that one's, and the pick lands there
    await act(async () => setRoster({ default: "m-1", managers: [{ id: BUILTIN_MANAGER, name: "Assistant", online: true, builtin: true }, { id: "m-1", name: "Work", online: true }] }));
    await flush();
    expect(getInboxScopes()).toMatchObject({ manager: "m-1", pick: { id: REVIEWER.id } });
    expect(hub.calls.some((c) => c.path === "/inbox/scopes" && c.headers?.["X-Persona-Manager"] === "m-1")).toBe(true);
    expect(JSON.parse(localStorage.getItem(SCOPE_KEY)!)).toEqual({ "m-1": REVIEWER });
    expect([location.pathname, location.search]).toEqual(["/inbox", ""]);
  });
});
