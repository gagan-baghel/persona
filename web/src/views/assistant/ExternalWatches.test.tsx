// @vitest-environment jsdom
/// <reference types="node" />
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative, resolve, sep } from "node:path";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { setToken } from "../../lib/api";
import { chooseManager, MANAGER_HEADER, resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { resetRoster, setRoster } from "../../lib/managers";
import type { ExternalWatchView } from "../../lib/watches";

const hub = vi.hoisted(() => ({
  listeners: new Map<string, Set<(msg: Record<string, unknown>) => void>>(),
}));

vi.mock("../../lib/store", async (original) => {
  const actual = await original<typeof import("../../lib/store")>();
  return {
    ...actual,
    onHubEvent(type: string, fn: (msg: Record<string, unknown>) => void) {
      let set = hub.listeners.get(type);
      if (!set) hub.listeners.set(type, (set = new Set()));
      set.add(fn);
      return () => set.delete(fn);
    },
  };
});

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
});

import { Routines } from "./Routines";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

const fixtureWatches = (): ExternalWatchView[] => [
  {
    id: "watch_mail_1",
    title: "Alice emails",
    source: "mail",
    source_label: "Mail · Inbox",
    senders: ["alice@example.com"],
    match_summary: "Mail · Inbox · From alice@example.com",
    on_match: "notify",
    on_match_label: "Notify me directly",
    one_shot: false,
    lifecycle_label: "Always on until turned off",
    status: "active",
    status_label: "Watching",
    trigger_count: 3,
    last_triggered_at: "2026-12-04T08:15:00Z",
    created_at: "2026-12-01T08:00:00Z",
    updated_at: "2026-12-04T08:15:00Z",
  },
  {
    id: "watch_lark_2",
    title: "Billing mentions in group",
    source: "lark",
    source_label: "Lark chat",
    keywords: ["billing"],
    mentions: ["@me"],
    match_summary: "Lark chat · Keywords: billing · Mentions @me",
    on_match: "wake",
    on_match_label: "Ask Persona to read and follow up",
    instruction: "Summarize and draft a reply",
    one_shot: false,
    lifecycle_label: "Always on until turned off",
    status: "paused",
    status_label: "Paused",
    trigger_count: 0,
    created_at: "2026-12-02T08:00:00Z",
    updated_at: "2026-12-03T08:00:00Z",
    space: "health",
    space_label: "Health",
  },
  {
    id: "watch_gh_3",
    title: "Release PR update",
    source: "github",
    source_label: "GitHub · example/repo · PR #42",
    source_detail: "example/repo · PR #42",
    keywords: ["ready"],
    match_summary: "GitHub · example/repo · PR #42 · Keywords: ready",
    on_match: "notify",
    on_match_label: "Notify me directly",
    one_shot: true,
    lifecycle_label: "Once",
    status: "completed",
    status_label: "Triggered",
    trigger_count: 1,
    last_triggered_at: "2026-12-04T07:00:00Z",
    created_at: "2026-12-03T08:00:00Z",
    updated_at: "2026-12-04T07:00:00Z",
  },
];

let watches: ExternalWatchView[];
let watchesStatus: number;
let pauseReply: ((id: string) => Response) | undefined;
let resumeReply: ((id: string) => Response) | undefined;
let deleteReply: ((id: string) => Response) | undefined;
let requests: { method: string; path: string; manager: string | null }[];
let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 10; i++) {
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
  }
};

