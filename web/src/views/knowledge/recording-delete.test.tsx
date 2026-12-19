// @vitest-environment jsdom
// Deleting meeting recordings from the Knowledge list and detail page: eligibility (all-day and active meetings excluded),
// confirmation dialog, 10-second client-side Undo window, independent pending timers, pagehide/visibilitychange keepalive
// flush, error recovery (403 kb_read_only / 500 / network), cache purging, and linked project refresh.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { connectModuleHub, resetModulesForTest } from "../../core/module-host";
import { resetKBDetailPartsForTest } from "../../core/ModuleKBDetail";
import { initI18n, t } from "../../i18n";
import { setToken } from "../../lib/api";
import type { KBDetailResponse, KBEntry, KBResult } from "../../lib/kb";
import { chooseManager, MANAGER_HEADER, resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { getState, reset as resetStore, subscribe } from "../../lib/store";
import { dropToastsSaying, Toasts } from "../../ui/atoms";
import { known, listKey, lists, remember, searches, searchKey } from "./cache";
import { EntryDetail } from "./KBDetail";
import { ListPane } from "./KBList";
import {
  isAllDayRecording,
  isRecordingInProgress,
  parseActiveRecordingIds,
  RECORDING_DELETE_UNDO_MS,
  RECORDING_STALE_MS,
  resetRecordingDeletesForTest,
  scheduleRecordingDelete,
  useLiveRecordingRunning,
} from "./recording-delete";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const PHONE_ID = "11111111-1111-4111-8111-111111111111";
const BOT_ID = "22222222-2222-4222-8222-222222222222";
const DAY_ID = "33333333-3333-4333-8333-333333333333";
const ACTIVE_ID = "44444444-4444-4444-8444-444444444444";
const NOTE_ID = "55555555-5555-4555-8555-555555555555";
const MERGED_ID = "66666666-6666-4666-8666-666666666666";

type RecordedCall = { method: string; path: string; search: string; keepalive?: boolean; headers: Headers };

let host: HTMLDivElement;
let root: Root;
let calls: RecordedCall[];
let meetings: KBEntry[];
let recordings: KBEntry[];
let activeNow: { id: string; name: string; device: string; started_at: string }[];
let searchResults: KBResult[];
let details: Record<string, KBDetailResponse>;
let deleteHandler: (id: string, call: RecordedCall) => Promise<Response> | Response;

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

const recEntry = (over: Partial<KBEntry> & { id: string; name: string }): KBEntry => ({
  kind: "recordings",
  relevance: 1,
  recording_kind: "meeting",
  updated: "2026-11-10T09:00:00Z",
  ...over,
});

const importedMeeting = (id: string, name: string, over: Partial<KBEntry> = {}): KBEntry => ({
  kind: "meetings",
  id,
  name,
  relevance: 1,
  importance: "P1",
  updated: "2026-11-10T09:00:00Z",
  source: "calendar",
  ...over,
});

const flushMicrotasks = () =>
  act(async () => {
    for (let i = 0; i < 12; i++) await Promise.resolve();
  });

const row = (name: string) =>
  [...host.querySelectorAll<HTMLAnchorElement>("a")].find((a) => a.textContent?.includes(name));
const menuItem = (label: string) =>
  [...document.body.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((b) => b.textContent?.includes(label));
const dialogButton = (label: string) =>
  [...document.body.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')].find((b) => b.textContent?.trim() === label);
const activeToasts = () =>
  [...document.body.querySelectorAll<HTMLElement>('[aria-live="polite"] > div:not([data-closing])')];
const activeToastButton = (label: string, matchingText?: string) => {
  const rows = matchingText ? activeToasts().filter((el) => el.textContent?.includes(matchingText)) : activeToasts();
  for (const el of rows) {
    const btn = [...el.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === label);
    if (btn) return btn;
  }
  return undefined;
};
const deleteCalls = () => calls.filter((c) => c.method === "DELETE");

function setVisibilityState(state: DocumentVisibilityState) {
  Object.defineProperty(document, "visibilityState", { configurable: true, value: state });
}

beforeEach(async () => {
  await initI18n("en");
  localStorage.clear();
  resetManagerChoice();
  resetStore();
  connectModuleHub(getState, subscribe);
  resetModulesForTest();
  resetKBDetailPartsForTest();
  resetRecordingDeletesForTest();
  lists.clear();
  searches.clear();
  setToken("synthetic-token");
  setRosterDefault("assistant");
  window.history.replaceState({}, "", "/kb/meetings");
  setVisibilityState("visible");

  calls = [];
  meetings = [importedMeeting("imported-1", "Imported calendar notes")];
  recordings = [
    recEntry({ id: PHONE_ID, name: "Sprint planning", extra: "phone" }),
    recEntry({ id: BOT_ID, name: "Bot standup", extra: "lark" }),
    recEntry({ id: DAY_ID, name: "All-day log", recording_kind: "day", extra: "watch" }),
    recEntry({ id: ACTIVE_ID, name: "Live sync", extra: "phone" }),
    recEntry({ id: NOTE_ID, name: "Quick voice note", recording_kind: "note", extra: "phone" }),
  ];
  activeNow = [{ id: ACTIVE_ID, name: "Live sync", device: "phone", started_at: "2026-11-10T09:00:00Z" }];
  searchResults = [
    { entry: recordings[0]!, count: 2 },
    { entry: recordings[1]!, count: 1 },
  ];
  details = {
    [`recordings/${PHONE_ID}`]: {
      detail: {
        kind: "recordings",
        id: PHONE_ID,
        path: `recordings/${PHONE_ID}`,
        meta: {
          title: "Sprint planning",
          kind: "meeting",
          device: "phone",
          started_at: "2026-11-10T08:00:00Z",
          ended_at: "2026-11-10T08:30:00Z",
          complete: true,
        },
        segments: [{ start: 0, end: 5, text: "Let us finalize the sprint scope." }],
      },
    },
    [`recordings/${BOT_ID}`]: {
      detail: {
        kind: "recordings",
        id: BOT_ID,
        path: `recordings/${BOT_ID}`,
        meta: {
          title: "Bot standup",
          kind: "meeting",
          device: "lark",
          started_at: "2026-11-10T09:00:00Z",
          ended_at: "2026-11-10T09:15:00Z",
          complete: true,
          room: { state: "ended" },
        },
        segments: [{ start: 0, end: 4, text: "Daily updates from the meeting bot." }],
      },
    },
    [`recordings/${DAY_ID}`]: {
      detail: {
        kind: "recordings",
        id: DAY_ID,
        path: `recordings/${DAY_ID}`,
        meta: {
          title: "All-day log",
          kind: "day",
          day: "2026-11-10",
          started_at: "2026-11-10T06:00:00Z",
          complete: true,
        },
      },
    },
    [`recordings/${ACTIVE_ID}`]: {
      detail: {
        kind: "recordings",
        id: ACTIVE_ID,
        path: `recordings/${ACTIVE_ID}`,
        meta: {
          title: "Live sync",
          kind: "meeting",
          device: "phone",
          started_at: new Date().toISOString(),
          updated: new Date().toISOString(),
          complete: false,
        },
      },
    },
    "projects/alpha": {
      detail: {
        kind: "projects",
        id: "alpha",
        path: "projects/alpha",
        meta: { name: "Alpha", status: "active" },
        summary: "# Alpha",
        links: [
          { kind: "recordings", id: PHONE_ID, name: "Sprint planning", relevance: 1 },
          { kind: "people", id: "ada", name: "Ada", relevance: 1 },
        ],
      },
    },
  };
  deleteHandler = (id) => {
    recordings = recordings.filter((r) => r.id.toLowerCase() !== id.toLowerCase());
    searchResults = searchResults.filter((r) => !(r.entry.kind === "recordings" && r.entry.id.toLowerCase() === id.toLowerCase()));
    const proj = details["projects/alpha"]?.detail;
    if (proj?.links) {
      proj.links = proj.links.filter((l) => !(l.kind === "recordings" && l.id.toLowerCase() === id.toLowerCase()));
    }
    return json({ deleted: true });
  };

  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string | URL, init?: RequestInit) => {
      const parsed = new URL(typeof input === "string" ? input : input.toString(), "http://hub.example");
      const path = parsed.pathname.replace(/^\/api\/v1/, "");
      const method = (init?.method ?? "GET").toUpperCase();
      const recorded: RecordedCall = {
        method,
        path,
        search: parsed.search,
        keepalive: init?.keepalive,
        headers: new Headers(init?.headers),
      };
      calls.push(recorded);

      if (method === "GET" && path === "/kb/meetings") return json({ items: meetings, tags: [] });
      if (method === "GET" && path === "/kb/recordings") return json({ items: recordings, tags: [] });
      if (method === "GET" && path === "/recordings" && parsed.searchParams.get("now") === "1") {
        return json({ now: activeNow });
      }
      if (method === "GET" && path === "/kb-search") return json({ results: searchResults });
      if (method === "GET" && path.startsWith("/kb/")) {
        const key = decodeURIComponent(path.slice(4));
        if (details[key]) return json(details[key]);
        return json({ code: "not_found", error: "not found" }, 404);
      }
      if (method === "DELETE" && path.startsWith("/kb/recordings/")) {
        const id = decodeURIComponent(path.slice("/kb/recordings/".length));
        return deleteHandler(id, recorded);
      }
      return json({ error: `unexpected ${method} ${path}` }, 500);
    }),
  );

  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  const lingeringToastTexts = [...document.body.querySelectorAll<HTMLElement>('[aria-live="polite"] > div > span')]
    .map((el) => el.textContent ?? "")
    .filter(Boolean);
  vi.useRealTimers();
  resetRecordingDeletesForTest();
  await act(async () => root.unmount());
  for (const text of lingeringToastTexts) dropToastsSaying(text);
  host.remove();
  document.body.innerHTML = "";
  setVisibilityState("visible");
  resetModulesForTest();
  resetKBDetailPartsForTest();
  resetManagerChoice();
  resetStore();
  lists.clear();
  searches.clear();
  vi.unstubAllGlobals();
});

