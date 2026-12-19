// @vitest-environment jsdom
// The Meetings page's online meetings (docs/web/web.md "Meetings", Online meetings; meeting-join.ts, OnlineMeetings.tsx):
// only on a hub that lists meetings_join (which also takes the older Feishu source out of Sound); the upcoming meetings
// by day with one action each (Join now, Book, this one or the whole series, a booked one's own choices) and Show more;
// the one-tap calendar grant as a link; a pasted link with an optional time (none joins now); the join card's states in
// the hub's words with what the hub says to offer; the bookings with their next meeting, source, Skip and Cancel; and
// overlaps where they are.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../../i18n";
import { ApiError } from "../../../lib/api";
import { getState } from "../../../lib/store";
import type { MeetingBooking, MeetingOccurrence, MeetingsUpcoming } from "../../../lib/meetings-wire";

type Route = (body: Record<string, unknown> | undefined, query: URLSearchParams) => unknown;
type Call = { method: string; path: string; query: URLSearchParams; body?: Record<string, unknown> };
const hub = vi.hoisted(() => ({ routes: new Map<string, Route>(), calls: [] as Call[] }));
const nav = vi.hoisted(() => ({ to: [] as unknown[] }));
const toasts = vi.hoisted(() => [] as string[]);
// the owner's layout: the card is an optional placement, hidden until the owner turns it on
const layout = vi.hoisted(() => ({ card: "pinned" as "pinned" | "hidden" | "absent" | "unread" }));

vi.mock("../../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../../lib/api")>()),
  api: vi.fn(async (full: string, init?: { method?: string; json?: Record<string, unknown> }) => {
    const method = init?.method ?? "GET";
    const [path, raw = ""] = full.split("?");
    const query = new URLSearchParams(raw);
    hub.calls.push({ method, path, query, body: init?.json });
    const route = hub.routes.get(`${method} ${path}`);
    if (route) {
      const out = await route(init?.json, query);
      if (out instanceof Error) throw out;
      return out;
    }
    if (path === "/assistant") return { meeting_transcription_ready: true };
    if (path === "/extensions/-/speech-setup") throw new Error("404 page not found");
    if (path === "/kb/recordings") return { items: [] };
    if (path === "/recordings") return { now: [] };
    return {};
  }),
}));
vi.mock("../../../lib/ui-placements-client", async (orig) => {
  const real = await orig<typeof import("../../../lib/ui-placements-client")>();
  const wire = await import("../../../lib/ui-placements-wire");
  const sheet = (visibility: "pinned" | "hidden" | undefined): import("../../../lib/ui-placements-client").PublicPlacements => ({
    layout: { owner: { kind: "hub_public", hub_scope: "test", manager_id: wire.uIPlacementManagerID("owner") },
      revision: wire.uIPlacementRevision("one"), baseline: [], overrides: [] },
    recommendation: { digest: "test", baseline: [] },
    effective: (["web:regular", "web:compact"] as const).map((scope) => ({
      scope: wire.uIPlacementScope(scope), region_id: wire.uIPlacementRegionID("core/media.online-meetings"),
      entries: visibility ? [{ id: wire.uIPlacementID("module/recording/online-meetings"), visibility, binding: { hosts: ["web"] } }] : [],
    })),
  });
  return {
    ...real,
    usePublicUIPlacements: () =>
      layout.card === "unread" ? undefined : sheet(layout.card === "absent" ? undefined : layout.card),
  };
});
vi.mock("../../../lib/router", async (orig) => ({ ...(await orig<typeof import("../../../lib/router")>()), navigate: (r: unknown) => void nav.to.push(r) }));
vi.mock("../../../ui/atoms", async (orig) => ({ ...(await orig<typeof import("../../../ui/atoms")>()), toast: (text: string) => void toasts.push(text) }));

const { MeetingsPage } = await import("./MeetingsPage");
const { resetMeetingsForTest } = await import("./meeting-join");
const { resetLarkForTest } = await import("./lark-join");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

/** A time `minutes` from now, on the minute. */
const at = (minutes: number) => {
  const d = new Date(Date.now() + minutes * 60_000);
  d.setSeconds(0, 0);
  return d.toISOString();
};
const DAY = 24 * 60;
/** `days` days after today, at `hour`:`minute` in this computer's time zone: a day's heading never moves by the hour. */
const onDay = (days: number, hour: number, minute = 0) => {
  const d = new Date();
  d.setDate(d.getDate() + days);
  d.setHours(hour, minute, 0, 0);
  return d.toISOString();
};
const refusal = (status: number, code: string, error = `refused: ${code}`) => new ApiError(status, error, { error, code });
const ev = (over: Omit<Partial<MeetingOccurrence>, "event_id"> & { event_id: string }): MeetingOccurrence => ({
  provider: "feishu" as never, title: "Meeting", start: at(60), end: at(90), ...over, event_id: over.event_id as never,
});
const LIVE = ev({ event_id: "ev_live", title: "Weekly sync", start: at(-10), end: at(50), in_progress: true, organizer_name: "Alex Doe" });
const STANDUP = ev({ event_id: "ev_standup_1", title: "Standup", start: onDay(1, 10), end: onDay(1, 10, 15), repeating: true, is_organizer: true });
const REVIEW = ev({ event_id: "ev_review", title: "Design review", start: onDay(3, 14), end: onDay(3, 15), private: true });
const UPCOMING: MeetingsUpcoming = {
  providers: [{ provider: "feishu" as never, calendar: "ready" }],
  events: [LIVE, STANDUP, REVIEW],
  until: at(14 * DAY),
};
const SERIES: MeetingBooking = {
  id: "bk_series" as never, provider: "feishu" as never, repeat: "series", source: "owner", title: "Standup", created_at: at(-60),
  next: { event_id: "ev_standup_1" as never, start: STANDUP.start, end: STANDUP.end },
};
const ONCE: MeetingBooking = {
  id: "bk_once" as never, provider: "feishu" as never, repeat: "once", source: "chat", meeting_display: "123 456 789", created_at: at(-60),
  next: { start: at(2 * DAY), end: at(2 * DAY + 60) }, overlaps: ["bk_series" as never],
};

let host: HTMLDivElement;
let root: Root;

const q = <T extends Element = HTMLElement>(sel: string) => document.querySelector(sel) as T | null;
const qa = (sel: string) => [...document.querySelectorAll(sel)] as HTMLElement[];
const flush = () => act(async () => {});
const click = (sel: string | HTMLElement) => act(async () => (typeof sel === "string" ? q(sel)! : sel).click());
const calls = (method: string, path: string) => hub.calls.filter((c) => c.method === method && c.path === path);
const row = (id: string) => q(`[data-testid="meeting-row"][data-event="${id}"]`)!;
const menuItem = (label: string) => qa('[role="menuitem"]').find((r) => r.textContent?.includes(label))!;

function answer(route: string, out: unknown | Route) {
  hub.routes.set(route, typeof out === "function" ? (out as Route) : () => out);
}

function hold(route: string) {
  let release!: (v: unknown) => void;
  hub.routes.set(route, () => new Promise((r) => (release = r)));
  return (v: unknown) => act(async () => release(v));
}

async function open({ features = ["meetings_join"] }: { features?: string[] } = {}) {
  Object.assign(getState(), { features });
  resetMeetingsForTest();
  resetLarkForTest();
  await act(async () => root.render(<MeetingsPage />));
  await flush();
  await flush();
}