beforeEach(async () => {
  await initI18n("en");
  hub.listeners.clear();
  resetRoster();
  resetManagerChoice();
  setRosterDefault("assistant");
  setToken("watches-test-token");
  watches = fixtureWatches();
  watchesStatus = 200;
  pauseReply = undefined;
  resumeReply = undefined;
  deleteReply = undefined;
  requests = [];

  vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input);
    const method = init?.method ?? "GET";
    const manager = new Headers(init?.headers).get(MANAGER_HEADER);
    requests.push({ method, path, manager });

    if (path === "/api/v1/assistant/tasks") return Promise.resolve(json({ tasks: [] }));
    if (path === "/api/v1/assistant/runs") return Promise.resolve(json({ runs: [] }));
    if (path === "/api/v1/assistant/watches" && method === "GET") {
      if (watchesStatus !== 200) return Promise.resolve(json({ error: "watches error" }, watchesStatus));
      const counts = {
        active: watches.filter((w) => w.status === "active").length,
        paused: watches.filter((w) => w.status === "paused").length,
        completed: watches.filter((w) => w.status === "completed").length,
        total: watches.length,
      };
      return Promise.resolve(json({ watches, counts }));
    }
    const pauseMatch = /^\/api\/v1\/assistant\/watches\/([^/]+)\/pause$/.exec(path);
    if (pauseMatch && method === "POST") {
      const id = decodeURIComponent(pauseMatch[1]);
      if (pauseReply) return Promise.resolve(pauseReply(id));
      watches = watches.map((w) => (w.id === id ? { ...w, status: "paused", status_label: "Paused" } : w));
      const updated = watches.find((w) => w.id === id);
      return Promise.resolve(updated ? json({ watch: updated }) : json({ error: "not found" }, 404));
    }
    const resumeMatch = /^\/api\/v1\/assistant\/watches\/([^/]+)\/resume$/.exec(path);
    if (resumeMatch && method === "POST") {
      const id = decodeURIComponent(resumeMatch[1]);
      if (resumeReply) return Promise.resolve(resumeReply(id));
      watches = watches.map((w) => (w.id === id ? { ...w, status: "active", status_label: "Watching" } : w));
      const updated = watches.find((w) => w.id === id);
      return Promise.resolve(updated ? json({ watch: updated }) : json({ error: "not found" }, 404));
    }
    const deleteMatch = /^\/api\/v1\/assistant\/watches\/([^/]+)$/.exec(path);
    if (deleteMatch && method === "DELETE") {
      const id = decodeURIComponent(deleteMatch[1]);
      if (deleteReply) return Promise.resolve(deleteReply(id));
      watches = watches.filter((w) => w.id !== id);
      return Promise.resolve(new Response(null, { status: 204 }));
    }
    if (path === "/api/v1/model-config") return Promise.resolve(json({ providers: [] }));
    throw new Error(`Unexpected request: ${method} ${path}`);
  }));

  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  hub.listeners.clear();
  resetRoster();
  resetManagerChoice();
  setToken("");
  vi.unstubAllGlobals();
});

const render = async () => {
  await act(async () => root.render(<Routines onToggleSidebar={() => {}} />));
  await flush();
};

const watchSection = () => host.querySelector<HTMLElement>("[data-assistant-watches]");