async function renderMeetingsList(selected?: { kind: string; id: string }) {
  await act(async () =>
    root.render(
      <>
        <ListPane kind="meetings" selected={selected} detailOpen={false} reloadKey={0} onToggleSidebar={() => {}} onOpen={() => {}} />
        <Toasts />
      </>,
    ),
  );
  await flushMicrotasks();
}

async function openContextMenuAndConfirm(name: string) {
  const target = row(name);
  expect(target).toBeTruthy();
  await act(async () => {
    target!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 40, clientY: 40 }));
  });
  const item = menuItem(t("knowledge-kblist.delete"));
  expect(item).toBeTruthy();
  await act(async () => item!.click());
  expect(document.body.textContent).toContain(t("knowledge-kblist.delete_recording_title"));
  expect(document.body.textContent).toContain(t("knowledge-kblist.delete_recording_confirm", { name }));
  const confirm = dialogButton(t("knowledge-kblist.delete"));
  expect(confirm).toBeTruthy();
  await act(async () => confirm!.click());
  await flushMicrotasks();
}

describe("recording delete eligibility helpers", () => {
  const now = Date.parse("2026-11-10T12:00:00Z");

  it("identifies all-day recordings from list entry or detail metadata", () => {
    expect(isAllDayRecording({ recording_kind: "day" })).toBe(true);
    expect(isAllDayRecording({ recording_kind: "meeting" }, { kind: "day" })).toBe(true);
    expect(isAllDayRecording({ recording_kind: "meeting" }, { kind: "meeting" })).toBe(false);
    expect(isAllDayRecording({ recording_kind: "note" }, { kind: "note" })).toBe(false);
  });

  it("identifies active phone, bot, stale, stopped, trimmed and module-off recordings", () => {
    // Active phone recording: incomplete, no ended_at, recently updated
    expect(isRecordingInProgress({ complete: false, started_at: "2026-11-10T11:30:00Z", updated: "2026-11-10T11:58:00Z" }, null, undefined, now)).toBe(true);
    // Active Feishu meeting bot room even if meta.complete is missing
    expect(isRecordingInProgress({ complete: true, room: { state: "ready" } }, null, undefined, now)).toBe(true);
    expect(isRecordingInProgress({ complete: true }, { state: "connecting" }, undefined, now)).toBe(true);
    // Finished phone recording (complete + ended_at)
    expect(isRecordingInProgress({ complete: true, ended_at: "2026-11-10T11:50:00Z" }, null, undefined, now)).toBe(false);
    // Finished bot meeting (complete + ended room)
    expect(isRecordingInProgress({ complete: true, ended_at: "2026-11-10T11:50:00Z", room: { state: "ended" } }, null, undefined, now)).toBe(false);
    // Extension-written recording: complete=true without ended_at is finished
    expect(isRecordingInProgress({ complete: true, started_at: "2026-11-10T11:30:00Z" }, null, undefined, now)).toBe(false);
    // Stopped or trimmed recording is finished
    expect(isRecordingInProgress({ complete: false, stopped_at: "2026-11-10T11:55:00Z", updated: "2026-11-10T11:55:00Z" }, null, undefined, now)).toBe(false);
    expect(isRecordingInProgress({ complete: false, trimmed_at: "2026-11-10T11:55:00Z", updated: "2026-11-10T11:55:00Z" }, null, undefined, now)).toBe(false);
    // Abandoned incomplete recording older than 12 hours stays deletable
    const oldTs = new Date(now - RECORDING_STALE_MS - 60_000).toISOString();
    expect(isRecordingInProgress({ complete: false, started_at: oldTs, updated: oldTs }, null, undefined, now)).toBe(false);
    // Hub recording module switched off: paused, not actively recording
    expect(isRecordingInProgress({ complete: false, started_at: "2026-11-10T11:55:00Z" }, null, "module_off", now)).toBe(false);
  });

  it("parses active recording ids from ?now=1 and falls back to legacy { recordings }", () => {
    const modern = parseActiveRecordingIds({ now: [{ id: "AAA-1" }, { id: "bbb-2" }] }, now);
    expect([...modern]).toEqual(["aaa-1", "bbb-2"]);

    const legacy = parseActiveRecordingIds(
      {
        recordings: [
          { id: "rec-live", complete: false, kind: "meeting", started_at: "2026-11-10T11:50:00Z" },
          { id: "rec-done", complete: true, kind: "meeting", started_at: "2026-11-10T11:50:00Z" },
          { id: "rec-day", complete: false, kind: "day", started_at: "2026-11-10T11:50:00Z" },
          { id: "rec-trimmed", complete: false, kind: "meeting", trimmed_at: "2026-11-10T11:55:00Z", started_at: "2026-11-10T11:50:00Z" },
          { id: "rec-stale", complete: false, kind: "meeting", started_at: new Date(now - RECORDING_STALE_MS - 1_000).toISOString() },
        ],
      },
      now,
    );
    expect([...legacy]).toEqual(["rec-live"]);
  });
});

