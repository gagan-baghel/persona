// @vitest-environment jsdom
// "Archived agents" (views/agents/AgentArchives.tsx): lists what the hub archived, searches it, restores a row (it leaves
// the list), says when the list cannot be read, and the row menus offer Archive and Close… (#7125) in place of Delete
// chat once the hub has archives.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { Session } from "../../lib/types";

const hub = vi.hoisted(() => ({
  archived: [] as Session[],
  fail: null as Error | null,
  posted: [] as string[],
  features: ["agent_session_archives", "agent_session_archive_close"] as string[],
  listeners: new Set<() => void>(),
}));
vi.mock("../../lib/api", async (original) => {
  const real = await original<typeof import("../../lib/api")>();
  return {
    ...real,
    api: vi.fn(async (path: string, init?: { method?: string }) => {
      if (path === "/sessions/archived") {
        if (hub.fail) throw hub.fail;
        return { sessions: hub.archived };
      }
      if (init?.method === "POST") {
        hub.posted.push(path);
        hub.archived = hub.archived.filter((s) => !path.includes(`/${s.session_id}/unarchive`));
        return { ok: true };
      }
      throw new real.ApiError(404, "not found", {});
    }),
  };
});
vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  const { useSyncExternalStore } = await import("react");
  // one state object per features list: a selector reading machines gets the same array every time
  const machines = [{ id: "mac", name: "Studio", online: true }];
  let last: { features: string[]; state: ReturnType<typeof real.getState> } | undefined;
  const snapshot = (base: ReturnType<typeof real.getState>) => {
    if (last?.features !== hub.features) last = { features: hub.features, state: { ...base, features: hub.features, machines } as ReturnType<typeof real.getState> };
    return last.state;
  };
  return {
    ...real,
    refresh: async () => {},
    useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T): T =>
      useSyncExternalStore(
        (l) => (hub.listeners.add(l), () => void hub.listeners.delete(l)),
        () => select(snapshot(real.getState())),
      ),
  };
});
vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));
import { AgentArchives, filterArchived } from "./AgentArchives";
import { agentRowMenuItems } from "../AgentRowMenu";
import { t } from "../../i18n";
import { avatarParts } from "../../ui/CodingAgentAvatar";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.IS_REACT_ACT_ENVIRONMENT = true;
  g.matchMedia = (q: string) => ({ matches: q.includes("min-width"), addEventListener() {}, removeEventListener() {} });
});

const row = (sid: string, p: Partial<Session> = {}): Session => ({
  machine_id: "mac", session_id: sid, title: `Agent ${sid}`, cwd: `/w/${sid}`, status: "offline", state: "offline", agent: "claude",
  archived: true, updated_at: "2026-11-01T09:00:00Z", ...p,
} as Session);