async function type(sel: string, value: string) {
  const input = q<HTMLInputElement>(sel)!;
  const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  await act(async () => {
    set.call(input, value);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

beforeEach(() => {
  layout.card = "pinned";
  localStorage.clear();
  hub.routes.clear();
  hub.calls = [];
  nav.to = [];
  toasts.length = 0;
  answer("GET /meetings/upcoming", UPCOMING);
  answer("GET /meetings/bookings", { bookings: [] });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
  Object.assign(getState(), { features: [] });
});

describe("the online meetings section", () => {
  it.each(["hidden", "absent", "unread"] as const)(
    "stays hidden until the owner turns it on (%s), asks nothing of the meetings routes and keeps the Feishu source",
    async (card) => {
      layout.card = card;
      await open({ features: ["meetings_join", "lark_meeting_join"] });
      expect(q('[data-testid="online-meetings"]')).toBeNull();
      expect(q('[data-ui-placement]')).toBeNull();
      expect(hub.calls.some((c) => c.path.startsWith("/meetings/") && !c.path.startsWith("/meetings/lark"))).toBe(false);
      await click('[data-testid="meeting-source"]');
      const rows = qa('[role="menuitemradio"]').map((r) => r.textContent ?? "");
      expect(rows.some((r) => r.includes(t("recording.meet_source_lark")))).toBe(true);
    },
  );

  it("shows once the owner turns it on", async () => {
    layout.card = "hidden";
    await open();
    expect(q('[data-testid="online-meetings"]')).toBeNull();
    layout.card = "pinned";
    await act(async () => root.render(<MeetingsPage />));
    await flush();
    await flush();
    expect(q('[data-testid="online-meetings"]')).not.toBeNull();
    expect(calls("GET", "/meetings/upcoming")).toHaveLength(1);
  });

  it("is not on a hub without meetings_join, which asks nothing of the meetings routes", async () => {
    await open({ features: [] });
    expect(q('[data-testid="online-meetings"]')).toBeNull();
    expect(hub.calls.some((c) => c.path.startsWith("/meetings/"))).toBe(false);
  });

  it("takes the older Feishu source out of Sound on a hub that lists both", async () => {
    await open({ features: ["meetings_join", "lark_meeting_join"] });
    expect(q('[data-testid="online-meetings"]')).not.toBeNull();
    await click('[data-testid="meeting-source"]');
    const rows = qa('[role="menuitemradio"]').map((r) => r.textContent ?? "");
    expect(rows).toHaveLength(3);
    expect(rows.some((r) => r.includes(t("recording.meet_source_lark")))).toBe(false);
  });

  it("goes when the hub answers that no provider can join meetings here, or not for this device", async () => {
    answer("GET /meetings/upcoming", refusal(409, "meetings_off"));
    await open();
    expect(q('[data-testid="online-meetings"]')).toBeNull();
    act(() => root.unmount());
    root = createRoot(host);
    answer("GET /meetings/upcoming", refusal(403, "forbidden"));
    await open();
    expect(q('[data-testid="online-meetings"]')).toBeNull();
  });
});

describe("upcoming meetings", () => {
  it("reads 14 days and lists them by day, each with its times, title, organizer, badges and provider label", async () => {
    const release = hold("GET /meetings/upcoming");
    await open();
    expect(q('[data-testid="meetings-upcoming"]')?.getAttribute("data-state")).toBe("loading");
    await release(UPCOMING);
    expect(calls("GET", "/meetings/upcoming")[0].query.get("days")).toBe("14");
    expect(calls("GET", "/meetings/upcoming")[0].query.has("from")).toBe(false);
    const days = qa('[data-testid="meetings-day"]');
    expect(days).toHaveLength(3);
    expect(days[0].querySelector("h3")?.textContent).toContain(t("recording.meetings_today"));
    expect(days[1].querySelector("h3")?.textContent).toContain(t("recording.meetings_tomorrow"));
    const live = row("ev_live");
    expect(live.getAttribute("data-live")).toBe("true");
    expect(live.querySelector('[data-testid="meeting-row-now"]')?.textContent).toBe(t("recording.meetings_now"));
    expect(live.textContent).toContain(t("recording.meetings_organizer", { name: "Alex Doe" }));
    // one provider: no provider label on every row
    expect(live.querySelector('[data-testid="meeting-row-provider"]')).toBeNull();
    const standup = row("ev_standup_1");
    expect(standup.querySelector('[data-testid="meeting-row-repeats"]')?.textContent).toBe(t("recording.meetings_repeats"));
    expect(standup.textContent).not.toContain(t("recording.meetings_organizer", { name: "" }).trim());
    expect(row("ev_review").querySelector('[role="img"]')?.getAttribute("aria-label")).toBe(t("recording.meetings_private"));
  });

  it("offers one action per meeting: Join now while it goes on, Book before it", async () => {
    await open();
    expect(row("ev_live").querySelector('[data-testid="meeting-row-join"]')?.textContent).toBe(t("recording.meetings_join_now"));
    expect(row("ev_live").querySelector('[data-testid="meeting-row-book"]')).toBeNull();
    expect(row("ev_review").querySelector('[data-testid="meeting-row-book"]')?.textContent).toBe(t("recording.meetings_book"));
    expect(row("ev_review").querySelector('[data-testid="meeting-row-join"]')).toBeNull();
  });

  it("books a meeting that does not repeat at once, and says when Persona joins it", async () => {
    answer("POST /meetings/bookings", { id: "bk_1", provider: "feishu", repeat: "once", source: "owner", created_at: at(0) });
    await open();
    answer("GET /meetings/upcoming", { ...UPCOMING, events: [LIVE, STANDUP, { ...REVIEW, booking_id: "bk_1", booking_repeat: "once" }] });
    answer("GET /meetings/bookings", { bookings: [{ id: "bk_1", provider: "feishu", repeat: "once", source: "owner", title: "Design review", created_at: at(0), next: { start: REVIEW.start } }] });
    await click(row("ev_review").querySelector<HTMLElement>('[data-testid="meeting-row-book"]')!);
    await flush();
    expect(calls("POST", "/meetings/bookings")[0].body).toEqual({ provider: "feishu", event_id: "ev_review", repeat: "once" });
    expect(toasts).toContain(t("recording.meetings_booked_toast"));
    expect(row("ev_review").getAttribute("data-booked")).toBe("once");
    expect(row("ev_review").querySelector('[data-testid="meeting-row-booked"]')?.textContent).toBe(t("recording.meetings_booked_once"));
    expect(q('[data-testid="meetings-tab-booked"]')?.textContent).toBe(t("recording.meetings_tab_booked_count", { count: 1 }));
  });

  it("asks for a repeating meeting whether to book only this one or every meeting in the series", async () => {
    answer("POST /meetings/bookings", { ...SERIES });
    await open();
    await click(row("ev_standup_1").querySelector<HTMLElement>('[data-testid="meeting-row-book"]')!);
    expect(menuItem(t("recording.meetings_book_only_this"))).toBeTruthy();
    answer("GET /meetings/upcoming", { ...UPCOMING, events: [LIVE, { ...STANDUP, booking_id: "bk_series", booking_repeat: "series" }, REVIEW] });
    answer("GET /meetings/bookings", { bookings: [SERIES] });
    await click(menuItem(t("recording.meetings_book_series")));
    await flush();
    expect(calls("POST", "/meetings/bookings")[0].body).toEqual({ provider: "feishu", event_id: "ev_standup_1", repeat: "series" });
    expect(toasts).toContain(t("recording.meetings_booked_series_toast"));
    expect(row("ev_standup_1").querySelector('[data-testid="meeting-row-booked"]')?.textContent).toBe(t("recording.meetings_booked_series"));
  });

  it("lets a booked meeting skip this one or cancel its series from the row", async () => {
    answer("GET /meetings/upcoming", { ...UPCOMING, events: [LIVE, { ...STANDUP, booking_id: "bk_series", booking_repeat: "series" }, REVIEW] });
    answer("GET /meetings/bookings", { bookings: [SERIES] });
    answer("POST /meetings/bookings/bk_series/skip", { ...SERIES });
    await open();
    await click(row("ev_standup_1").querySelector<HTMLElement>('[data-testid="meeting-row-manage"]')!);
    await click(menuItem(t("recording.meetings_skip_this")));
    await flush();
    expect(calls("POST", "/meetings/bookings/bk_series/skip")[0].body).toEqual({ event_id: "ev_standup_1" });
    expect(toasts).toContain(t("recording.meetings_skipped_toast"));
  });

  it("shows where a meeting overlaps a booking, before and after it is booked", async () => {
    answer("GET /meetings/upcoming", { ...UPCOMING, events: [LIVE, { ...STANDUP, booking_id: "bk_series", booking_repeat: "series" }, { ...REVIEW, overlaps: ["bk_series"] }] });
    await open();
    // the other is named only when it overlaps in time; here it does not, so the line is the general one
    expect(row("ev_review").querySelector('[data-testid="meeting-row-overlap"]')?.textContent).toBe(t("recording.meetings_overlaps_unbooked"));
    expect(row("ev_standup_1").querySelector('[data-testid="meeting-row-overlap"]')).toBeNull();
  });

  it("reads the next 14 days from where the shown ones end, a meeting on both pages once", async () => {
    const next = ev({ event_id: "ev_far", title: "Quarterly planning", start: onDay(20, 9), end: onDay(20, 10) });
    answer("GET /meetings/upcoming", (_b: unknown, query: URLSearchParams) =>
      query.get("from") ? { providers: UPCOMING.providers, events: [REVIEW, next], until: at(28 * DAY) } : UPCOMING);
    await open();
    expect(q('[data-testid="meetings-more"]')).not.toBeNull();
    await click('[data-testid="meetings-more"]');
    await flush();
    expect(calls("GET", "/meetings/upcoming")[1].query.get("from")).toBe(UPCOMING.until);
    expect(qa('[data-testid="meeting-row"]').map((r) => r.getAttribute("data-event"))).toEqual(["ev_live", "ev_standup_1", "ev_review", "ev_far"]);
  });

  it("says when there are none in the next 14 days, and when they could not be read, with Retry", async () => {
    answer("GET /meetings/upcoming", { ...UPCOMING, events: [] });
    await open();
    expect(q('[data-testid="meetings-empty"]')?.textContent).toContain(t("recording.meetings_empty", { days: 14 }));
    act(() => root.unmount());
    root = createRoot(host);
    answer("GET /meetings/upcoming", refusal(502, "calendar_failed"));
    await open();
    expect(q('[data-testid="meetings-load-failed"]')).not.toBeNull();
    answer("GET /meetings/upcoming", UPCOMING);
    await click('[data-testid="meetings-retry"]');
    await flush();
    expect(qa('[data-testid="meeting-row"]')).toHaveLength(3);
  });
});

describe("the calendar grant", () => {
  it("asks the provider's authorization page on Allow and shows it as a link to tap, never a tab", async () => {
    const opened: unknown[] = [];
    vi.stubGlobal("open", (...a: unknown[]) => void opened.push(a));
    answer("GET /meetings/upcoming", { providers: [{ provider: "feishu", calendar: "needs_grant" }], events: [], until: at(14 * DAY) });
    answer("POST /meetings/calendar-grant", { link: "https://accounts.example.com/verify?code=1" });
    await open();
    expect(q('[data-testid="meetings-grant"]')?.textContent).toContain(t("recording.meetings_grant_title", { provider: t("recording.meetings_provider_feishu") }));
    expect(q('[data-testid="meetings-empty"]')).toBeNull();
    await click('[data-testid="meetings-grant-allow"]');
    await flush();
    expect(calls("POST", "/meetings/calendar-grant")[0].body).toEqual({ provider: "feishu" });
    const link = q<HTMLAnchorElement>('a[data-testid="meetings-grant-open"]')!;
    expect(link.href).toBe("https://accounts.example.com/verify?code=1");
    expect(q('[data-testid="meetings-grant"]')?.getAttribute("data-pending")).toBe("true");
    expect(opened).toHaveLength(0);
    vi.unstubAllGlobals();
  });

  it("says to paste a link when the provider's calendar can't be read", async () => {
    answer("GET /meetings/upcoming", { providers: [{ provider: "feishu", calendar: "unavailable" }], events: [], until: at(14 * DAY) });
    await open();
    expect(q('[data-testid="meetings-calendar-unavailable"]')?.textContent).toBe(t("recording.meetings_calendar_unavailable", { provider: t("recording.meetings_provider_feishu") }));
  });
});

describe("a pasted meeting", () => {
  it("joins now with no time, and says so under the field when the hub finds no meeting in it", async () => {
    answer("POST /meetings/join", refusal(400, "invalid_request"));
    await open();
    const go = q<HTMLButtonElement>('[data-testid="meetings-paste-go"]')!;
    expect(go.disabled).toBe(true);
    await type('[data-testid="meetings-input"]', "not a meeting");
    expect(go.getAttribute("data-mode")).toBe("join");
    expect(go.textContent).toBe(t("recording.meetings_join_now"));
    await click(go);
    await flush();
    expect(calls("POST", "/meetings/join")[0].body).toEqual({ input: "not a meeting" });
    expect(q('[data-testid="meetings-paste"] [role="alert"]')?.textContent).toBe(t("recording.meetings_input_invalid"));
    expect(q('[data-testid="meeting-join"]')).toBeNull();
  });

  it("books it for the time typed beside it, with its passcode", async () => {
    answer("POST /meetings/bookings", { ...ONCE, overlaps: [] });
    await open();
    await type('[data-testid="meetings-input"]', "https://meetings.example.com/j/123456789");
    await type('[data-testid="meetings-when"]', "2030-01-02T09:30");
    await click('[data-testid="meetings-passcode-toggle"]');
    await type('[data-testid="meetings-passcode"]', "2468");
    const go = q<HTMLButtonElement>('[data-testid="meetings-paste-go"]')!;
    expect(go.getAttribute("data-mode")).toBe("book");
    await click(go);
    await flush();
    expect(calls("POST", "/meetings/bookings")[0].body).toEqual({
      input: "https://meetings.example.com/j/123456789", start: new Date("2030-01-02T09:30").toISOString(), passcode: "2468",
    });
    expect(toasts).toContain(t("recording.meetings_booked_toast"));
    expect(q<HTMLInputElement>('[data-testid="meetings-input"]')!.value).toBe("");
  });
});

describe("the join card", () => {
  it("shows Joining at once, then waits for the meeting, read again every 15 seconds, until it starts", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const release = hold("POST /meetings/join");
    await open();
    await click(row("ev_live").querySelector<HTMLElement>('[data-testid="meeting-row-join"]')!);
    expect(calls("POST", "/meetings/join")[0].body).toEqual({ provider: "feishu", event_id: "ev_live" });
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("joining");
    expect(q('[data-testid="meeting-join"] [role="status"]')?.textContent).toBe(t("recording.meetings_joining"));
    await release({ provider: "feishu", join_id: "j1", state: "waiting", message: "Waiting for the host.", give_up_at: at(60) });
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("waiting");
    expect(q('[data-testid="meeting-join"] [role="status"]')?.textContent).toBe("Waiting for the host.");
    expect(JSON.parse(localStorage.getItem("persona.meetings.join")!).join_id).toBe("j1");
    answer("GET /meetings/joins/j1", { provider: "feishu", join_id: "j1", state: "joined", recording_id: "rec-1" });
    await act(async () => vi.advanceTimersByTime(15_000));
    await flush();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("joined");
    expect(localStorage.getItem("persona.meetings.join")).toBeNull();
    await click('[data-testid="meeting-join-open"]');
    expect(nav.to).toEqual(["/kb/recordings/rec-1"]);
  });

  it("stops a waiting join on Cancel, and keeps one across a reload", async () => {
    answer("POST /meetings/join", { provider: "feishu", join_id: "j2", state: "waiting" });
    await open();
    await click(row("ev_live").querySelector<HTMLElement>('[data-testid="meeting-row-join"]')!);
    await flush();
    // a reload: the wait shows again, read at once
    act(() => root.unmount());
    root = createRoot(host);
    answer("GET /meetings/joins/j2", { provider: "feishu", join_id: "j2", state: "waiting" });
    await open();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("waiting");
    expect(calls("GET", "/meetings/joins/j2")).toHaveLength(1);
    answer("DELETE /meetings/joins/j2", { provider: "feishu", join_id: "j2", state: "cancelled" });
    await click('[data-testid="meeting-join-cancel"]');
    await flush();
    expect(calls("DELETE", "/meetings/joins/j2")).toHaveLength(1);
    expect(q('[data-testid="meeting-join"]')).toBeNull();
  });

  it("says a failure in the hub's words and offers what the hub says: the passcode and Try again", async () => {
    answer("POST /meetings/join", { provider: "feishu", state: "failed", reason: "passcode_required", message: "The meeting asks for a passcode.", retryable: true, action: "passcode" });
    await open();
    await click(row("ev_live").querySelector<HTMLElement>('[data-testid="meeting-row-join"]')!);
    await flush();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("failed");
    expect(q('[data-testid="meeting-join-message"]')?.textContent).toBe("The meeting asks for a passcode.");
    const retry = q<HTMLButtonElement>('[data-testid="meeting-join-retry"]')!;
    expect(retry.disabled).toBe(true);
    await type('[data-testid="meeting-join-passcode"]', "2468");
    answer("POST /meetings/join", { provider: "feishu", join_id: "j3", state: "joined", recording_id: "rec-3" });
    await click(retry);
    await flush();
    expect(calls("POST", "/meetings/join")[1].body).toEqual({ provider: "feishu", event_id: "ev_live", passcode: "2468" });
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("joined");
  });

  it("offers no second try when the hub rules it out, and the provider's settings for that action", async () => {
    answer("POST /meetings/join", { provider: "feishu", state: "failed", reason: "no_permission", message: "Allow it in settings.", retryable: false, action: "provider_settings" });
    await open();
    await click(row("ev_live").querySelector<HTMLElement>('[data-testid="meeting-row-join"]')!);
    await flush();
    expect(q('[data-testid="meeting-join-retry"]')).toBeNull();
    expect(q('[data-testid="meeting-join-settings"]')).not.toBeNull();
    await click('[data-testid="meeting-join-dismiss"]');
    expect(q('[data-testid="meeting-join"]')).toBeNull();
  });
});

describe("bookings", () => {
  it("lists each booking's next meeting, how often, its provider and source, and the overlap rule", async () => {
    answer("GET /meetings/bookings", { bookings: [SERIES, ONCE] });
    await open();
    await click('[data-testid="meetings-tab-booked"]');
    const rows = qa('[data-testid="booking-row"]');
    expect(rows.map((r) => r.getAttribute("data-repeat"))).toEqual(["series", "once"]);
    expect(rows[0].textContent).toContain("Standup");
    expect(rows[0].textContent).toContain(t("recording.meetings_every"));
    expect(rows[0].querySelector('[data-testid="booking-source"]')?.textContent).toBe(t("recording.meetings_source_owner"));
    expect(rows[0].querySelector('[data-testid="booking-next"]')?.textContent).toContain(t("recording.meetings_next", { when: "" }).trim());
    expect(rows[1].textContent).toContain(t("recording.meetings_typed_title", { meeting: "123 456 789" }));
    expect(rows[1].querySelector('[data-testid="booking-source"]')?.textContent).toBe(t("recording.meetings_source_chat"));
    expect(rows[1].querySelector('[data-testid="booking-overlap"]')).not.toBeNull();
    expect(rows[1].querySelector('[data-testid="booking-skip"]')).toBeNull();
    expect(host.textContent).toContain(t("recording.meetings_overlap_rule"));
  });

  it("skips a series' next meeting, cancels a series after asking, and cancels a single booking at once", async () => {
    answer("GET /meetings/bookings", { bookings: [SERIES, ONCE] });
    answer("POST /meetings/bookings/bk_series/skip", SERIES);
    answer("DELETE /meetings/bookings/bk_series", { bookings: [ONCE] });
    answer("DELETE /meetings/bookings/bk_once", { bookings: [] });
    await open();
    await click('[data-testid="meetings-tab-booked"]');
    await click('[data-testid="booking-row"][data-booking="bk_series"] [data-testid="booking-skip"]');
    await flush();
    expect(calls("POST", "/meetings/bookings/bk_series/skip")[0].body).toEqual({ event_id: "ev_standup_1" });
    await click('[data-testid="booking-row"][data-booking="bk_series"] [data-testid="booking-cancel"]');
    expect(calls("DELETE", "/meetings/bookings/bk_series")).toHaveLength(0);
    expect(q('[data-testid="booking-row"][data-booking="bk_series"]')?.textContent).toContain(t("recording.meetings_cancel_series_ask"));
    await click('[data-testid="booking-cancel-confirm"]');
    await flush();
    expect(calls("DELETE", "/meetings/bookings/bk_series")).toHaveLength(1);
    expect(calls("DELETE", "/meetings/bookings/bk_series")[0].query.get("repeat")).toBe("series");
    expect(qa('[data-testid="booking-row"]').map((r) => r.getAttribute("data-booking"))).toEqual(["bk_once"]);
    await click('[data-testid="booking-row"][data-booking="bk_once"] [data-testid="booking-cancel"]');
    await flush();
    expect(calls("DELETE", "/meetings/bookings/bk_once")[0].query.get("repeat")).toBe("once");
    expect(q('[data-testid="bookings-empty"]')).not.toBeNull();
  });
});

describe("what a cancel covers (P1-10)", () => {
  it("cancels exactly what the row says the booking covers, even before the bookings are read", async () => {
    answer("GET /meetings/upcoming", { ...UPCOMING, events: [LIVE, { ...STANDUP, booking_id: "bk_series", booking_repeat: "series" }, REVIEW] });
    hold("GET /meetings/bookings"); // the details never come
    answer("DELETE /meetings/bookings/bk_series", { bookings: [] });
    await open();
    await click(row("ev_standup_1").querySelector<HTMLElement>('[data-testid="meeting-row-manage"]')!);
    expect(qa('[role="menuitem"]').some((r) => r.textContent?.includes(t("recording.meetings_cancel_booking")))).toBe(false);
    const cancel = menuItem(t("recording.meetings_cancel_series"));
    await click(cancel); // asks first
    expect(calls("DELETE", "/meetings/bookings/bk_series")).toHaveLength(0);
    await click(menuItem(t("recording.meetings_cancel_series_confirm")));
    await flush();
    expect(calls("DELETE", "/meetings/bookings/bk_series").map((c) => c.query.get("repeat"))).toEqual(["series"]);
  });

  it("offers no cancel of a booking whose scope the hub did not say", async () => {
    answer("GET /meetings/upcoming", { ...UPCOMING, events: [LIVE, { ...STANDUP, booking_id: "bk_series" }, REVIEW] });
    await open();
    expect(row("ev_standup_1").querySelector<HTMLButtonElement>('[data-testid="meeting-row-manage"]')!.disabled).toBe(true);
  });

  it("says when the hub refused the cancel because the booking changed, and reads it again", async () => {
    answer("GET /meetings/upcoming", { ...UPCOMING, events: [LIVE, { ...STANDUP, booking_id: "bk_series", booking_repeat: "once" }, REVIEW] });
    answer("DELETE /meetings/bookings/bk_series", refusal(409, "booking_changed"));
    await open();
    const reads = calls("GET", "/meetings/bookings").length;
    await click(row("ev_standup_1").querySelector<HTMLElement>('[data-testid="meeting-row-manage"]')!);
    await click(menuItem(t("recording.meetings_cancel_booking")));
    await flush();
    expect(calls("DELETE", "/meetings/bookings/bk_series")[0].query.get("repeat")).toBe("once");
    expect(toasts).toContain(t("recording.meetings_booking_changed"));
    expect(calls("GET", "/meetings/bookings").length).toBeGreaterThan(reads);
  });

  it("shows the bookings could not be read, never an empty list, and cancels nothing meanwhile", async () => {
    answer("GET /meetings/bookings", refusal(503, "unavailable"));
    await open();
    await click('[data-testid="meetings-tab-booked"]');
    expect(q('[data-testid="bookings-failed"]')).not.toBeNull();
    expect(q('[data-testid="bookings-empty"]')).toBeNull();
    answer("GET /meetings/bookings", { bookings: [ONCE] });
    await click('[data-testid="bookings-retry"]');
    await flush();
    expect(qa('[data-testid="booking-row"]')).toHaveLength(1);
    answer("GET /meetings/bookings", refusal(503, "unavailable"));
    document.dispatchEvent(new Event("visibilitychange"));
    await flush();
    expect(q('[data-testid="bookings-failed"]')).not.toBeNull();
    expect(q<HTMLButtonElement>('[data-testid="booking-cancel"]')!.disabled).toBe(true);
  });
});

describe("one join at a time (P1-11)", () => {
  it("asks no other join now while one waits, keeps the wait when a paste is refused, and still books ahead", async () => {
    answer("POST /meetings/join", { provider: "feishu", join_id: "jA", state: "waiting" });
    await open();
    await click(row("ev_live").querySelector<HTMLElement>('[data-testid="meeting-row-join"]')!);
    await flush();
    expect(row("ev_live").querySelector<HTMLButtonElement>('[data-testid="meeting-row-join"]')!.disabled).toBe(true);
    await type('[data-testid="meetings-input"]', "anything");
    const go = q<HTMLButtonElement>('[data-testid="meetings-paste-go"]')!;
    expect(go.disabled).toBe(true);
    expect(q('[data-testid="meetings-join-blocked"]')?.textContent).toBe(t("recording.meetings_join_blocked"));
    expect(calls("POST", "/meetings/join")).toHaveLength(1);
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("waiting");
    expect(JSON.parse(localStorage.getItem("persona.meetings.join")!).join_id).toBe("jA");
    // booking ahead is not a join now: still offered
    await type('[data-testid="meetings-when"]', "2030-01-02T09:30");
    expect(go.disabled).toBe(false);
    expect(go.getAttribute("data-mode")).toBe("book");
  });

  it("asks no join now while the hub says the assistant waits for or is in another meeting", async () => {
    const other = ev({ event_id: "ev_other_live", title: "Retro", start: at(-5), end: at(40), in_progress: true, join_state: "joined" });
    answer("GET /meetings/upcoming", { ...UPCOMING, events: [LIVE, other, STANDUP] });
    await open();
    const join = row("ev_live").querySelector<HTMLButtonElement>('[data-testid="meeting-row-join"]')!;
    expect(join.disabled).toBe(true);
    expect(join.title).toBe(t("recording.meetings_join_blocked"));
    await type('[data-testid="meetings-input"]', "anything");
    expect(q<HTMLButtonElement>('[data-testid="meetings-paste-go"]')!.disabled).toBe(true);
    expect(q('[data-testid="meetings-join-blocked"]')).not.toBeNull();
  });

  it("asks no join now while a booking's join waits, and says why on the row", async () => {
    answer("GET /meetings/bookings", { bookings: [{ ...ONCE, overlaps: [], next: { start: at(3), join_id: "j9" as never, join_state: "waiting" as const } }] });
    await open();
    expect(row("ev_live").querySelector<HTMLButtonElement>('[data-testid="meeting-row-join"]')!.disabled).toBe(true);
    expect(row("ev_live").querySelector('[data-testid="meeting-row-held"]')?.textContent).toBe(t("recording.meetings_join_held"));
  });

  it("says nothing of another meeting on a row while nothing holds the assistant", async () => {
    await open();
    expect(row("ev_live").querySelector('[data-testid="meeting-row-held"]')).toBeNull();
    expect(row("ev_live").querySelector<HTMLButtonElement>('[data-testid="meeting-row-join"]')!.disabled).toBe(false);
  });

  it("keeps a failed join's card when a pasted meeting is refused", async () => {
    answer("POST /meetings/join", (body: Record<string, unknown> | undefined) =>
      body?.input === "bad" ? refusal(400, "invalid_request")
        : { provider: "feishu", state: "failed", message: "Couldn't get in.", retryable: true, action: "none" });
    await open();
    await click(row("ev_live").querySelector<HTMLElement>('[data-testid="meeting-row-join"]')!);
    await flush();
    await type('[data-testid="meetings-input"]', "bad");
    await click('[data-testid="meetings-paste-go"]');
    await flush();
    expect(q('[data-testid="meetings-paste"] [role="alert"]')).not.toBeNull();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("failed");
  });

  it("shows the join as it is after a cancel that came too late: in the meeting, with its notes", async () => {
    answer("POST /meetings/join", { provider: "feishu", join_id: "jB", state: "waiting" });
    answer("DELETE /meetings/joins/jB", { provider: "feishu", join_id: "jB", state: "joined", recording_id: "rec-B" });
    await open();
    await click(row("ev_live").querySelector<HTMLElement>('[data-testid="meeting-row-join"]')!);
    await flush();
    await click('[data-testid="meeting-join-cancel"]');
    await flush();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("joined");
    expect(q('[data-testid="meeting-join"] [role="status"]')?.textContent).toBe(t("recording.meetings_cancel_late"));
    await click('[data-testid="meeting-join-open"]');
    expect(nav.to).toEqual(["/kb/recordings/rec-B"]);
  });
});

describe("where the assistant is, and what overlaps", () => {
  it("says the assistant waits for a meeting, never Now beside a wait that has not started", async () => {
    answer("GET /meetings/upcoming", { ...UPCOMING, events: [{ ...LIVE, join_state: "waiting" }, STANDUP, REVIEW] });
    await open();
    expect(row("ev_live").getAttribute("data-state")).toBe("waiting");
    expect(row("ev_live").querySelector('[data-testid="meeting-row-now"]')).toBeNull();
    expect(row("ev_live").querySelector('[data-testid="meeting-row-waiting"]')?.textContent).toBe(t("recording.meetings_live_waiting"));
  });

  it("says the assistant is joining until the hub answers, then that it waits", async () => {
    const release = hold("POST /meetings/join");
    await open();
    await click(row("ev_live").querySelector<HTMLElement>('[data-testid="meeting-row-join"]')!);
    expect(row("ev_live").getAttribute("data-state")).toBe("joining");
    expect(row("ev_live").querySelector('[data-testid="meeting-row-joining"]')?.textContent).toBe(t("recording.meetings_live_joining"));
    expect(row("ev_live").querySelector('[data-testid="meeting-row-waiting"]')).toBeNull();
    await release({ provider: "feishu", join_id: "jW", state: "waiting" });
    await flush();
    expect(row("ev_live").getAttribute("data-state")).toBe("waiting");
  });

  it("names the meeting an overlap is with, and which one Persona joins", async () => {
    const other = ev({ event_id: "ev_other", title: "Design", start: onDay(3, 14, 30), end: onDay(3, 15, 30), booking_id: "bk_d" as never, booking_repeat: "once" });
    answer("GET /meetings/upcoming", { ...UPCOMING, events: [LIVE, STANDUP, { ...REVIEW, overlaps: ["bk_d" as never], overlap_first: true }, { ...other, overlaps: ["bk_r" as never] }] });
    await open();
    const words = row("ev_review").querySelector('[data-testid="meeting-row-overlap"]')?.textContent;
    expect(words).toBe(t("recording.meetings_overlap_first", { other: t("recording.meetings_other", { title: "Design", time: "14:30" }) }));
  });

  it("puts one badge on a meeting for what is booked of it", async () => {
    answer("GET /meetings/upcoming", { ...UPCOMING, events: [LIVE, { ...STANDUP, booking_id: "bk_1" as never, booking_repeat: "once" }, REVIEW] });
    await open();
    expect(row("ev_standup_1").querySelector('[data-testid="meeting-row-repeats"]')).toBeNull();
    expect(row("ev_standup_1").querySelector('[data-testid="meeting-row-booked"]')?.textContent).toBe(t("recording.meetings_booked_single"));
  });

  it("labels the provider only when meetings come from more than one", async () => {
    const other = ev({ event_id: "ev_x", title: "Elsewhere", start: onDay(2, 9), end: onDay(2, 10), provider: "example" as never });
    answer("GET /meetings/upcoming", { ...UPCOMING, providers: [...UPCOMING.providers, { provider: "example" as never, calendar: "ready" }], events: [LIVE, other] });
    answer("GET /meetings/bookings", { bookings: [{ ...SERIES, provider: "example" as never }] });
    await open();
    expect(row("ev_x").querySelector('[data-testid="meeting-row-provider"]')?.textContent).toBe("example");
    await click('[data-testid="meetings-tab-booked"]');
    expect(q('[data-testid="booking-row"] [data-testid="booking-provider"]')?.textContent).toBe("example");
  });

  it("says where a booking's join is: asked, waiting, or in the meeting", async () => {
    const asked = { ...ONCE, id: "bk_a" as never, overlaps: [], next: { start: at(3), join_id: "j1" as never } };
    const waiting = { ...ONCE, id: "bk_w" as never, overlaps: [], next: { start: at(5), join_id: "j2" as never, join_state: "waiting" as const } };
    answer("GET /meetings/bookings", { bookings: [asked, waiting, { ...SERIES, passcode_unreadable: true }] });
    await open();
    await click('[data-testid="meetings-tab-booked"]');
    const rows = qa('[data-testid="booking-row"]');
    expect(rows[0].querySelector('[data-testid="booking-joining"]')?.textContent).toBe(t("recording.meetings_join_requested"));
    expect(rows[1].querySelector('[data-testid="booking-joining"]')?.textContent).toBe(t("recording.meetings_live_waiting"));
    expect(rows[2].querySelector('[data-testid="booking-passcode"]')?.textContent).toBe(t("recording.meetings_passcode_unreadable"));
  });

  it("goes to the pasted link from the header", async () => {
    await open();
    await click('[data-testid="meetings-tab-booked"]');
    await click('[data-testid="meetings-use-link"]');
    await act(async () => new Promise((r) => requestAnimationFrame(() => r(undefined))));
    expect(document.activeElement).toBe(q('[data-testid="meetings-input"]'));
  });
});

describe("long titles", () => {
  it("shows a title on two lines, and the whole of it when tapped", async () => {
    const long = "Cross-team planning review for the spring release and the partner launch: mobile";
    answer("GET /meetings/upcoming", { ...UPCOMING, events: [LIVE, { ...REVIEW, title: long }] });
    await open();
    const title = row("ev_review").querySelector<HTMLButtonElement>('[data-testid="meeting-row-title"]')!;
    expect(title.className).toContain("line-clamp-2");
    expect(title.title).toBe(long);
    await click(title);
    expect(title.className).not.toContain("line-clamp-2");
    expect(title.getAttribute("aria-expanded")).toBe("true");
  });
});

describe("each write is sent once, on what the owner was shown", () => {
  /** A series at the hub, as meetings/bookings.go keeps it: a skip naming a meeting skips that one (once, however often
   *  it is asked); one naming none skips the booking's next as the hub has it then, and the booking moves on. */
  function seriesAtHub(meetings: string[], skipped: string[] = []) {
    const next = () => meetings.find((id) => !skipped.includes(id));
    const booking = (): MeetingBooking => {
      const id = next();
      return { ...SERIES, next: id ? { event_id: id as never, start: STANDUP.start, end: STANDUP.end } : undefined };
    };
    answer("POST /meetings/bookings/bk_series/skip", (body: Record<string, unknown> | undefined) => {
      const id = typeof body?.event_id === "string" && body.event_id ? body.event_id : next();
      if (id && !skipped.includes(id)) skipped.push(id);
      return booking();
    });
    return skipped;
  }

  it("skips the meeting a booking shows, by its id, when the hub has moved on since the list was read", async () => {
    answer("GET /meetings/bookings", { bookings: [SERIES] }); // shows ev_standup_1
    // meanwhile the hub skipped ev_standup_1 elsewhere: its next is ev_standup_2
    const skipped = seriesAtHub(["ev_standup_1", "ev_standup_2", "ev_standup_3"], ["ev_standup_1"]);
    await open();
    await click('[data-testid="meetings-tab-booked"]');
    await click('[data-testid="booking-row"][data-booking="bk_series"] [data-testid="booking-skip"]');
    await flush();
    expect(calls("POST", "/meetings/bookings/bk_series/skip").map((c) => c.body)).toEqual([{ event_id: "ev_standup_1" }]);
    expect(skipped).toEqual(["ev_standup_1"]); // never ev_standup_2, which the owner was not shown
  });

  it("skips one meeting of a series when Skip is pressed twice before it shows busy, and says so once", async () => {
    answer("GET /meetings/bookings", { bookings: [SERIES] });
    const skipped = seriesAtHub(["ev_standup_1", "ev_standup_2", "ev_standup_3"]);
    await open();
    await click('[data-testid="meetings-tab-booked"]');
    const skip = q<HTMLButtonElement>('[data-testid="booking-row"][data-booking="bk_series"] [data-testid="booking-skip"]')!;
    await act(async () => {
      skip.click();
      skip.click();
    });
    await flush();
    expect(calls("POST", "/meetings/bookings/bk_series/skip")).toHaveLength(1);
    expect(skipped).toEqual(["ev_standup_1"]);
    expect(toasts).toEqual([t("recording.meetings_skipped_toast")]);
  });

  type Twice = { route: string; press: () => Promise<HTMLElement>; then: unknown; says: () => string[] };
  const presses: [string, Twice][] = [
    ["Join now on a meeting going on", {
      route: "POST /meetings/join",
      press: async () => (await open(), row("ev_live").querySelector<HTMLElement>('[data-testid="meeting-row-join"]')!),
      then: { provider: "feishu", join_id: "j1", state: "waiting" },
      says: () => [],
    }],
    ["Book on a meeting", {
      route: "POST /meetings/bookings",
      press: async () => (await open(), row("ev_review").querySelector<HTMLElement>('[data-testid="meeting-row-book"]')!),
      then: { ...ONCE, overlaps: [] },
      says: () => [t("recording.meetings_booked_toast")],
    }],
    ["Book on a pasted meeting with a time", {
      route: "POST /meetings/bookings",
      press: async () => {
        await open();
        await type('[data-testid="meetings-input"]', "https://meetings.example.com/j/123456789");
        await type('[data-testid="meetings-when"]', "2030-01-02T09:30");
        return q<HTMLElement>('[data-testid="meetings-paste-go"]')!;
      },
      then: { ...ONCE, overlaps: [] },
      says: () => [t("recording.meetings_booked_toast")],
    }],
    ["Cancel on a booking", {
      route: "DELETE /meetings/bookings/bk_once",
      press: async () => {
        answer("GET /meetings/bookings", { bookings: [{ ...ONCE, overlaps: [] }] });
        await open();
        await click('[data-testid="meetings-tab-booked"]');
        return q<HTMLElement>('[data-testid="booking-row"][data-booking="bk_once"] [data-testid="booking-cancel"]')!;
      },
      then: { bookings: [] },
      says: () => [],
    }],
    ["Cancel on a join that waits", {
      route: "DELETE /meetings/joins/j_wait",
      press: async () => {
        answer("POST /meetings/join", { provider: "feishu", join_id: "j_wait", state: "waiting" });
        await open();
        await click(row("ev_live").querySelector<HTMLElement>('[data-testid="meeting-row-join"]')!);
        await flush();
        return q<HTMLElement>('[data-testid="meeting-join-cancel"]')!;
      },
      then: { provider: "feishu", join_id: "j_wait", state: "cancelled" },
      says: () => [],
    }],
    ["Allow on a provider's calendar", {
      route: "POST /meetings/calendar-grant",
      press: async () => {
        answer("GET /meetings/upcoming", { providers: [{ provider: "feishu", calendar: "needs_grant" }], events: [], until: at(14 * DAY) });
        await open();
        return q<HTMLElement>('[data-testid="meetings-grant-allow"]')!;
      },
      then: { link: "https://accounts.example.com/verify?code=1" },
      says: () => [],
    }],
  ];

  it.each(presses)("sends %s once when it is pressed twice before it shows busy, and says nothing of the second", async (_name, c) => {
    const [method, path] = c.route.split(" ");
    const release = hold(c.route);
    const button = await c.press();
    await act(async () => {
      button.click();
      button.click();
    });
    expect(calls(method, path)).toHaveLength(1);
    await release(c.then);
    await flush();
    expect(calls(method, path)).toHaveLength(1);
    expect(toasts).toEqual(c.says());
  });

  it("offers Join now again as soon as a waiting join is cancelled, though the meetings were read while it waited", async () => {
    // a reload while the assistant waits: the join is kept, and the hub's list says it waits for that meeting
    localStorage.setItem("persona.meetings.join", JSON.stringify({
      request: { provider: "feishu", event_id: "ev_live" }, title: "Weekly sync", provider: "feishu", join_id: "j_kept",
    }));
    const other = ev({ event_id: "ev_other_live", title: "Retro", start: at(-5), end: at(40), in_progress: true });
    answer("GET /meetings/upcoming", { ...UPCOMING, events: [{ ...LIVE, join_state: "waiting" }, other] });
    answer("GET /meetings/joins/j_kept", { provider: "feishu", join_id: "j_kept", state: "waiting" });
    answer("DELETE /meetings/joins/j_kept", { provider: "feishu", join_id: "j_kept", state: "cancelled" });
    await open();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("waiting");
    const joinOther = () => row("ev_other_live").querySelector<HTMLButtonElement>('[data-testid="meeting-row-join"]')!;
    expect(joinOther().disabled).toBe(true);
    const reads = calls("GET", "/meetings/upcoming").length;
    const reread = hold("GET /meetings/upcoming"); // the hub's list after the cancel, not in yet
    await click('[data-testid="meeting-join-cancel"]');
    await flush();
    expect(q('[data-testid="meeting-join"]')).toBeNull();
    expect(joinOther().disabled).toBe(false);
    expect(q('[data-testid="meetings-join-blocked"]')).toBeNull();
    expect(calls("GET", "/meetings/upcoming")).toHaveLength(reads + 1);
    await reread({ ...UPCOMING, events: [LIVE, other] });
    expect(joinOther().disabled).toBe(false);
  });

  it("offers Join now again once the hub says a waiting join failed, and reads the meetings again", async () => {
    localStorage.setItem("persona.meetings.join", JSON.stringify({
      request: { provider: "feishu", event_id: "ev_live" }, title: "Weekly sync", provider: "feishu", join_id: "j_kept",
    }));
    const other = ev({ event_id: "ev_other_live", title: "Retro", start: at(-5), end: at(40), in_progress: true });
    let waits = true;
    answer("GET /meetings/upcoming", () => ({ ...UPCOMING, events: [waits ? { ...LIVE, join_state: "waiting" } : LIVE, other] }));
    // read at once after the reload: the meeting never started
    answer("GET /meetings/joins/j_kept", () => {
      waits = false;
      return { provider: "feishu", join_id: "j_kept", state: "failed", message: "The meeting never started.", retryable: true };
    });
    await open();
    await flush();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("failed");
    await click('[data-testid="meeting-join-dismiss"]');
    expect(row("ev_other_live").querySelector<HTMLButtonElement>('[data-testid="meeting-row-join"]')!.disabled).toBe(false);
    expect(row("ev_live").querySelector('[data-testid="meeting-row-waiting"]')).toBeNull();
  });

  it("keeps Join now off after the assistant got into a meeting and its card was closed: the meetings are read again", async () => {
    const other = ev({ event_id: "ev_other_live", title: "Retro", start: at(-5), end: at(40), in_progress: true });
    let joined = false;
    answer("GET /meetings/upcoming", () => ({ ...UPCOMING, events: [joined ? { ...LIVE, join_state: "joined" } : LIVE, other] }));
    answer("POST /meetings/join", () => {
      joined = true;
      return { provider: "feishu", join_id: "j_in", state: "joined", recording_id: "rec-in" };
    });
    await open();
    await click(row("ev_live").querySelector<HTMLElement>('[data-testid="meeting-row-join"]')!);
    await flush();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("joined");
    await click('[data-testid="meeting-join-dismiss"]');
    expect(row("ev_live").querySelector('[data-testid="meeting-row-in"]')).not.toBeNull();
    expect(row("ev_other_live").querySelector<HTMLButtonElement>('[data-testid="meeting-row-join"]')!.disabled).toBe(true);
  });

  it("never brings back a booking cancelled while the first read of the bookings was still out", async () => {
    answer("GET /meetings/upcoming", { ...UPCOMING, events: [LIVE, { ...STANDUP, booking_id: "bk_series", booking_repeat: "series" }, REVIEW] });
    const slow = hold("GET /meetings/bookings");
    answer("DELETE /meetings/bookings/bk_series", { bookings: [] });
    await open();
    await click(row("ev_standup_1").querySelector<HTMLElement>('[data-testid="meeting-row-manage"]')!);
    await click(menuItem(t("recording.meetings_cancel_series")));
    await click(menuItem(t("recording.meetings_cancel_series_confirm")));
    await flush();
    expect(calls("DELETE", "/meetings/bookings/bk_series")).toHaveLength(1);
    await slow({ bookings: [SERIES] }); // the list from before the cancel
    await flush();
    await click('[data-testid="meetings-tab-booked"]');
    expect(qa('[data-testid="booking-row"]')).toHaveLength(0);
    expect(q('[data-testid="bookings-empty"]')).not.toBeNull();
  });

  // The hub's bookings as it holds them: every read answers what it holds when the read arrives.
  const OTHER_ONCE: MeetingBooking = { ...ONCE, id: "bk_other" as never, meeting_display: "987 654 321", overlaps: [] };
  const BOOKED_REVIEW: MeetingBooking = {
    id: "bk_review" as never, provider: "feishu" as never, repeat: "once", source: "owner", title: "Design review", created_at: at(0),
    next: { event_id: "ev_review" as never, start: REVIEW.start, end: REVIEW.end },
  };
  const shownBookings = () => qa('[data-testid="booking-row"]').map((r) => r.getAttribute("data-booking"));

  it("never brings back a booking whose cancel was answered first, when two cancels are answered out of order", async () => {
    let atHub: MeetingBooking[] = [{ ...ONCE, overlaps: [] }, OTHER_ONCE];
    answer("GET /meetings/bookings", () => ({ bookings: atHub }));
    await open();
    await click('[data-testid="meetings-tab-booked"]');
    const first = hold("DELETE /meetings/bookings/bk_once");
    await click('[data-testid="booking-row"][data-booking="bk_once"] [data-testid="booking-cancel"]');
    const second = hold("DELETE /meetings/bookings/bk_other");
    await click('[data-testid="booking-row"][data-booking="bk_other"] [data-testid="booking-cancel"]');
    // the hub cancels bk_once, then bk_other; bk_other's answer comes first
    const afterFirst = [OTHER_ONCE];
    atHub = [];
    await second({ bookings: [] });
    expect(shownBookings()).toEqual([]);
    await first({ bookings: afterFirst }); // older than the list shown: bk_other is in it
    await flush();
    expect(shownBookings()).toEqual([]);
    expect(q('[data-testid="bookings-empty"]')).not.toBeNull();
  });

  it.each([
    ["before", true],
    ["after", false],
  ] as const)("keeps a booking made while a cancel was out, its read answered %s the cancel", async (_when, readFirst) => {
    let atHub: MeetingBooking[] = [{ ...ONCE, overlaps: [] }];
    answer("GET /meetings/bookings", () => ({ bookings: atHub }));
    answer("POST /meetings/bookings", () => {
      atHub = [...atHub, BOOKED_REVIEW];
      return BOOKED_REVIEW;
    });
    await open();
    await click('[data-testid="meetings-tab-booked"]');
    const cancel = hold("DELETE /meetings/bookings/bk_once");
    await click('[data-testid="booking-row"][data-booking="bk_once"] [data-testid="booking-cancel"]');
    atHub = []; // the hub cancelled bk_once at once; its answer is slow
    await click('[data-testid="meetings-tab-upcoming"]');
    const bookRead = hold("GET /meetings/bookings"); // the read the booking sends
    await click(row("ev_review").querySelector<HTMLElement>('[data-testid="meeting-row-book"]')!);
    await flush();
    expect(calls("POST", "/meetings/bookings")).toHaveLength(1);
    answer("GET /meetings/bookings", () => ({ bookings: atHub })); // later reads answer at once
    if (readFirst) await bookRead({ bookings: [BOOKED_REVIEW] });
    await cancel({ bookings: [] }); // the hub's list when it cancelled: before the booking
    if (!readFirst) await bookRead({ bookings: [BOOKED_REVIEW] });
    await flush();
    await click('[data-testid="meetings-tab-booked"]');
    expect(shownBookings()).toEqual(["bk_review"]);
  });

  it("still takes the first read of the bookings when a cancel sent meanwhile failed", async () => {
    answer("GET /meetings/upcoming", { ...UPCOMING, events: [LIVE, { ...STANDUP, booking_id: "bk_series", booking_repeat: "series" }, REVIEW] });
    const slow = hold("GET /meetings/bookings");
    answer("DELETE /meetings/bookings/bk_series", new Error("offline"));
    await open();
    await click(row("ev_standup_1").querySelector<HTMLElement>('[data-testid="meeting-row-manage"]')!);
    await click(menuItem(t("recording.meetings_cancel_series")));
    await click(menuItem(t("recording.meetings_cancel_series_confirm")));
    await flush();
    expect(calls("DELETE", "/meetings/bookings/bk_series")).toHaveLength(1);
    await slow({ bookings: [SERIES] });
    await click('[data-testid="meetings-tab-booked"]');
    expect(shownBookings()).toEqual(["bk_series"]);
  });

  it("keeps Cancel busy and sends one cancel when a read of the waiting join comes back while the cancel is out", async () => {
    localStorage.setItem("persona.meetings.join", JSON.stringify({
      request: { provider: "feishu", event_id: "ev_live" }, title: "Weekly sync", provider: "feishu", join_id: "j_kept",
    }));
    const poll = hold("GET /meetings/joins/j_kept"); // read at once after the reload
    await open();
    expect(calls("GET", "/meetings/joins/j_kept")).toHaveLength(1);
    const cancel = hold("DELETE /meetings/joins/j_kept");
    const button = () => q<HTMLButtonElement>('[data-testid="meeting-join-cancel"]')!;
    await click(button());
    await poll({ provider: "feishu", join_id: "j_kept", state: "waiting" });
    expect(button().disabled).toBe(true);
    await click(button());
    expect(calls("DELETE", "/meetings/joins/j_kept")).toHaveLength(1);
    await cancel({ provider: "feishu", join_id: "j_kept", state: "cancelled" });
    await flush();
    expect(calls("DELETE", "/meetings/joins/j_kept")).toHaveLength(1);
    expect(q('[data-testid="meeting-join"]')).toBeNull();
    expect(toasts).toEqual([]);
  });

  it("never brings the wait back when a read of the join sent before a late cancel answers after it", async () => {
    localStorage.setItem("persona.meetings.join", JSON.stringify({
      request: { provider: "feishu", event_id: "ev_live" }, title: "Weekly sync", provider: "feishu", join_id: "j_late",
    }));
    const poll = hold("GET /meetings/joins/j_late"); // read at once after the reload
    answer("DELETE /meetings/joins/j_late", { provider: "feishu", join_id: "j_late", state: "joined", recording_id: "rec-late" });
    await open();
    await click('[data-testid="meeting-join-cancel"]');
    await flush();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("joined");
    await poll({ provider: "feishu", join_id: "j_late", state: "waiting" });
    await flush();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("joined");
    expect(q('[data-testid="meeting-join"] [role="status"]')?.textContent).toBe(t("recording.meetings_cancel_late"));
    expect(q('[data-testid="meeting-join-cancel"]')).toBeNull();
    expect(localStorage.getItem("persona.meetings.join")).toBeNull();
    expect(calls("DELETE", "/meetings/joins/j_late")).toHaveLength(1);
  });

  it("still takes a read of the join that answers after a cancel the hub answered still waiting", async () => {
    localStorage.setItem("persona.meetings.join", JSON.stringify({
      request: { provider: "feishu", event_id: "ev_live" }, title: "Weekly sync", provider: "feishu", join_id: "j_wait",
    }));
    const poll = hold("GET /meetings/joins/j_wait"); // read at once after the reload
    answer("DELETE /meetings/joins/j_wait", { provider: "feishu", join_id: "j_wait", state: "waiting" });
    await open();
    await click('[data-testid="meeting-join-cancel"]');
    await flush();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("waiting");
    await poll({ provider: "feishu", join_id: "j_wait", state: "joined", recording_id: "rec-wait" });
    await flush();
    expect(q('[data-testid="meeting-join"]')?.getAttribute("data-phase")).toBe("joined");
    expect(q('[data-testid="meeting-join-open"]')).not.toBeNull();
  });

  it("names no other meeting for an overlap when the other booking's next meeting is at another time", async () => {
    // bk_series' next is tomorrow at 10:00; the review it overlaps is in three days at 14:00 (a meeting not read here)
    answer("GET /meetings/upcoming", { ...UPCOMING, events: [LIVE, { ...REVIEW, overlaps: ["bk_series" as never] }] });
    answer("GET /meetings/bookings", { bookings: [SERIES] });
    await open();
    expect(row("ev_review").querySelector('[data-testid="meeting-row-overlap"]')?.textContent).toBe(t("recording.meetings_overlaps_unbooked"));
  });

  it("reads a source it does not know as the owner's, and offers no cancel of a booking whose scope it does not know", async () => {
    answer("GET /meetings/bookings", { bookings: [{ ...ONCE, overlaps: [], source: "calendar_sync", repeat: "every_other" }] });
    await open();
    await click('[data-testid="meetings-tab-booked"]');
    const booking = q('[data-testid="booking-row"]')!;
    expect(booking.querySelector('[data-testid="booking-source"]')?.textContent).toBe(t("recording.meetings_source_owner"));
    expect(booking.textContent).not.toContain(t("recording.meetings_once"));
    expect(booking.querySelector<HTMLButtonElement>('[data-testid="booking-cancel"]')!.disabled).toBe(true);
    expect(booking.querySelector('[data-testid="booking-skip"]')).toBeNull();
  });
});

describe("the day headings", () => {
  it("moves Today and Tomorrow on at midnight while the page stays open", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const night = new Date();
    night.setHours(23, 59, 30, 0);
    vi.setSystemTime(night);
    const early = new Date(night);
    early.setDate(early.getDate() + 1);
    early.setHours(0, 30, 0, 0);
    const call = ev({ event_id: "ev_early", title: "Early call", start: early.toISOString(), end: new Date(early.getTime() + 30 * 60_000).toISOString() });
    answer("GET /meetings/upcoming", { ...UPCOMING, events: [call] });
    // the meetings recorded elsewhere can't be read (the hub out of reach): nothing else on the page draws it again
    answer("GET /recordings", new Error("offline"));
    await open();
    const heading = () => q('[data-testid="meetings-day"] h3')?.firstChild?.textContent;
    expect(heading()).toBe(t("recording.meetings_tomorrow"));
    await act(async () => vi.advanceTimersByTime(60_000));
    expect(heading()).toBe(t("recording.meetings_today"));
  });
});