describe("deleting recordings from the Knowledge meetings list", () => {
  it("offers Delete menu on finished phone/bot meetings and notes, but excludes all-day, active, and imported rows", async () => {
    await renderMeetingsList();

    // Eligible rows carry aria-haspopup="menu" and open the Delete menu on context menu or Shift+F10
    expect(row("Sprint planning")!.getAttribute("aria-haspopup")).toBe("menu");
    expect(row("Bot standup")!.getAttribute("aria-haspopup")).toBe("menu");
    expect(row("Quick voice note")!.getAttribute("aria-haspopup")).toBe("menu");

    // Excluded rows carry no menu
    expect(row("All-day log")!.getAttribute("aria-haspopup")).toBeNull();
    expect(row("Live sync")!.getAttribute("aria-haspopup")).toBeNull();
    expect(row("Imported calendar notes")!.getAttribute("aria-haspopup")).toBeNull();

    // Keyboard Shift+F10 works on finished Feishu meeting bot recording
    await act(async () => {
      row("Bot standup")!.dispatchEvent(new KeyboardEvent("keydown", { key: "F10", shiftKey: true, bubbles: true }));
    });
    expect(menuItem(t("knowledge-kblist.delete"))).toBeTruthy();

    // Right-clicking all-day or active recording opens no Delete menu
    await act(async () => {
      document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    });
    await act(async () => {
      row("All-day log")!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true }));
    });
    expect(menuItem(t("knowledge-kblist.delete"))).toBeUndefined();
    await act(async () => {
      row("Live sync")!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true }));
    });
    expect(menuItem(t("knowledge-kblist.delete"))).toBeUndefined();
  });

  it("cancels cleanly from the confirmation dialog without hiding the row or sending DELETE", async () => {
    await renderMeetingsList();
    await act(async () => {
      row("Sprint planning")!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true }));
    });
    await act(async () => menuItem(t("knowledge-kblist.delete"))!.click());
    expect(document.body.textContent).toContain(t("knowledge-kblist.delete_recording_title"));
    await act(async () => dialogButton(t("common.cancel"))!.click());
    expect(row("Sprint planning")).toBeTruthy();
    expect(deleteCalls()).toEqual([]);
  });

  it("hides immediately, allows Undo within 10s without sending DELETE, and commits after 10s", async () => {
    vi.useFakeTimers();
    await renderMeetingsList();
    searches.set(searchKey("sprint"), searchResults);

    // Confirm delete -> hidden immediately, toast shown, zero DELETE sent yet
    await openContextMenuAndConfirm("Sprint planning");
    expect(row("Sprint planning")).toBeUndefined();
    expect(row("Bot standup")).toBeTruthy();
    expect(document.body.textContent).toContain(t("knowledge-kblist.deleted", { name: "Sprint planning" }));
    expect(deleteCalls()).toEqual([]);

    // Undo within the 10s window -> restored, zero DELETE ever sent
    await act(async () => activeToastButton(t("knowledge-kblist.undo"), "Sprint planning")!.click());
    await flushMicrotasks();
    expect(row("Sprint planning")).toBeTruthy();
    expect(document.body.textContent).toContain(t("knowledge-kblist.restored", { name: "Sprint planning" }));

    await act(async () => {
      vi.advanceTimersByTime(RECORDING_DELETE_UNDO_MS + 5_000);
    });
    await flushMicrotasks();
    expect(deleteCalls()).toEqual([]);

    // Delete again and let the 10s window expire -> DELETE sent and caches purged
    await openContextMenuAndConfirm("Sprint planning");
    expect(row("Sprint planning")).toBeUndefined();
    expect(deleteCalls()).toEqual([]);

    await act(async () => {
      vi.advanceTimersByTime(RECORDING_DELETE_UNDO_MS - 1);
    });
    expect(deleteCalls()).toEqual([]);

    await act(async () => {
      vi.advanceTimersByTime(1);
    });
    await flushMicrotasks();

    expect(deleteCalls().map((c) => c.path)).toEqual([`/kb/recordings/${PHONE_ID}`]);
    expect(row("Sprint planning")).toBeUndefined();
    expect(known("recordings", PHONE_ID)).toBeUndefined();
    expect(lists.get(listKey("meetings"))?.items?.some((x) => x.id === PHONE_ID)).toBe(false);
    expect(searches.get(searchKey("sprint"))).toBeUndefined();
  });

  it("treats {\"deleted\": false} (already absent on the hub) as success without error toast", async () => {
    vi.useFakeTimers();
    deleteHandler = () => json({ deleted: false });
    await renderMeetingsList();
    await openContextMenuAndConfirm("Bot standup");

    await act(async () => {
      vi.advanceTimersByTime(RECORDING_DELETE_UNDO_MS);
    });
    await flushMicrotasks();

    expect(deleteCalls().map((c) => c.path)).toEqual([`/kb/recordings/${BOT_ID}`]);
    expect(row("Bot standup")).toBeUndefined();
    expect(document.body.textContent).not.toContain(t("knowledge-kblist.delete_failed", { error: "" }));
  });

  it("keeps multiple pending deletes independent so undoing one still commits the other", async () => {
    vi.useFakeTimers();
    await renderMeetingsList();

    // Delete A at t=0
    await openContextMenuAndConfirm("Sprint planning");
    expect(row("Sprint planning")).toBeUndefined();

    // Delete B at t=4s
    await act(async () => {
      vi.advanceTimersByTime(4_000);
    });
    await openContextMenuAndConfirm("Bot standup");
    expect(row("Bot standup")).toBeUndefined();

    // Undo only A at t=6s
    await act(async () => {
      vi.advanceTimersByTime(2_000);
    });
    const undoA = activeToastButton(t("knowledge-kblist.undo"), "Sprint planning");
    expect(undoA).toBeTruthy();
    await act(async () => undoA!.click());
    await flushMicrotasks();

    expect(row("Sprint planning")).toBeTruthy();
    expect(row("Bot standup")).toBeUndefined();

    // At t=11s (past A's original 10s deadline, before B's 14s deadline): neither deleted
    await act(async () => {
      vi.advanceTimersByTime(5_000);
    });
    await flushMicrotasks();
    expect(deleteCalls()).toEqual([]);

    // At t=14s (B's 10s deadline): only B is deleted
    await act(async () => {
      vi.advanceTimersByTime(3_000);
    });
    await flushMicrotasks();
    expect(deleteCalls().map((c) => c.path)).toEqual([`/kb/recordings/${BOT_ID}`]);
    expect(row("Sprint planning")).toBeTruthy();
    expect(row("Bot standup")).toBeUndefined();
  });

  it("flushes pending deletes immediately with keepalive on pagehide", async () => {
    vi.useFakeTimers();
    await renderMeetingsList();
    await openContextMenuAndConfirm("Sprint planning");
    expect(deleteCalls()).toEqual([]);

    await act(async () => {
      window.dispatchEvent(new Event("pagehide"));
    });
    await flushMicrotasks();

    expect(deleteCalls()).toHaveLength(1);
    expect(deleteCalls()[0]).toMatchObject({ method: "DELETE", path: `/kb/recordings/${PHONE_ID}`, keepalive: true });
    // Undo toast dismissed once flushed (marked closing immediately and removed after exit)
    expect(activeToastButton(t("knowledge-kblist.undo"), "Sprint planning")).toBeUndefined();
  });

  it("flushes pending deletes with keepalive on visibilitychange (hidden) and does not duplicate on pagehide", async () => {
    vi.useFakeTimers();
    await renderMeetingsList();
    await openContextMenuAndConfirm("Bot standup");

    setVisibilityState("hidden");
    await act(async () => {
      document.dispatchEvent(new Event("visibilitychange"));
      window.dispatchEvent(new Event("pagehide"));
    });
    await flushMicrotasks();

    expect(deleteCalls()).toHaveLength(1);
    expect(deleteCalls()[0]).toMatchObject({ method: "DELETE", path: `/kb/recordings/${BOT_ID}`, keepalive: true });
  });

  it("pins the assistant manager scope captured at confirmation even if the user switches assistants during Undo", async () => {
    vi.useFakeTimers();
    await renderMeetingsList();
    await openContextMenuAndConfirm("Sprint planning");

    // Switch to another assistant before the 10s timer fires
    chooseManager("work-assistant");

    await act(async () => {
      vi.advanceTimersByTime(RECORDING_DELETE_UNDO_MS);
    });
    await flushMicrotasks();

    expect(deleteCalls()).toHaveLength(1);
    expect(deleteCalls()[0]!.headers.get(MANAGER_HEADER)).toBeNull();
  });

  it.each([
    ["403 kb_read_only", () => json({ code: "kb_read_only", error: "knowledge base is read-only" }, 403), () => t("lib-api.knowledge_read_only")],
    ["500 internal error", () => json({ error: "disk failure" }, 500), () => "HTTP 500: disk failure"],
    ["network failure", () => Promise.reject(new TypeError("Failed to fetch")), () => t("lib-api.cant_reach_hub")],
  ])("restores the row and shows a clear error toast on %s", async (_label, respond, expectedDetail) => {
    vi.useFakeTimers();
    deleteHandler = () => respond();
    await renderMeetingsList();
    await openContextMenuAndConfirm("Sprint planning");
    expect(row("Sprint planning")).toBeUndefined();

    await act(async () => {
      vi.advanceTimersByTime(RECORDING_DELETE_UNDO_MS);
    });
    await flushMicrotasks();

    expect(row("Sprint planning")).toBeTruthy();
    const toastText = activeToasts().map((el) => el.textContent ?? "").join(" ");
    expect(toastText).toContain(expectedDetail());
  });

  it("hides a pending-delete recording from search results and restores it on Undo", async () => {
    vi.useFakeTimers();
    await renderMeetingsList();

    // Type a search query and let the 300ms debounce run
    const input = host.querySelector<HTMLInputElement>("input")!;
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      setter.call(input, "sprint");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => {
      vi.advanceTimersByTime(350);
    });
    await flushMicrotasks();
    expect(row("Sprint planning")).toBeTruthy();

    // Schedule delete (e.g. from detail pane while search results stay mounted)
    await act(async () => {
      scheduleRecordingDelete({ entry: recordings[0]! });
    });
    await flushMicrotasks();
    expect(row("Sprint planning")).toBeUndefined();
    expect(row("Bot standup")).toBeTruthy();

    // Undo restores it immediately in search results
    await act(async () => activeToastButton(t("knowledge-kblist.undo"), "Sprint planning")!.click());
    await flushMicrotasks();
    expect(row("Sprint planning")).toBeTruthy();
  });

  it("keeps the underlying imported meeting when deleting a merged recording", async () => {
    vi.useFakeTimers();
    const sharedDate = "2026-11-10T09:00:00Z";
    meetings = [importedMeeting("imp-merged", "Quarterly review", { updated: sharedDate })];
    recordings = [recEntry({ id: MERGED_ID, name: "Quarterly review", meeting_id: "imp-merged", updated: sharedDate, extra: "phone" })];
    await renderMeetingsList();

    // Merged row is the recording carrying .imported
    expect(row("Quarterly review")!.getAttribute("href")).toBe(`/kb/recordings/${MERGED_ID}`);
    await openContextMenuAndConfirm("Quarterly review");
    expect(row("Quarterly review")).toBeUndefined();

    await act(async () => {
      vi.advanceTimersByTime(RECORDING_DELETE_UNDO_MS);
    });
    await flushMicrotasks();

    expect(deleteCalls().map((c) => c.path)).toEqual([`/kb/recordings/${MERGED_ID}`]);
    expect(row("Quarterly review")).toBeTruthy();
    expect(row("Quarterly review")!.getAttribute("href")).toBe("/kb/meetings/imp-merged");
  });
});