let root: Root;
let el: HTMLDivElement;
beforeEach(() => {
  hub.archived = [row("a", { title: "Fix the build", last_text: "Done, all green" }), row("b", { agent: "codex", title: "Release notes", updated_at: "2026-11-02T09:00:00Z" })];
  hub.fail = null;
  hub.posted = [];
  hub.features = ["agent_session_archives", "agent_session_archive_close"];
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

const flush = async () => {
  for (let i = 0; i < 5; i++) await act(async () => { await Promise.resolve(); });
};
const titles = () => [...el.querySelectorAll("[data-agent-archives] a")].map((a) => a.textContent ?? "");
const archiveLinks = () => [...el.querySelectorAll("[data-agent-archives] a")].map((a) => a.getAttribute("href"));
const showMore = () => [...el.querySelectorAll("button")].find((b) => b.textContent === t("agents-archives.show_more"));

function chooseFilter(label: string, value: string) {
  const select = el.querySelector<HTMLSelectElement>(`select[aria-label="${label}"]`)!;
  act(() => {
    select.value = value;
    select.dispatchEvent(new Event("change", { bubbles: true }));
  });
  expect(select.value).toBe(value);
}

function search(value: string) {
  const input = el.querySelector("input")!;
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
}


// an avatar draws its letter until its tables are in (ui/CodingAgentAvatar.tsx, #18057): in before the rows render
beforeAll(() => avatarParts.load());

describe("Archived agents", () => {
  it("lists the archived agents newest first and restores one", async () => {
    act(() => root.render(<AgentArchives onToggleSidebar={() => {}} />));
    await flush();
    chooseFilter(t("agents-archives.computer"), "mac");
    expect(titles().map((x) => x.slice(0, 13))).toEqual(["Release notes", "Fix the build"]);
    const restore = [...el.querySelectorAll("[data-agent-archives] button")].find((b) => b.getAttribute("title") === t("agents-archives.restore_label", { title: "Fix the build" })) as HTMLButtonElement;
    await act(async () => restore.click());
    await flush();
    expect(hub.posted).toEqual(["/sessions/mac/a/unarchive"]);
    expect(titles()).toHaveLength(1);
    expect(titles()[0]).toContain("Release notes");
  });

  it("searches title, folder, computer, agent and last words", () => {
    const machines = [{ id: "mac", name: "Studio", online: true }] as never;
    expect(filterArchived(hub.archived, "green", machines).map((s) => s.session_id)).toEqual(["a"]);
    expect(filterArchived(hub.archived, "/w/b", machines).map((s) => s.session_id)).toEqual(["b"]);
    expect(filterArchived(hub.archived, "studio", machines)).toHaveLength(2);
    expect(filterArchived(hub.archived, "codex", machines).map((s) => s.session_id)).toEqual(["b"]);
  });

  it("appends matching rows in order and resets the visible batch on each filter change", async () => {
    const matches = Array.from({ length: 120 }, (_, n) => row(String(n).padStart(3, "0"), { agent: "codex" }));
    const expected = matches.map((s) => `/s/mac/${s.session_id}`);
    hub.archived = [...matches, row("other", { machine_id: "laptop", agent: "codex", title: "Agent 000 from Studio" })];
    act(() => root.render(<AgentArchives onToggleSidebar={() => {}} />));
    await flush();
    expect(archiveLinks()).toHaveLength(40);
    expect(el.querySelector('[role="status"]')?.textContent).toBe(t("agents-archives.showing", { shown: 40, matches: 121 }));
    act(() => showMore()!.click());
    expect(archiveLinks()).toHaveLength(80);

    chooseFilter(t("agents-archives.computer"), "mac");
    expect(archiveLinks()).toEqual(expected.slice(0, 40));
    act(() => showMore()!.click());
    chooseFilter(t("agents-archives.runtime"), "codex");
    expect(archiveLinks()).toEqual(expected.slice(0, 40));
    act(() => showMore()!.click());
    search("Studio");
    expect(archiveLinks()).toEqual(expected.slice(0, 40));
    act(() => showMore()!.click());
    expect(archiveLinks()).toEqual(expected.slice(0, 80));
    expect(document.activeElement?.getAttribute("href")).toBe(expected[40]);
    act(() => showMore()!.click());
    expect(archiveLinks()).toEqual(expected);
    expect(document.activeElement?.getAttribute("href")).toBe(expected[80]);
    expect(el.querySelector('[role="status"]')?.textContent).toBe(t("agents-archives.showing", { shown: 120, matches: 120 }));
    expect(showMore()).toBeUndefined();

    act(() => {
      el.querySelector("input")!.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    });
    expect(el.querySelector("input")!.value).toBe("");
    expect(archiveLinks()).toEqual(expected.slice(0, 40));
    expect(hub.posted).toEqual([]);
  });

  it("intersects exact computer and runtime identities with text, including empty intersections", async () => {
    hub.archived = [
      row("history", { agent: undefined, source_kind: "codex_history", title: "Release notes" }),
      row("changelog", { agent: "codex", title: "Changelog" }),
      row("claude", { agent: "claude", title: "Codex release notes" }),
      row("laptop", { machine_id: "laptop", agent: "codex", title: "Studio release notes" }),
    ];
    act(() => root.render(<AgentArchives onToggleSidebar={() => {}} />));
    await flush();
    chooseFilter(t("agents-archives.computer"), "mac");
    chooseFilter(t("agents-archives.runtime"), "codex");
    search("release");
    expect(archiveLinks()).toEqual(["/s/mac/history"]);
    chooseFilter(t("agents-archives.computer"), "laptop");
    expect(archiveLinks()).toEqual(["/s/laptop/laptop"]);
    search("");
    chooseFilter(t("agents-archives.runtime"), "claude");
    expect(archiveLinks()).toEqual([]);
    expect(el.textContent).toContain(t("agents-archives.no_filter_results"));
    expect(showMore()).toBeUndefined();
    chooseFilter(t("agents-archives.runtime"), "");
    expect(archiveLinks()).toEqual(["/s/laptop/laptop"]);
    expect(hub.posted).toEqual([]);
  });

  it("says when there are none, and when the list cannot be read", async () => {
    hub.archived = [];
    act(() => root.render(<AgentArchives onToggleSidebar={() => {}} />));
    await flush();
    expect(el.textContent).toContain(t("agents-archives.empty_title"));
    act(() => root.unmount());
    root = createRoot(el);
    hub.fail = new Error("manager offline");
    act(() => root.render(<AgentArchives onToggleSidebar={() => {}} />));
    await flush();
    expect(el.textContent).toContain(t("agents-archives.load_failed"));
    expect(el.textContent).toContain("manager offline");
  });

  it("explains an older hub instead of an empty list", async () => {
    hub.features = ["terminal_stream"];
    act(() => root.render(<AgentArchives onToggleSidebar={() => {}} />));
    await flush();
    expect(el.textContent).toContain(t("agents-archives.unsupported_title"));
  });

  it("goes back to the Agents list from its header, at every width (a phone had only the sidebar button)", async () => {
    history.replaceState(null, "", "/agents/archived");
    act(() => root.render(<AgentArchives onToggleSidebar={() => {}} />));
    await flush();
    const back = el.querySelector<HTMLButtonElement>(`header button[aria-label="${t("agents-archives.back")}"]`);
    expect(back).not.toBeNull();
    // not hidden at any width, unlike the sidebar button beside it
    expect(back!.className).not.toMatch(/\bhidden\b/);
    act(() => back!.click());
    expect(location.pathname).toBe("/agents");
  });
});

describe("the row menu", () => {
  const live: Session = { machine_id: "mac", session_id: "s", title: "Live", cwd: "/w", status: "idle", state: "idle", agent: "claude", pane_id: "p" };
  const keys = (s: Session, features: string[]) =>
    agentRowMenuItems(s, { pinned: false, muted: false, onRename() {}, onDelete() {}, features }).filter((i) => ["archive", "close", "delete"].includes(i.key));

  it("offers Archive and one Close… instead of Delete chat, after a hairline (#7125)", () => {
    const items = keys(live, hub.features);
    expect(items.map((i) => [i.key, Boolean(i.disabled), Boolean(i.divider)])).toEqual([["archive", false, true], ["close", false, false]]);
    expect(items[1]).toMatchObject({ label: t("agentmenus.close"), danger: true });
    expect(keys({ ...live, status: "offline", state: "offline" }, hub.features).map((i) => i.key)).toEqual(["archive"]);
    expect(keys({ ...live, status: "offline", state: "offline" }, ["terminal_stream"]).map((i) => i.key)).toEqual(["delete"]);
    // an older hub without archives: Close… still closes, and takes the hairline
    expect(keys(live, ["terminal_stream"]).map((i) => [i.key, Boolean(i.divider)])).toEqual([["close", true], ["delete", false]]);
  });

  it("keeps Close… while the agent works; only Archive waits, saying why", () => {
    const busy = keys({ ...live, status: "working", state: "working" }, hub.features);
    expect(busy.map((i) => [i.key, Boolean(i.disabled)])).toEqual([["archive", true], ["close", false]]);
    expect(busy[0].detail).toBe(t("agentmenus.archive_busy"));
    expect(busy[1].detail).toBeUndefined();
    const serving = keys({ ...live, ports: [{ port: 3000 }] }, hub.features);
    expect(serving.map((i) => [i.key, Boolean(i.disabled)])).toEqual([["archive", false], ["close", false]]);
  });

  it("removes an untouched Persona start from the Hub list even when its computer cannot close it", () => {
    const leftover: Session = { ...live, started_by_persona: true, status: "unknown", state: "unknown", updated_at: "0001-01-01T00:00:00Z" };
    const actions = (s: Session) => keys(s, hub.features).map((item) => item.key);
    expect(actions(leftover)).toEqual(["archive", "delete"]);
    expect(actions({ ...leftover, updated_at: undefined })).toContain("delete");
    expect(actions({ ...live, status: "offline", state: "offline", start_error: "missing launcher" })).toContain("delete");
    for (const changes of [
      { updated_at: "2026-11-20T03:00:00Z" }, { started_by_persona: false }, { starting: true },
      { last_text: "A previous exchange" }, { rev: 3 }, { source_kind: "codex_history" },
      { awaiting_first_message: true }, { status: "working", state: "working" }, { pending_interactions: 1 },
      { capabilities: { read: true, send: true, terminal: true } }, { assistant: true }, { archived: true },
      { undelivered: [{ id: "send", text: "later", at: "2026-11-20T03:00:00Z", state: "waiting", computer: "Studio" }] },
    ] satisfies Partial<Session>[]) expect(actions({ ...leftover, ...changes })).not.toContain("delete");
  });

  it("opens the one Close… dialog for the row", async () => {
    const { onOpenCloseAgent } = await import("../../lib/close-agent");
    const opened: Session[] = [];
    const stop = onOpenCloseAgent((s) => opened.push(s));
    for (const s of [live, { ...live, status: "working", state: "working" } as Session]) keys(s, hub.features).find((i) => i.key === "close")!.onSelect();
    stop();
    expect(opened.map((s) => s.status)).toEqual(["idle", "working"]);
  });

  it("disables Close…, saying why, only for a busy agent whose node offers no plain close", () => {
    const noPlainClose = { ...live, status: "working", state: "working", capabilities: { read: true, send: true, terminal: false } } as Session;
    const close = keys(noPlainClose, hub.features).find((i) => i.key === "close")!;
    expect(close).toMatchObject({ disabled: true, detail: t("agentmenus.close_busy") });
    expect(keys({ ...noPlainClose, status: "idle", state: "idle" }, hub.features).find((i) => i.key === "close")?.disabled).toBeFalsy();
  });
});