describe("ExternalWatchesSection in Routines", () => {
  it("renders plain-language watch details across active, paused, and completed items with zero engineering jargon", async () => {
    await render();
    const section = watchSection();
    expect(section).not.toBeNull();
    const text = section!.textContent ?? "";

    expect(text).toContain(t("assistant-watches.title"));
    expect(text).toContain("1 active · 1 paused");
    expect(text).toContain("Alice emails");
    expect(text).toContain("Mail · Inbox");
    expect(text).toContain("alice@example.com");
    expect(text).toContain("Notify me directly");
    expect(text).toContain("Always on until turned off");
    expect(text).toContain("3 matches");

    expect(text).toContain("Billing mentions in group");
    expect(text).toContain("Lark chat");
    expect(text).toContain("billing");
    expect(text).toContain("@me");
    expect(text).toContain("Ask Persona to read and follow up");
    expect(text).toContain("Summarize and draft a reply");
    expect(text).toContain("Not matched yet");
    expect(text).toContain("Health");

    expect(text).toContain("Release PR update");
    expect(text).toContain("GitHub · example/repo · PR #42");
    expect(text).toContain("Once");
    expect(text).toContain("Triggered");

    for (const jargon of ["external_ref", "pre_filter", "binding", "watch_mail_1", "watch_lark_2", "watch_gh_3"]) {
      expect(text).not.toContain(jargon);
    }
  });

  it("pauses active watches, resumes paused watches, and re-arms completed one-shot watches", async () => {
    await render();

    const pauseBtn = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("assistant-watches.pause_label", { title: "Alice emails" })}"]`);
    expect(pauseBtn).not.toBeNull();
    await act(async () => pauseBtn!.click());
    await flush();

    expect(requests.some((r) => r.method === "POST" && r.path === "/api/v1/assistant/watches/watch_mail_1/pause")).toBe(true);
    expect(watchSection()!.textContent).toContain("2 paused");

    const resumeBtn = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("assistant-watches.resume_label", { title: "Billing mentions in group" })}"]`);
    expect(resumeBtn).not.toBeNull();
    await act(async () => resumeBtn!.click());
    await flush();

    expect(requests.some((r) => r.method === "POST" && r.path === "/api/v1/assistant/watches/watch_lark_2/resume")).toBe(true);
    expect(watchSection()!.textContent).toContain("1 active · 1 paused");

    const watchAgainBtn = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("assistant-watches.resume_label", { title: "Release PR update" })}"]`);
    expect(watchAgainBtn?.textContent).toContain(t("assistant-watches.watch_again"));
    await act(async () => watchAgainBtn!.click());
    await flush();

    expect(requests.some((r) => r.method === "POST" && r.path === "/api/v1/assistant/watches/watch_gh_3/resume")).toBe(true);
    expect(watchSection()!.textContent).toContain("2 active · 1 paused");
  });

  it("rolls back optimistic pause and reloads when the server rejects", async () => {
    pauseReply = () => json({ error: "already completed", code: "watch_already_completed" }, 409);
    await render();

    const pauseBtn = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("assistant-watches.pause_label", { title: "Alice emails" })}"]`);
    await act(async () => pauseBtn!.click());
    await flush();

    // Still active after rollback + reload.
    expect(host.querySelector<HTMLButtonElement>(`button[aria-label="${t("assistant-watches.pause_label", { title: "Alice emails" })}"]`)).not.toBeNull();
    expect(requests.filter((r) => r.method === "GET" && r.path === "/api/v1/assistant/watches").length).toBeGreaterThanOrEqual(2);
  });

  it("requires confirmation dialog before deleting a watch and cancels cleanly", async () => {
    await render();

    const delBtn = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("assistant-watches.delete_label", { title: "Alice emails" })}"]`);
    expect(delBtn).not.toBeNull();
    await act(async () => delBtn!.click());
    await flush();

    const dialog = document.querySelector<HTMLElement>('[role="dialog"]');
    expect(dialog).not.toBeNull();
    expect(dialog!.textContent).toContain(t("assistant-watches.delete_title"));
    expect(dialog!.textContent).toContain("Alice emails");

    // Cancel keeps the watch and makes zero DELETE calls.
    const cancelBtn = [...dialog!.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === t("common.cancel"));
    expect(cancelBtn).toBeDefined();
    await act(async () => cancelBtn!.click());
    await flush();
    expect(document.querySelector('[role="dialog"]')).toBeNull();
    expect(requests.some((r) => r.method === "DELETE")).toBe(false);
    expect(watchSection()!.textContent).toContain("Alice emails");

    // Confirming deletes the watch and removes it from the list.
    await act(async () => delBtn!.click());
    await flush();
    const confirmBtn = [...document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')].find(
      (b) => b.textContent?.trim() === t("assistant-watches.delete_confirm"),
    );
    expect(confirmBtn).toBeDefined();
    await act(async () => confirmBtn!.click());
    await flush();

    expect(requests.some((r) => r.method === "DELETE" && r.path === "/api/v1/assistant/watches/watch_mail_1")).toBe(true);
    expect(document.querySelector('[role="dialog"]')).toBeNull();
    expect(watchSection()!.textContent).not.toContain("Alice emails");
  });

  it("shows plain-language empty state when there are no watches", async () => {
    watches = [];
    await render();
    const text = watchSection()!.textContent ?? "";
    expect(text).toContain(t("assistant-watches.empty_title"));
    expect(text).toContain(t("assistant-watches.empty_body"));
  });

  it("hides gracefully on older hubs answering 404 and shows Retry on 5xx", async () => {
    watchesStatus = 404;
    await render();
    expect(watchSection()).toBeNull();

    act(() => root.unmount());
    watchesStatus = 500;
    root = createRoot(host);
    await render();
    expect(watchSection()!.querySelector('[role="alert"]')?.textContent).toContain("watches error");
    watchesStatus = 200;
    const retryBtn = [...watchSection()!.querySelectorAll<HTMLButtonElement>("button")].find(
      (b) => b.textContent?.trim() === t("assistant-watches.retry"),
    );
    expect(retryBtn).toBeDefined();
    await act(async () => retryBtn!.click());
    await flush();
    expect(watchSection()!.textContent).toContain("Alice emails");
  });

  it("reloads live on assistant_watches events for the shown manager only", async () => {
    setRoster({
      default: "assistant",
      managers: [
        { id: "assistant", name: "Personal", online: true, builtin: true },
        { id: "m-2", name: "Work", online: true },
      ],
    });
    chooseManager("assistant");
    await render();
    const initialReads = requests.filter((r) => r.method === "GET" && r.path === "/api/v1/assistant/watches").length;

    // Another manager's event must be ignored.
    await act(async () => {
      hub.listeners.get("assistant_watches")?.forEach((fn) => fn({ type: "assistant_watches", manager: "m-2" }));
      await new Promise((r) => setTimeout(r, 320));
    });
    await flush();
    expect(requests.filter((r) => r.method === "GET" && r.path === "/api/v1/assistant/watches").length).toBe(initialReads);

    // Matching manager's event reloads watches live.
    watches = [...watches, {
      ...fixtureWatches()[0],
      id: "watch_live_new",
      title: "Live added watch",
    }];
    await act(async () => {
      hub.listeners.get("assistant_watches")?.forEach((fn) => fn({ type: "assistant_watches" }));
      await new Promise((r) => setTimeout(r, 320));
    });
    await flush();
    expect(watchSection()!.textContent).toContain("Live added watch");
  });

  it.each([
    { lang: "en", title: "Watching for you", empty: "Nothing being watched" },
    { lang: "zh-Hans", title: "正在帮你盯的事", empty: "还没有正在盯的事" },
    { lang: "ja", title: "見守っていること", empty: "見守っているものはありません" },
  ])("localizes cleanly in $lang", async ({ lang, title, empty }) => {
    await initI18n(lang);
    watches = [];
    await render();
    const text = watchSection()!.textContent ?? "";
    expect(text).toContain(title);
    expect(text).toContain(empty);
  });

  it("keeps watch modules and i18n strings completely off the first screen", () => {
    const startup = JSON.parse(readFileSync(resolve(__dirname, "../../i18n/startup-namespaces.json"), "utf8")) as string[];
    expect(startup.some((entry) => entry.startsWith("assistant-watches"))).toBe(false);

    const srcRoot = resolve(__dirname, "../..");
    const walk = (dir: string): string[] =>
      readdirSync(dir).flatMap((name) => {
        const p = join(dir, name);
        if (statSync(p).isDirectory()) return walk(p);
        return /\.tsx?$/.test(name) && !/\.test\.tsx?$/.test(name) ? [p] : [];
      });
    const staticWatchImport = /^import\s+(?!type\b)[^;]*from\s+["'][^"']*(?:ExternalWatches|lib\/watches)["']/m;
    const importers = walk(srcRoot)
      .filter((file) => staticWatchImport.test(readFileSync(file, "utf8")))
      .map((file) => relative(srcRoot, file).split(sep).join("/"));
    expect(importers.sort()).toEqual(["views/assistant/ExternalWatches.tsx", "views/assistant/Routines.tsx"]);
  });
});