describe("deleting from the recording detail page and refreshing linked projects", () => {
  async function renderDetail(kind: string, id: string) {
    await act(async () =>
      root.render(
        <>
          <EntryDetail kind={kind} id={id} reloadKey={0} onToggleSidebar={() => {}} onBack={() => {}} onOpen={() => {}} onSaved={() => {}} />
          <Toasts />
        </>,
      ),
    );
    await flushMicrotasks();
  }

  it("shows Delete on finished phone and Feishu bot recording details, confirms, navigates to meetings list, and commits after 10s", async () => {
    vi.useFakeTimers();
    window.history.replaceState({}, "", `/kb/recordings/${BOT_ID}`);
    await renderDetail("recordings", BOT_ID);

    const delBtn = host.querySelector<HTMLButtonElement>('[data-testid="recording-delete"]');
    expect(delBtn).toBeTruthy();
    expect(delBtn!.textContent?.trim()).toBe(t("knowledge-kblist.delete"));

    await act(async () => delBtn!.click());
    expect(document.body.textContent).toContain(t("knowledge-kblist.delete_recording_title"));
    expect(document.body.textContent).toContain(t("knowledge-kblist.delete_recording_confirm", { name: "Bot standup" }));
    expect(deleteCalls()).toEqual([]);

    await act(async () => dialogButton(t("knowledge-kblist.delete"))!.click());
    await flushMicrotasks();

    // Navigated back to meetings list immediately; Undo toast shown; DELETE delayed
    expect(window.location.pathname).toBe("/kb/meetings");
    expect(document.body.textContent).toContain(t("knowledge-kblist.deleted", { name: "Bot standup" }));
    expect(deleteCalls()).toEqual([]);

    await act(async () => {
      vi.advanceTimersByTime(RECORDING_DELETE_UNDO_MS);
    });
    await flushMicrotasks();
    expect(deleteCalls().map((c) => c.path)).toEqual([`/kb/recordings/${BOT_ID}`]);
  });

  it("hides Delete on all-day, in-progress, and live-running recording details", async () => {
    await renderDetail("recordings", DAY_ID);
    expect(host.querySelector('[data-testid="recording-delete"]')).toBeNull();

    await renderDetail("recordings", ACTIVE_ID);
    expect(host.querySelector('[data-testid="recording-delete"]')).toBeNull();

    // Live state reported from RecordingDetail hides Delete immediately even if meta looked finished
    function LiveProbe({ running }: { running: boolean }) {
      useLiveRecordingRunning("", PHONE_ID, running);
      return <EntryDetail kind="recordings" id={PHONE_ID} reloadKey={0} onToggleSidebar={() => {}} onBack={() => {}} onOpen={() => {}} onSaved={() => {}} />;
    }
    await act(async () => root.render(<LiveProbe running={true} />));
    await flushMicrotasks();
    expect(host.querySelector('[data-testid="recording-delete"]')).toBeNull();

    await act(async () => root.render(<LiveProbe running={false} />));
    await flushMicrotasks();
    expect(host.querySelector('[data-testid="recording-delete"]')).toBeTruthy();
  });

  it("hides a pending-delete recording on a Project page immediately, restores on Undo, and reloads the Project on commit", async () => {
    vi.useFakeTimers();
    remember([recordings[0]!]);
    await renderDetail("projects", "alpha");
    expect(host.textContent).toContain("Sprint planning");
    expect(host.textContent).toContain("Ada");

    // Pending delete hides the linked recording from Relationships right away
    await act(async () => {
      scheduleRecordingDelete({ entry: recordings[0]! });
    });
    await flushMicrotasks();
    expect(host.textContent).not.toContain("Sprint planning");
    expect(host.textContent).toContain("Ada");

    // Undo restores the link immediately
    await act(async () => activeToastButton(t("knowledge-kblist.undo"), "Sprint planning")!.click());
    await flushMicrotasks();
    expect(host.textContent).toContain("Sprint planning");
    dropToastsSaying(t("knowledge-kblist.restored", { name: "Sprint planning" }));

    // Re-delete and let commit finish -> hub DELETE sent, Project refetched without the recording
    const projectReadsBefore = calls.filter((c) => c.method === "GET" && c.path === "/kb/projects/alpha").length;
    await act(async () => {
      scheduleRecordingDelete({ entry: recordings[0]! });
    });
    await act(async () => {
      vi.advanceTimersByTime(RECORDING_DELETE_UNDO_MS);
    });
    await flushMicrotasks();

    const projectReadsAfter = calls.filter((c) => c.method === "GET" && c.path === "/kb/projects/alpha").length;
    expect(deleteCalls().map((c) => c.path)).toEqual([`/kb/recordings/${PHONE_ID}`]);
    expect(projectReadsAfter).toBe(projectReadsBefore + 1);
    expect(host.textContent).not.toContain("Sprint planning");
    expect(host.textContent).toContain("Ada");
  });
});
