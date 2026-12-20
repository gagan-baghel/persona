// @vitest-environment jsdom
// The online meetings card's writes when answers come back in another order than they were sent (meeting-join.ts):
// two booking cancels answered out of order never bring back the one answered first; a booking made while a cancel
// is out stays, whether its read of the bookings answers before or after the cancel; a slow first read of the
// bookings never brings back one the hub said was gone; a read of a waiting join that comes back while its cancel
// is out never frees Cancel for a second one; and a read of the join answered after the card left waiting (a cancel
// answered joined, or a newer read answered joined or failed) never brings the wait back.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../../lib/api";
import type { MeetingBooking, MeetingOccurrence } from "../../../lib/meetings-wire";
import { getState } from "../../../lib/store";

type Route = (body: Record<string, unknown> | undefined) => unknown;
type Call = { method: string; path: string; body?: Record<string, unknown> };
const hub = vi.hoisted(() => ({ routes: new Map<string, Route>(), calls: [] as Call[] }));
const toasts = vi.hoisted(() => [] as string[]);

vi.mock("../../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../../lib/api")>()),
  api: vi.fn(async (full: string, init?: { method?: string; json?: Record<string, unknown> }) => {
    const method = init?.method ?? "GET";
    const [path] = full.split("?");
    hub.calls.push({ method, path, body: init?.json });
    const route = hub.routes.get(`${method} ${path}`);
    if (route) {
      const out = await route(init?.json);
      if (out instanceof Error) throw out;
      return out;
    }
    if (path === "/assistant") return { meeting_transcription_ready: true };
    if (path === "/extensions/-/speech-setup") throw new Error("404");
    if (path === "/kb/recordings") return { items: [] };
    if (path === "/recordings") return { now: [] };
    return {};
  }),
}));

vi.mock("../../../lib/ui-placements-client", async (orig) => {
  const real = await orig<typeof import("../../../lib/ui-placements-client")>();
  const wire = await import("../../../lib/ui-placements-wire");
  const sheet: import("../../../lib/ui-placements-client").PublicPlacements = {
    layout: {
      owner: { kind: "hub_public", hub_scope: "test", manager_id: wire.uIPlacementManagerID("owner") },
      revision: wire.uIPlacementRevision("one"),
      baseline: [],
      overrides: [],
    },
    recommendation: { digest: "test", baseline: [] },
    effective: (["web:regular", "web:compact"] as const).map((scope) => ({
      scope: wire.uIPlacementScope(scope),
      region_id: wire.uIPlacementRegionID("core/media.online-meetings"),
      entries: [{
        id: wire.uIPlacementID("module/recording/online-meetings"),
        visibility: "pinned",
        binding: { hosts: ["web"] },
      }],
    })),
  };
  return { ...real, usePublicUIPlacements: () => sheet };
});

vi.mock("../../../ui/atoms", async (orig) => ({
  ...(await orig<typeof import("../../../ui/atoms")>()),
  toast: (text: string) => void toasts.push(text),
}));

const { MeetingsPage } = await import("./MeetingsPage");
const { resetMeetingsForTest, WAITING_POLL_MS } = await import("./meeting-join");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const at = (mins: number) => new Date(Date.now() + mins * 60_000).toISOString();

function deferred<T>() {
  let resolve!: (v: T) => void;
  let reject!: (err: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

const mkBooking = (id: string, title: string, eventId: string, mins: number): MeetingBooking => ({
  id: id as never,
  provider: "feishu" as never,
  repeat: "once",
  source: "owner",
  title,
  created_at: at(-60),
  next: { event_id: eventId as never, start: at(mins), end: at(mins + 30) },
});

const LIVE_EVENT = (): MeetingOccurrence => ({
  provider: "feishu" as never,
  event_id: "ev_live" as never,
  title: "Weekly Sync",
  start: at(-10),
  end: at(50),
  in_progress: true,
});

const OTHER_LIVE = (): MeetingOccurrence => ({
  provider: "feishu" as never,
  event_id: "ev_other" as never,
  title: "Design Triage",
  start: at(-5),
  end: at(55),
  in_progress: true,
});

let host: HTMLDivElement;
let root: Root;

const q = <T extends Element = HTMLElement>(sel: string) => document.querySelector(sel) as T | null;
const qa = (sel: string) => [...document.querySelectorAll(sel)] as HTMLElement[];
const flush = () => act(async () => {});

beforeEach(() => {
  localStorage.clear();
  hub.routes.clear();
  hub.calls = [];
  toasts.length = 0;
  Object.defineProperty(document, "visibilityState", { configurable: true, value: "visible" });
  Object.assign(getState(), { features: ["meetings_join"] });
  resetMeetingsForTest();
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  vi.useRealTimers();
  act(() => root.unmount());
  host.remove();
  Object.assign(getState(), { features: [] });
});

describe("writes answered in another order than they were sent", () => {
  it("never brings back the booking whose cancel was answered first when two cancels are answered out of order", async () => {
    const bkA = mkBooking("bk_A", "Alpha Sync", "ev_A", 120);
    const bkB = mkBooking("bk_B", "Beta Sync", "ev_B", 180);
    const delA = deferred<unknown>();
    const delB = deferred<unknown>();
    const serverBookings = new Map<string, MeetingBooking>([["bk_A", bkA], ["bk_B", bkB]]);

    hub.routes.set("GET /meetings/upcoming", () => ({
      providers: [{ provider: "feishu", calendar: "ready" }],
      events: [],
      until: at(14 * 24 * 60),
    }));
    hub.routes.set("GET /meetings/bookings", () => ({ bookings: [...serverBookings.values()] }));
    hub.routes.set("DELETE /meetings/bookings/bk_A", () => {
      serverBookings.delete("bk_A");
      return delA.promise;
    });
    hub.routes.set("DELETE /meetings/bookings/bk_B", () => {
      serverBookings.delete("bk_B");
      return delB.promise;
    });

    await act(async () => root.render(<MeetingsPage />));
    await flush();
    await flush();
    await act(async () => q<HTMLElement>('[data-testid="meetings-tab-booked"]')!.click());
    expect(qa('[data-testid="booking-row"]')).toHaveLength(2);

    // Owner cancels bk_A (server processes first -> response payload has [bkB]), then cancels bk_B (payload [])
    await act(async () => q<HTMLButtonElement>('[data-testid="booking-row"][data-booking="bk_A"] [data-testid="booking-cancel"]')!.click());
    await act(async () => q<HTMLButtonElement>('[data-testid="booking-row"][data-booking="bk_B"] [data-testid="booking-cancel"]')!.click());

    // DELETE bk_B response arrives FIRST: []
    await act(async () => delB.resolve({ bookings: [] }));
    await flush();
    expect(qa('[data-testid="booking-row"]')).toHaveLength(0);

    // Delayed DELETE bk_A response arrives SECOND with earlier server snapshot [bkB]!
    await act(async () => delA.resolve({ bookings: [bkB] }));
    await flush();
    await flush();

    // bk_B was already cancelled and MUST NOT be revived!
    expect(qa('[data-testid="booking-row"]')).toHaveLength(0);
  });

  it("keeps a booking made while a cancel was out when its read of the bookings answers before the cancel", async () => {
    const bkA = mkBooking("bk_A", "Alpha Sync", "ev_A", 120);
    const bkC = mkBooking("bk_C", "Gamma Review", "ev_C", 240);
    const delA = deferred<unknown>();
    const serverBookings = new Map<string, MeetingBooking>([["bk_A", bkA]]);

    const evA: MeetingOccurrence = {
      provider: "feishu" as never,
      event_id: "ev_A" as never,
      title: "Alpha Sync",
      start: at(120),
      end: at(150),
      booking_id: "bk_A" as never,
      booking_repeat: "once",
    };
    const evC: MeetingOccurrence = {
      provider: "feishu" as never,
      event_id: "ev_C" as never,
      title: "Gamma Review",
      start: at(240),
      end: at(270),
    };

    hub.routes.set("GET /meetings/upcoming", () => ({
      providers: [{ provider: "feishu", calendar: "ready" }],
      events: [evA, evC],
      until: at(14 * 24 * 60),
    }));
    hub.routes.set("GET /meetings/bookings", () => ({ bookings: [...serverBookings.values()] }));
    hub.routes.set("DELETE /meetings/bookings/bk_A", () => {
      serverBookings.delete("bk_A");
      return delA.promise;
    });
    hub.routes.set("POST /meetings/bookings", () => {
      serverBookings.set("bk_C", bkC);
      return bkC;
    });

    await act(async () => root.render(<MeetingsPage />));
    await flush();
    await flush();

    // Start cancel of bk_A from Upcoming -> Manage
    await act(async () => q<HTMLElement>('[data-testid="meeting-row"][data-event="ev_A"] [data-testid="meeting-row-manage"]')!.click());
    await act(async () => q<HTMLElement>('[role="menuitem"]')!.click());

    // While DELETE bk_A response is in transit, owner books ev_C (POST + GET /bookings both finish -> [bkC])
    await act(async () => q<HTMLButtonElement>('[data-testid="meeting-row"][data-event="ev_C"] [data-testid="meeting-row-book"]')!.click());
    await flush();
    await flush();

    // Now delayed DELETE bk_A response { bookings: [] } arrives!
    await act(async () => delA.resolve({ bookings: [] }));
    await flush();
    await flush();

    // Switch to Booked tab: newly booked bk_C MUST NOT have been wiped out!
    await act(async () => q<HTMLElement>('[data-testid="meetings-tab-booked"]')!.click());
    expect(qa('[data-testid="booking-row"]').map((el) => el.getAttribute("data-booking"))).toEqual(["bk_C"]);
  });

  it("keeps a booking made while a cancel was out when its read of the bookings answers after the cancel", async () => {
    const bkA = mkBooking("bk_A", "Alpha Sync", "ev_A", 120);
    const bkC = mkBooking("bk_C", "Gamma Review", "ev_C", 240);
    const delA = deferred<unknown>();
    const freshGetAfterBook = deferred<unknown>();
    const serverBookings = new Map<string, MeetingBooking>([["bk_A", bkA]]);
    let getCount = 0;

    const evA: MeetingOccurrence = {
      provider: "feishu" as never,
      event_id: "ev_A" as never,
      title: "Alpha Sync",
      start: at(120),
      end: at(150),
      booking_id: "bk_A" as never,
      booking_repeat: "once",
    };
    const evC: MeetingOccurrence = {
      provider: "feishu" as never,
      event_id: "ev_C" as never,
      title: "Gamma Review",
      start: at(240),
      end: at(270),
    };

    hub.routes.set("GET /meetings/upcoming", () => ({
      providers: [{ provider: "feishu", calendar: "ready" }],
      events: [evA, evC],
      until: at(14 * 24 * 60),
    }));
    hub.routes.set("GET /meetings/bookings", () => {
      getCount++;
      if (getCount === 1) return { bookings: [...serverBookings.values()] };
      if (getCount === 2) return freshGetAfterBook.promise; // started by book(ev_C)
      return { bookings: [...serverBookings.values()] };
    });
    hub.routes.set("DELETE /meetings/bookings/bk_A", () => {
      serverBookings.delete("bk_A");
      return delA.promise;
    });
    hub.routes.set("POST /meetings/bookings", () => {
      serverBookings.set("bk_C", bkC);
      return bkC;
    });

    await act(async () => root.render(<MeetingsPage />));
    await flush();
    await flush();

    // 1. Cancel bk_A (DELETE in flight, will answer with pre-book snapshot [])
    await act(async () => q<HTMLElement>('[data-testid="meeting-row"][data-event="ev_A"] [data-testid="meeting-row-manage"]')!.click());
    await act(async () => q<HTMLElement>('[role="menuitem"]')!.click());

    // 2. Book ev_C (POST finishes, starts fresh GET /bookings #2 which is still in flight)
    await act(async () => q<HTMLButtonElement>('[data-testid="meeting-row"][data-event="ev_C"] [data-testid="meeting-row-book"]')!.click());
    await flush();
    expect(getCount).toBe(2);

    // 3. Delayed DELETE bk_A resolves FIRST with { bookings: [] }
    await act(async () => delA.resolve({ bookings: [] }));
    await flush();

    // 4. Fresh GET /bookings #2 (sent AFTER POST bk_C) resolves SECOND with { bookings: [bkC] }
    await act(async () => freshGetAfterBook.resolve({ bookings: [bkC] }));
    await flush();
    await flush();

    // Switch to Booked tab: bk_C MUST appear (fresh read must not be dropped by older DELETE)
    await act(async () => q<HTMLElement>('[data-testid="meetings-tab-booked"]')!.click());
    expect(qa('[data-testid="booking-row"]').map((el) => el.getAttribute("data-booking"))).toEqual(["bk_C"]);
  });

  it("drops a slow first read of the bookings when the hub says the cancelled booking is gone", async () => {
    const bkA = mkBooking("bk_A", "Alpha Sync", "ev_A", 120);
    const slowInitial = deferred<unknown>();
    let getCount = 0;

    hub.routes.set("GET /meetings/upcoming", () => ({
      providers: [{ provider: "feishu", calendar: "ready" }],
      events: [{
        provider: "feishu",
        event_id: "ev_A",
        title: "Alpha Sync",
        start: at(120),
        end: at(150),
        booking_id: "bk_A",
        booking_repeat: "once",
      }],
      until: at(14 * 24 * 60),
    }));
    hub.routes.set("GET /meetings/bookings", () => {
      getCount++;
      if (getCount === 1) return slowInitial.promise;
      return { bookings: [] };
    });
    hub.routes.set("DELETE /meetings/bookings/bk_A", () => new ApiError(404, "gone", { error: "gone", code: "not_found" }));

    await act(async () => root.render(<MeetingsPage />));
    await flush();
    await flush();

    await act(async () => q<HTMLElement>('[data-testid="meeting-row"][data-event="ev_A"] [data-testid="meeting-row-manage"]')!.click());
    await act(async () => q<HTMLElement>('[role="menuitem"]')!.click());
    await flush();
    await flush();

    // Slow initial read arrives late with [bkA] -> must be dropped
    await act(async () => slowInitial.resolve({ bookings: [bkA] }));
    await flush();

    await act(async () => q<HTMLElement>('[data-testid="meetings-tab-booked"]')!.click());
    expect(qa('[data-testid="booking-row"]')).toHaveLength(0);
  });

  it("keeps Cancel busy and sends one cancel when a read of the waiting join answers while the cancel is out", async () => {
    vi.useFakeTimers();
    const pollDef = deferred<unknown>();
    const deleteDef = deferred<unknown>();
    const live: MeetingOccurrence = {
      provider: "feishu" as never,
      event_id: "ev_live" as never,
      title: "Live Call",
      start: at(-10),
      end: at(50),
      in_progress: true,
    };
    hub.routes.set("GET /meetings/upcoming", () => ({
      providers: [{ provider: "feishu", calendar: "ready" }],
      events: [live],
      until: at(14 * 24 * 60),
    }));
    hub.routes.set("GET /meetings/bookings", () => ({ bookings: [] }));
    hub.routes.set("POST /meetings/join", () => ({
      provider: "feishu",
      join_id: "j_wait",
      state: "waiting",
    }));
    hub.routes.set("GET /meetings/joins/j_wait", () => pollDef.promise);
    hub.routes.set("DELETE /meetings/joins/j_wait", () => deleteDef.promise);

    await act(async () => root.render(<MeetingsPage />));
    await flush();
    await flush();

    // Enter waiting phase
    await act(async () => q<HTMLButtonElement>('[data-testid="meeting-row-join"]')!.click());
    await flush();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("waiting");

    // Advance fake timer to start periodic pollJoin() (GET /meetings/joins/j_wait is now IN FLIGHT)
    await act(async () => {
      vi.advanceTimersByTime(WAITING_POLL_MS);
    });
    expect(hub.calls.filter((c) => c.method === "GET" && c.path === "/meetings/joins/j_wait")).toHaveLength(1);

    // Owner clicks Cancel while pollJoin() is in flight -> DELETE #1 starts, button becomes disabled/busy
    await act(async () => q<HTMLButtonElement>('[data-testid="meeting-join-cancel"]')!.click());
    expect(hub.calls.filter((c) => c.method === "DELETE" && c.path === "/meetings/joins/j_wait")).toHaveLength(1);
    expect(q<HTMLButtonElement>('[data-testid="meeting-join-cancel"]')!.disabled).toBe(true);

    // Now the stale in-flight pollJoin() resolves with state: "waiting"!
    await act(async () => {
      pollDef.resolve({ provider: "feishu", join_id: "j_wait", state: "waiting" });
      await Promise.resolve();
    });
    await flush();

    // Cancel button MUST stay busy/disabled while DELETE #1 is still in flight, and clicking it
    // MUST NOT send a second DELETE!
    const cancelBtn = q<HTMLButtonElement>('[data-testid="meeting-join-cancel"]')!;
    const stayedDisabled = cancelBtn.disabled;
    await act(async () => cancelBtn.click());
    const deletes = hub.calls.filter((c) => c.method === "DELETE" && c.path === "/meetings/joins/j_wait");

    // Clean up pending promise
    await act(async () => {
      deleteDef.resolve({ provider: "feishu", join_id: "j_wait", state: "cancelled" });
      await Promise.resolve();
    });
    await flush();

    expect({ stayedDisabled, deleteCount: deletes.length }).toEqual({ stayedDisabled: true, deleteCount: 1 });
  });

  it("keeps the joined card and sends one cancel when a read of the join sent before a cancel answered joined comes back waiting", async () => {
    vi.useFakeTimers();
    const pollDef = deferred<unknown>();
    const deleteDef = deferred<unknown>();
    let liveJoined = false;

    hub.routes.set("GET /meetings/upcoming", () => ({
      providers: [{ provider: "feishu", calendar: "ready" }],
      events: [{ ...LIVE_EVENT(), ...(liveJoined ? { join_state: "joined" } : {}) }],
      until: at(14 * 24 * 60),
    }));
    hub.routes.set("GET /meetings/bookings", () => ({ bookings: [] }));
    hub.routes.set("POST /meetings/join", () => ({
      provider: "feishu",
      join_id: "j_wait",
      state: "waiting",
    }));
    hub.routes.set("GET /meetings/joins/j_wait", () => pollDef.promise);
    hub.routes.set("DELETE /meetings/joins/j_wait", () => {
      liveJoined = true;
      return deleteDef.promise;
    });

    await act(async () => root.render(<MeetingsPage />));
    await flush();
    await flush();

    // Enter waiting phase
    await act(async () => q<HTMLButtonElement>('[data-testid="meeting-row-join"]')!.click());
    await flush();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("waiting");

    // Advance timer -> pollJoin() #1 is now in flight (will return earlier "waiting" snapshot)
    await act(async () => {
      vi.advanceTimersByTime(WAITING_POLL_MS);
    });
    expect(hub.calls.filter((c) => c.method === "GET" && c.path === "/meetings/joins/j_wait")).toHaveLength(1);

    // Owner clicks Cancel -> DELETE #1 starts
    await act(async () => q<HTMLButtonElement>('[data-testid="meeting-join-cancel"]')!.click());
    expect(hub.calls.filter((c) => c.method === "DELETE" && c.path === "/meetings/joins/j_wait")).toHaveLength(1);

    // DELETE #1 resolves FIRST with "joined" (late cancel: assistant already entered meeting!)
    await act(async () => {
      deleteDef.resolve({
        provider: "feishu",
        join_id: "j_wait",
        state: "joined",
        recording_id: "rec_late_1",
      });
      await Promise.resolve();
    });
    await flush();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("joined");
    expect(q('[data-testid="meeting-join-open"]')).not.toBeNull();
    expect(localStorage.getItem("persona.meetings.join")).toBeNull();

    // Now delayed pollJoin() #1 resolves with earlier { state: "waiting" }!
    await act(async () => {
      pollDef.resolve({ provider: "feishu", join_id: "j_wait", state: "waiting" });
      await Promise.resolve();
    });
    await flush();

    // An older answer taken here would bring back waiting: stored again, and Cancel offered for a second DELETE.
    const phaseAfterStalePoll = q('[data-testid="meeting-join"]')?.getAttribute("data-phase");
    const openNotesStillShown = q('[data-testid="meeting-join-open"]') !== null;
    const persistedAgain = localStorage.getItem("persona.meetings.join") !== null;
    const cancelReappeared = q<HTMLButtonElement>('[data-testid="meeting-join-cancel"]');
    if (cancelReappeared) {
      await act(async () => cancelReappeared.click());
    }
    const deleteCount = hub.calls.filter((c) => c.method === "DELETE" && c.path === "/meetings/joins/j_wait").length;

    expect({
      phaseAfterStalePoll,
      openNotesStillShown,
      cancelReappeared: cancelReappeared !== null,
      deleteCount,
      persistedAgain,
    }).toEqual({
      phaseAfterStalePoll: "joined",
      openNotesStillShown: true,
      cancelReappeared: false,
      deleteCount: 1,
      persistedAgain: false,
    });
  });

  it("keeps the passcode card when an older read of the join comes back waiting after a newer one answered failed", async () => {
    vi.useFakeTimers();
    const poll1 = deferred<unknown>();
    const poll2 = deferred<unknown>();
    let pollCalls = 0;

    hub.routes.set("GET /meetings/upcoming", () => ({
      providers: [{ provider: "feishu", calendar: "ready" }],
      events: [LIVE_EVENT(), OTHER_LIVE()],
      until: at(14 * 24 * 60),
    }));
    hub.routes.set("GET /meetings/bookings", () => ({ bookings: [] }));
    hub.routes.set("POST /meetings/join", () => ({
      provider: "feishu",
      join_id: "j_pass",
      state: "waiting",
    }));
    hub.routes.set("GET /meetings/joins/j_pass", () => {
      pollCalls++;
      return pollCalls === 1 ? poll1.promise : poll2.promise;
    });

    await act(async () => root.render(<MeetingsPage />));
    await flush();
    await flush();

    await act(async () => q<HTMLButtonElement>('[data-testid="meeting-row"][data-event="ev_live"] [data-testid="meeting-row-join"]')!.click());
    await flush();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("waiting");

    // Poll #1 via 15s timer (delayed)
    await act(async () => {
      vi.advanceTimersByTime(WAITING_POLL_MS);
    });
    // Poll #2 via visibilitychange (fast, sees failure requiring passcode)
    await act(async () => {
      document.dispatchEvent(new Event("visibilitychange"));
    });
    expect(pollCalls).toBe(2);

    // Poll #2 resolves FIRST with failed + action: "passcode"
    await act(async () => {
      poll2.resolve({
        provider: "feishu",
        join_id: "j_pass",
        state: "failed",
        message: "Passcode required",
        retryable: true,
        action: "passcode",
      });
      await Promise.resolve();
    });
    await flush();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("failed");
    expect(q('[data-testid="meeting-join-passcode"]')).not.toBeNull();
    expect(localStorage.getItem("persona.meetings.join")).toBeNull();

    // Delayed Poll #1 resolves SECOND with stale { state: "waiting" }
    await act(async () => {
      poll1.resolve({ provider: "feishu", join_id: "j_pass", state: "waiting" });
      await Promise.resolve();
    });
    await flush();

    const otherJoinDisabled = q<HTMLButtonElement>('[data-testid="meeting-row"][data-event="ev_other"] [data-testid="meeting-row-join"]')!.disabled;
    expect({
      phase: q('[data-testid="meeting-join"]')?.getAttribute("data-phase"),
      passcodeInputVisible: q('[data-testid="meeting-join-passcode"]') !== null,
      persisted: localStorage.getItem("persona.meetings.join") !== null,
      otherJoinDisabled,
    }).toEqual({
      phase: "failed",
      passcodeInputVisible: true,
      persisted: false,
      otherJoinDisabled: false,
    });
  });

  it("keeps the joined card when an older read of the join comes back 404 after a newer one answered joined", async () => {
    vi.useFakeTimers();
    const poll1 = deferred<unknown>();
    const poll2 = deferred<unknown>();
    let pollCalls = 0;

    hub.routes.set("GET /meetings/upcoming", () => ({
      providers: [{ provider: "feishu", calendar: "ready" }],
      events: [LIVE_EVENT()],
      until: at(14 * 24 * 60),
    }));
    hub.routes.set("GET /meetings/bookings", () => ({ bookings: [] }));
    hub.routes.set("POST /meetings/join", () => ({
      provider: "feishu",
      join_id: "j_done",
      state: "waiting",
    }));
    hub.routes.set("GET /meetings/joins/j_done", () => {
      pollCalls++;
      return pollCalls === 1 ? poll1.promise : poll2.promise;
    });

    await act(async () => root.render(<MeetingsPage />));
    await flush();
    await flush();

    await act(async () => q<HTMLButtonElement>('[data-testid="meeting-row-join"]')!.click());
    await flush();

    await act(async () => {
      vi.advanceTimersByTime(WAITING_POLL_MS);
    });
    await act(async () => {
      document.dispatchEvent(new Event("visibilitychange"));
    });
    expect(pollCalls).toBe(2);

    // Poll #2 resolves FIRST with joined + recording_id
    await act(async () => {
      poll2.resolve({
        provider: "feishu",
        join_id: "j_done",
        state: "joined",
        recording_id: "rec_joined_1",
      });
      await Promise.resolve();
    });
    await flush();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("joined");
    expect(q('[data-testid="meeting-join-open"]')).not.toBeNull();

    // Delayed Poll #1 returns 404 not_found (catch branch of pollJoin)
    await act(async () => {
      poll1.resolve(new ApiError(404, "not found", { code: "not_found", error: "not found" }));
      await Promise.resolve();
    });
    await flush();

    expect({
      cardStillPresent: q('[data-testid="meeting-join"]') !== null,
      phase: q('[data-testid="meeting-join"]')?.getAttribute("data-phase"),
      openNotesVisible: q('[data-testid="meeting-join-open"]') !== null,
    }).toEqual({
      cardStillPresent: true,
      phase: "joined",
      openNotesVisible: true,
    });
  });

  it("drops a 404 for the join while its cancel is out, and frees Cancel when that cancel fails", async () => {
    vi.useFakeTimers();
    const pollDef = deferred<unknown>();
    const del1 = deferred<unknown>();
    let delCalls = 0;

    hub.routes.set("GET /meetings/upcoming", () => ({
      providers: [{ provider: "feishu", calendar: "ready" }],
      events: [LIVE_EVENT()],
      until: at(14 * 24 * 60),
    }));
    hub.routes.set("GET /meetings/bookings", () => ({ bookings: [] }));
    hub.routes.set("POST /meetings/join", () => ({
      provider: "feishu",
      join_id: "j_err",
      state: "waiting",
    }));
    hub.routes.set("GET /meetings/joins/j_err", () => pollDef.promise);
    hub.routes.set("DELETE /meetings/joins/j_err", () => {
      delCalls++;
      if (delCalls === 1) return del1.promise;
      return { provider: "feishu", join_id: "j_err", state: "cancelled" };
    });

    await act(async () => root.render(<MeetingsPage />));
    await flush();
    await flush();

    await act(async () => q<HTMLButtonElement>('[data-testid="meeting-row-join"]')!.click());
    await flush();

    await act(async () => {
      vi.advanceTimersByTime(WAITING_POLL_MS);
    });
    // Start Cancel -> DELETE #1 in flight
    await act(async () => q<HTMLButtonElement>('[data-testid="meeting-join-cancel"]')!.click());
    expect(q<HTMLButtonElement>('[data-testid="meeting-join-cancel"]')!.disabled).toBe(true);

    // Poll rejects with 404 while DELETE #1 is still out -> MUST be dropped by catch-branch stale()
    await act(async () => {
      pollDef.resolve(new ApiError(404, "not found", { code: "not_found", error: "not found" }));
      await Promise.resolve();
    });
    await flush();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("waiting");
    expect(q<HTMLButtonElement>('[data-testid="meeting-join-cancel"]')!.disabled).toBe(true);

    // DELETE #1 fails with transient network error -> Cancel MUST unlock (not stuck busy)
    await act(async () => {
      del1.reject(new Error("timeout"));
      await Promise.resolve();
    });
    await flush();
    const btnAfterFail = q<HTMLButtonElement>('[data-testid="meeting-join-cancel"]')!;
    expect(btnAfterFail.disabled).toBe(false);
    expect(toasts).toHaveLength(1);

    // Retry Cancel succeeds
    await act(async () => btnAfterFail.click());
    await flush();
    expect(q('[data-testid="meeting-join"]')).toBeNull();
    expect(delCalls).toBe(2);
  });

  it("keeps the joined card when the read sent on reload comes back waiting after a cancel answered joined", async () => {
    localStorage.setItem("persona.meetings.join", JSON.stringify({
      request: { provider: "feishu", event_id: "ev_live" },
      title: "Reloaded Sync",
      provider: "feishu",
      join_id: "j_reload",
    }));
    resetMeetingsForTest();

    const mountPoll = deferred<unknown>();
    const delDef = deferred<unknown>();

    hub.routes.set("GET /meetings/upcoming", () => ({
      providers: [{ provider: "feishu", calendar: "ready" }],
      events: [],
      until: at(14 * 24 * 60),
    }));
    hub.routes.set("GET /meetings/bookings", () => ({ bookings: [] }));
    hub.routes.set("GET /meetings/joins/j_reload", () => mountPoll.promise);
    hub.routes.set("DELETE /meetings/joins/j_reload", () => delDef.promise);

    // Mount immediately fires pollJoin() because restored readAt === 0 (> WAITING_POLL_MS ago)
    await act(async () => root.render(<MeetingsPage />));
    await flush();
    expect(hub.calls.filter((c) => c.method === "GET" && c.path === "/meetings/joins/j_reload")).toHaveLength(1);

    // User immediately clicks Cancel -> DELETE #1 returns joined (late cancel)
    await act(async () => q<HTMLButtonElement>('[data-testid="meeting-join-cancel"]')!.click());
    await act(async () => {
      delDef.resolve({
        provider: "feishu",
        join_id: "j_reload",
        state: "joined",
        recording_id: "rec_reload_1",
      });
      await Promise.resolve();
    });
    await flush();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("joined");

    // Mount's immediate pollJoin resolves later with stale { state: "waiting" }
    await act(async () => {
      mountPoll.resolve({ provider: "feishu", join_id: "j_reload", state: "waiting" });
      await Promise.resolve();
    });
    await flush();

    const phase = q('[data-testid="meeting-join"]')?.getAttribute("data-phase");
    const cancelBtn = q<HTMLButtonElement>('[data-testid="meeting-join-cancel"]');
    if (cancelBtn) {
      await act(async () => cancelBtn.click());
    }
    const deletes = hub.calls.filter((c) => c.method === "DELETE" && c.path === "/meetings/joins/j_reload").length;

    expect({ phase, cancelReappeared: cancelBtn !== null, deletes }).toEqual({
      phase: "joined",
      cancelReappeared: false,
      deletes: 1,
    });
  });

  it("keeps a booking whose POST answers after a cancel was answered with the hub's list", async () => {
    const bkA = mkBooking("bk_A", "Alpha", "ev_A", 120);
    const bkC = mkBooking("bk_C", "Gamma", "ev_C", 240);
    const delA = deferred<unknown>();
    const postC = deferred<unknown>();
    const server = new Map<string, MeetingBooking>([["bk_A", bkA]]);

    const evA: MeetingOccurrence = {
      provider: "feishu" as never,
      event_id: "ev_A" as never,
      title: "Alpha",
      start: at(120),
      end: at(150),
      booking_id: "bk_A" as never,
      booking_repeat: "once",
    };
    const evC: MeetingOccurrence = {
      provider: "feishu" as never,
      event_id: "ev_C" as never,
      title: "Gamma",
      start: at(240),
      end: at(270),
    };

    hub.routes.set("GET /meetings/upcoming", () => ({
      providers: [{ provider: "feishu", calendar: "ready" }],
      events: [evA, evC],
      until: at(14 * 24 * 60),
    }));
    hub.routes.set("GET /meetings/bookings", () => ({ bookings: [...server.values()] }));
    hub.routes.set("DELETE /meetings/bookings/bk_A", () => {
      server.delete("bk_A");
      return delA.promise;
    });
    hub.routes.set("POST /meetings/bookings", () => {
      server.set("bk_C", bkC);
      return postC.promise;
    });

    await act(async () => root.render(<MeetingsPage />));
    await flush();
    await flush();

    // Start cancel bk_A and book ev_C while both writes are in flight
    await act(async () => q<HTMLElement>('[data-testid="meeting-row"][data-event="ev_A"] [data-testid="meeting-row-manage"]')!.click());
    await act(async () => q<HTMLElement>('[role="menuitem"]')!.click());
    await act(async () => q<HTMLButtonElement>('[data-testid="meeting-row"][data-event="ev_C"] [data-testid="meeting-row-book"]')!.click());

    // DELETE bk_A resolves FIRST with { bookings: [] } (takes list because POST hasn't triggered readBookings yet)
    await act(async () => delA.resolve({ bookings: [] }));
    await flush();

    // POST bk_C resolves SECOND -> triggers readBookings() -> fetches [bk_C]
    await act(async () => postC.resolve(bkC));
    await flush();
    await flush();

    await act(async () => q<HTMLElement>('[data-testid="meetings-tab-booked"]')!.click());
    expect(qa('[data-testid="booking-row"]').map((el) => el.getAttribute("data-booking"))).toEqual(["bk_C"]);
  });

  it("drops a slow first read of the bookings after a cancel was answered, with a failed cancel in between", async () => {
    const bkA = mkBooking("bk_A", "Alpha", "ev_A", 120);
    const bkB = mkBooking("bk_B", "Beta", "ev_B", 180);
    const slowInitialGet = deferred<unknown>();
    let getCount = 0;

    const evA: MeetingOccurrence = {
      provider: "feishu" as never,
      event_id: "ev_A" as never,
      title: "Alpha",
      start: at(120),
      end: at(150),
      booking_id: "bk_A" as never,
      booking_repeat: "once",
    };
    const evB: MeetingOccurrence = {
      provider: "feishu" as never,
      event_id: "ev_B" as never,
      title: "Beta",
      start: at(180),
      end: at(210),
      booking_id: "bk_B" as never,
      booking_repeat: "once",
    };

    hub.routes.set("GET /meetings/upcoming", () => ({
      providers: [{ provider: "feishu", calendar: "ready" }],
      events: [evA, evB],
      until: at(14 * 24 * 60),
    }));
    hub.routes.set("GET /meetings/bookings", () => {
      getCount++;
      if (getCount === 1) return slowInitialGet.promise;
      return { bookings: [bkB] };
    });
    hub.routes.set("DELETE /meetings/bookings/bk_B", () => new Error("500 internal error"));
    hub.routes.set("DELETE /meetings/bookings/bk_A", () => ({ bookings: [bkB] }));

    await act(async () => root.render(<MeetingsPage />));
    await flush();
    await flush();

    // 1. Cancel bk_B fails -> must NOT move bookingsGen
    await act(async () => q<HTMLElement>('[data-testid="meeting-row"][data-event="ev_B"] [data-testid="meeting-row-manage"]')!.click());
    await act(async () => q<HTMLElement>('[role="menuitem"]')!.click());
    await flush();

    // 2. Cancel bk_A succeeds -> takes [bkB] and increments bookingsGen
    await act(async () => q<HTMLElement>('[data-testid="meeting-row"][data-event="ev_A"] [data-testid="meeting-row-manage"]')!.click());
    await act(async () => q<HTMLElement>('[role="menuitem"]')!.click());
    await flush();

    // 3. Slow initial GET arrives late with [bkA, bkB] -> MUST be dropped so bkA never revives
    await act(async () => slowInitialGet.resolve({ bookings: [bkA, bkB] }));
    await flush();

    await act(async () => q<HTMLElement>('[data-testid="meetings-tab-booked"]')!.click());
    expect(qa('[data-testid="booking-row"]').map((el) => el.getAttribute("data-booking"))).toEqual(["bk_B"]);
  });
});
