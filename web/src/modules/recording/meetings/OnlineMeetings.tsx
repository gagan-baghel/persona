// The Meetings page's online meetings (docs/web/web.md "Meetings", Online meetings; meeting-join.ts): on a hub that lists
// `meetings_join`, one card with two views. Upcoming: the owner's online meetings by day (14 days, then 14 more at a
// time), each with its times, title (on two lines when long), organizer, one badge for what is booked of it (or that it
// repeats), the provider's small label when there is more than one, and where the assistant is in it (the hub's
// join_state, never the schedule), and one action: Join now while it goes on, Book before it (for a repeating one, only
// this meeting or every meeting in the series), or Manage a booked one (the scope the hub says it covers). An overlap
// names the other meeting and which of the two the assistant joins. A provider whose calendar Persona may not read yet
// offers its one-tap authorization as a link; a meeting link or number is pasted with an optional start time (none:
// join now), reached from the header's Use a link. Booked: every booking by its next meeting, with its source, the
// assistant's join of it, Skip (a series' next meeting) and Cancel (the scope it was shown with); a list that could not
// be read says so, and nothing in it is cancelled meanwhile. Over both, the join asked for now: joining, in the meeting,
// waiting for it to start (Cancel, which shows where the join really is after), or failed in the hub's words with what
// the hub says to offer. While one is under way no other join now is asked from anywhere on the page (booking ahead
// still is). Pages outside Persona are links the owner taps, never a tab opened after an answer comes: Safari and iOS
// block those.
//
// The card is one optional entry of the Meetings page, `module/recording/online-meetings`
// (views/meetings/online-meetings-placements.ts): hidden until the owner turns it on in Settings › Labs › Integrations,
// and every control in it is bound to that entry and shown only under it, so none of them is reachable while it is
// hidden. Retry, Dismiss, expanding a title or the passcode, cancelling a join that waits and opening Settings stay
// plain. Each write is sent once until it is answered (meeting-join.ts): a second press meanwhile sends nothing.
import { useEffect, useId, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { formatDate, t } from "../../../i18n";
import type { MeetingBooking, MeetingBookingRepeat, MeetingBookingSource, MeetingOccurrence, MeetingProviderStatus } from "../../../lib/meetings-wire";
import { navigate } from "../../../lib/router";
import { integrationHref } from "../../../lib/settings-href";
import { useStore } from "../../../lib/store";
import { usePublicUIPlacements } from "../../../lib/ui-placements-client";
import type { UIPlacementFormFactor } from "../../../lib/ui-placements-projection";
import { PHONE, useMedia } from "../../../lib/viewport";
import { Button, cx, IconButton, Menu, Pill, SECRET_INPUT, Spinner, toast, useMenu, useNow, type MenuItem } from "../../../ui/atoms";
import { DisclosureBody, DisclosureHeader } from "../../../ui/DisclosureSection";
import { Icon } from "../../../ui/icons";
import { Segmented } from "../../../views/assistant/parts";
import { ONLINE_MEETINGS, projectOnlineMeetings } from "../../../views/meetings/online-meetings-placements";
import {
  askCalendarGrant, book, bookKey, byDay, cancelBooking, cancelJoin, dayTitle, grantKey, hm, assistantHeld, joinNow, leaveJoin, MAX_PAGES,
  MEETINGS_JOIN_FEATURE, meetingsState, PAGE_DAYS, PASSCODE_MAX, pollJoin, providerName, readBookings, readMore, readUpcoming,
  retryJoin, skipBooking, subscribeMeetings, TYPED_KEY, typedStart, WAITING_POLL_MS, whenLabel, type CancelResult, type JoinView,
  type MeetingsState,
} from "./meeting-join";

/** While the owner allows the calendar at the provider, the meetings are read again this often, for this long. */
const GRANT_POLL_MS = 5_000;
const GRANT_WAIT_MS = 10 * 60_000;

/** A meeting's passcode is a one-off secret, never offered to save or filled in (password managers included). */
const PASSCODE_FIELD = { ...SECRET_INPUT, type: "password", autoComplete: "off", maxLength: PASSCODE_MAX } as const;
const FIELD = "h-9 rounded-control bg-field px-3 text-meta text-ink outline-none placeholder:text-ink-3 max-sm:h-11";
/** A button's hit area on a phone: about 44 px tall. */
const TOUCH = "max-sm:min-h-11";

export function useMeetings(): MeetingsState {
  return useSyncExternalStore(subscribeMeetings, meetingsState, meetingsState);
}

/** Some provider can join meetings here: the hello lists it, and the hub has not said otherwise since. */
export function useMeetingsJoinOn(): boolean {
  const listed = useStore((s) => s.features.includes(MEETINGS_JOIN_FEATURE));
  const off = useMeetings().off;
  return listed && !off;
}

/** What the card's placement is read from: the owner's layout and this window's form factor. */
function usePlacementInputs(): [ReturnType<typeof usePublicUIPlacements>, UIPlacementFormFactor] {
  return [usePublicUIPlacements(), useMedia(PHONE) ? "compact" : "regular"];
}

/** The card shows: the owner has it on (its placement), and some provider can join meetings here. */
export function useOnlineMeetingsShown(): boolean {
  const [placements, formFactor] = usePlacementInputs();
  const shown = useMemo(() => projectOnlineMeetings(placements, formFactor).shown, [placements, formFactor]);
  return useMeetingsJoinOn() && shown;
}

type View = "upcoming" | "booked";

/** The meetings come from more than one provider: each shows its provider's small label. */
const manyProviders = (s: MeetingsState) => s.upcoming.state === "ready" && new Set(s.upcoming.providers.map((p) => p.provider)).size > 1;

/** The card: only while the owner has it on (its placement) and on a hub that can join online meetings. */
export function OnlineMeetings() {
  const [placements, formFactor] = usePlacementInputs();
  const placed = useMemo(() => projectOnlineMeetings(placements, formFactor), [placements, formFactor]);
  const on = useMeetingsJoinOn() && placed.shown;
  const s = useMeetings();
  const [view, setView] = useState<View>("upcoming");
  const headingId = useId();
  const paste = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (!on) return;
    void readUpcoming();
    void readBookings();
    const shown = () => {
      if (document.visibilityState !== "visible") return;
      void readUpcoming(true);
      void readBookings();
    };
    document.addEventListener("visibilitychange", shown);
    return () => document.removeEventListener("visibilitychange", shown);
  }, [on]);
  useWaitingPoll(on ? s.join : null);
  const toPaste = () => {
    setView("upcoming");
    requestAnimationFrame(() => {
      paste.current?.scrollIntoView?.({ block: "center" });
      paste.current?.focus();
    });
  };
  const count = s.bookings?.length ?? 0;
  return placed.shown && on ? (
    <section data-testid="online-meetings" aria-labelledby={headingId} className="flex flex-col gap-3 rounded-card bg-surface p-4 shadow-card">
      <header className="flex min-w-0 items-start gap-3">
        <span aria-hidden className="flex size-9 shrink-0 items-center justify-center rounded-full bg-accent-tint text-accent-ink">
          <Icon name="video" size={17} />
        </span>
        <div className="min-w-0 flex-1">
          <h2 id={headingId} className="text-card-title font-semibold text-ink">{t("recording.meetings_title")}</h2>
          <p className="text-label leading-snug text-ink-3">{t("recording.meetings_subtitle")}</p>
        </div>
        <Button tone="secondary" size="sm" icon="link" testId="meetings-use-link" data-ui-placement={ONLINE_MEETINGS} className={TOUCH} onClick={toPaste}>
          {t("recording.meetings_use_link")}
        </Button>
      </header>
      {s.join && <JoinCard join={s.join} labels={manyProviders(s)} />}
      {/* a segment a finger hits on a phone: about 44 px tall */}
      <div className="max-sm:[&_[role=radio]]:min-h-11">
        <Segmented
          value={view}
          onChange={setView}
          label={t("recording.meetings_views")}
          testId="meetings-views"
          data-ui-placement={ONLINE_MEETINGS}
          options={[
            { v: "upcoming", label: t("recording.meetings_tab_upcoming"), testId: "meetings-tab-upcoming" },
            { v: "booked", label: count ? t("recording.meetings_tab_booked_count", { count }) : t("recording.meetings_tab_booked"), testId: "meetings-tab-booked" },
          ]}
        />
      </div>
      {view === "upcoming" ? <UpcomingView s={s} paste={paste} /> : <BookedView s={s} />}
    </section>
  ) : null;
}

// ---- upcoming ----

function UpcomingView({ s, paste }: { s: MeetingsState; paste: React.RefObject<HTMLInputElement | null> }) {
  const [placements, formFactor] = usePlacementInputs();
  const placed = useMemo(() => projectOnlineMeetings(placements, formFactor), [placements, formFactor]);
  const up = s.upcoming;
  const retry = () => void readUpcoming();
  return (
    <div data-testid="meetings-upcoming" data-state={up.state} className="flex flex-col gap-3">
      {up.state === "loading" ? (
        <p role="status" className="flex items-center gap-2 px-1 py-2 text-meta text-ink-3">
          <Spinner size={12} />
          {t("recording.meetings_loading")}
        </p>
      ) : up.state === "failed" ? (
        <div data-testid="meetings-load-failed" className="flex items-center gap-2 rounded-control bg-orange-tint px-3 py-2.5">
          <Icon name="warning" size={15} className="shrink-0 text-orange" />
          <p className="min-w-0 flex-1 text-meta text-ink">{t("recording.meetings_load_failed")}</p>
          <Button tone="secondary" size="sm" icon="retry" testId="meetings-retry" className={TOUCH} onClick={retry}>{t("recording.meetings_retry")}</Button>
        </div>
      ) : (
        <>
          <ProviderNotes providers={up.providers} />
          <Days s={s} />
        </>
      )}
      {placed.shown && <PasteMeeting s={s} field={paste} data-ui-placement={ONLINE_MEETINGS} />}
    </div>
  );
}

function ProviderNotes({ providers }: { providers: MeetingProviderStatus[] }) {
  // the providers whose page the owner opened from here: theirs says Open again
  const [opened, setOpened] = useState<ReadonlySet<string>>(() => new Set());
  const pending = providers.some((p) => p.calendar === "needs_grant" && p.grant_pending);
  useEffect(() => {
    if (!pending) return;
    const until = Date.now() + GRANT_WAIT_MS;
    let timer: ReturnType<typeof setTimeout>;
    const tick = () => {
      if (Date.now() > until) return;
      if (document.visibilityState === "visible") void readUpcoming(true);
      timer = setTimeout(tick, GRANT_POLL_MS);
    };
    timer = setTimeout(tick, GRANT_POLL_MS);
    return () => clearTimeout(timer);
  }, [pending, opened]);
  const notes = providers.filter((p) => p.calendar !== "ready");
  if (!notes.length) return null;
  return (
    <div className="flex flex-col gap-2">
      {notes.map((p) =>
        p.calendar === "needs_grant" ? (
          <GrantRow key={p.provider} p={p} onTap={() => setOpened((was) => new Set(was).add(p.provider))} tapped={opened.has(p.provider)} />
        ) : (
          <p key={p.provider} data-testid="meetings-calendar-unavailable" data-provider={p.provider} className="flex items-start gap-2 rounded-control bg-field px-3 py-2.5 text-label text-ink-2">
            <Icon name="calendar" size={14} className="mt-0.5 shrink-0 text-ink-3" />
            {t("recording.meetings_calendar_unavailable", { provider: providerName(p.provider) })}
          </p>
        ),
      )}
    </div>
  );
}

function GrantRow({ p, onTap, tapped }: { p: MeetingProviderStatus; onTap: () => void; tapped: boolean }) {
  const [placements, formFactor] = usePlacementInputs();
  const placed = useMemo(() => projectOnlineMeetings(placements, formFactor), [placements, formFactor]);
  // asked once until it is answered: a second press meanwhile sends nothing (askCalendarGrant)
  const asking = Boolean(useMeetings().busy[grantKey(p.provider)]);
  const name = providerName(p.provider);
  const pending = Boolean(p.grant_pending && p.grant_link);
  const allow = async () => {
    try {
      await askCalendarGrant(p.provider);
    } catch {
      toast(t("recording.meetings_grant_failed"), "error");
    }
  };
  return (
    <div data-testid="meetings-grant" data-provider={p.provider} data-pending={pending || undefined} className="flex flex-wrap items-center gap-3 rounded-control bg-field px-3 py-2.5">
      <span aria-hidden className="flex size-8 shrink-0 items-center justify-center rounded-full bg-surface text-ink-2 shadow-hairline">
        {pending ? <Spinner size={14} /> : <Icon name="calendar" size={16} />}
      </span>
      <span role={pending ? "status" : undefined} className="min-w-0 flex-1 basis-40">
        <span className="block text-meta font-medium text-ink">
          {pending ? t("recording.meetings_grant_pending_title", { provider: name }) : t("recording.meetings_grant_title", { provider: name })}
        </span>
        <span className="block text-label text-ink-3">
          {pending ? t("recording.meetings_grant_pending_detail") : t("recording.meetings_grant_detail")}
        </span>
      </span>
      {placed.shown && (pending && p.grant_link ? (
        // a link the owner taps: a tab opened once the hub answered is one Safari blocks
        <Button tone={tapped ? "secondary" : "primary"} size="sm" icon="external" href={p.grant_link} testId="meetings-grant-open" data-ui-placement={ONLINE_MEETINGS} className={TOUCH} onClick={onTap}>
          {tapped ? t("recording.meetings_grant_open_again") : t("recording.meetings_grant_open", { provider: name })}
        </Button>
      ) : (
        <Button tone="primary" size="sm" busy={asking} testId="meetings-grant-allow" data-ui-placement={ONLINE_MEETINGS} className={TOUCH} onClick={() => void allow()}>{t("recording.meetings_grant_allow")}</Button>
      ))}
    </div>
  );
}


function Days({ s }: { s: MeetingsState }) {
  const [placements, formFactor] = usePlacementInputs();
  const placed = useMemo(() => projectOnlineMeetings(placements, formFactor), [placements, formFactor]);
  // drawn again each minute: a page left open past midnight moves Today and Tomorrow on
  const now = new Date(useNow(60_000));
  const up = s.upcoming;
  if (up.state !== "ready") return null;
  const ready = up.providers.some((p) => p.calendar === "ready");
  if (!ready) return null;
  const days = byDay(up.events, now);
  const shownDays = up.pages * PAGE_DAYS;
  const until = up.until ? new Date(up.until) : null;
  // the provider's label only when the meetings come from more than one
  const labels = manyProviders(s);
  const showMore = () => void readMore().catch(() => toast(t("recording.meetings_load_failed"), "error"));
  // the next days, under the last one shown
  const more = placed.shown && up.until && up.pages < MAX_PAGES && (
    <div className="flex flex-wrap items-center justify-between gap-2 px-1">
      <span className="text-label text-ink-3">
        {until && !Number.isNaN(until.getTime()) ? t("recording.meetings_shown_until", { date: formatDate(until, { month: "short", day: "numeric" }) }) : ""}
      </span>
      <Button tone="quiet" size="sm" icon="chevron-down" busy={up.more} testId="meetings-more" data-ui-placement={ONLINE_MEETINGS} className={TOUCH} onClick={showMore}>
        {t("recording.meetings_show_next", { days: PAGE_DAYS })}
      </Button>
    </div>
  );
  return (
    <div className="flex flex-col gap-3">
      {days.length === 0 ? (
        <div data-testid="meetings-empty" className="flex flex-col items-center gap-1 px-4 py-6 text-center">
          <Icon name="calendar" size={20} className="text-ink-3" />
          <p className="text-meta font-medium text-ink-2">{t("recording.meetings_empty", { days: shownDays })}</p>
          <p className="text-label text-ink-3">{t("recording.meetings_empty_hint")}</p>
        </div>
      ) : (
        days.map((d) => {
          const { title, detail } = dayTitle(d.date, now);
          return (
            <section key={d.key} data-testid="meetings-day" aria-label={detail ? `${title}, ${detail}` : title} className="flex flex-col">
              <h3 className="flex items-baseline gap-1.5 px-1 pb-1 text-label font-semibold text-ink-2">
                {title}
                {detail && <span className="font-normal text-ink-3">{detail}</span>}
              </h3>
              <ul className="flex flex-col">
                {d.events.map((e) => ({ key: `${e.provider}:${e.event_id}`, e })).map((row) => (
                  <MeetingRow key={row.key} e={row.e} s={s} labels={labels} />
                ))}
              </ul>
            </section>
          );
        })
      )}
      {more}
    </div>
  );
}

const titleOf = (e: Pick<MeetingOccurrence, "title">) => (e.title ?? "").trim() || t("recording.meetings_untitled");

/** A meeting's title on up to two lines; tapped, the whole of it (two that start alike still read apart). */
function TitleText({ text, testId }: { text: string; testId: string }) {
  const [open, setOpen] = useState(false);
  const toggleExpanded = () => setOpen((o) => !o);
  return (
    <button
      type="button"
      data-testid={testId}
      aria-expanded={open}
      title={text}
      onClick={toggleExpanded}
      className={cx("min-w-0 break-words text-left text-meta font-medium text-ink", !open && "line-clamp-2")}
    >
      {text}
    </button>
  );
}

/** A booking's name as the list shows it: its title, else its meeting's number. */
function bookingName(b: MeetingBooking): string {
  return b.title?.trim() || (b.meeting_display ? t("recording.meetings_typed_title", { meeting: b.meeting_display }) : t("recording.meetings_untitled"));
}

const spanOverlaps = (a: { start: string; end?: string }, b: { start: string; end?: string }) => {
  const as = Date.parse(a.start), bs = Date.parse(b.start);
  const ae = a.end ? Date.parse(a.end) : as + 3_600_000, be = b.end ? Date.parse(b.end) : bs + 3_600_000;
  return as < be && bs < ae;
};

/** The first other meeting among bookings ids that overlaps span, named with its start ("“Design” at 10:00"); "" when
 *  none of them is shown here. */
function otherMeeting(ids: readonly string[] | undefined, s: MeetingsState, span: { start: string; end?: string }, self?: string): string {
  const events = s.upcoming.state === "ready" ? s.upcoming.events : [];
  for (const id of ids ?? []) {
    const ev = events.find((x) => x.booking_id === id && x.event_id !== self && spanOverlaps(x, span));
    if (ev) return t("recording.meetings_other", { title: titleOf(ev), time: hm(ev.start) });
    const b = s.bookings?.find((x) => x.id === id);
    if (b?.next && b.next.event_id !== self && spanOverlaps(b.next, span)) return t("recording.meetings_other", { title: bookingName(b), time: hm(b.next.start) });
  }
  return "";
}

/** What an overlap line says: the other meeting and which of the two the assistant joins (the hub's rule). */
function overlapWords(ids: readonly string[] | undefined, firstOfThem: boolean | undefined, booked: boolean, s: MeetingsState,
  span: { start: string; end?: string }, self?: string): string {
  const other = otherMeeting(ids, s, span, self);
  if (!other) return booked ? t("recording.meetings_overlaps_booked") : t("recording.meetings_overlaps_unbooked");
  return firstOfThem ? t("recording.meetings_overlap_first", { other }) : t("recording.meetings_overlap_second", { other });
}

/** Where the assistant is in meeting e: the hub's join of it, or the join asked here for it. */
function liveState(e: MeetingOccurrence, s: MeetingsState): "in" | "waiting" | "joining" | "now" | null {
  const mine = s.join && s.join.request.event_id === e.event_id && (!s.join.request.provider || s.join.request.provider === e.provider) ? s.join.phase : null;
  if (e.join_state === "joined" || mine === "joined") return "in";
  if (e.join_state === "waiting" || mine === "waiting") return "waiting";
  if (mine === "joining") return "joining";
  return e.in_progress ? "now" : null;
}

/** A menu row bound to the card's placement. */
type BoundMenuItem = MenuItem & { placementId: typeof ONLINE_MEETINGS };
const boundRows = (rows: BoundMenuItem[]): MenuItem[] => rows;

/** One meeting, and its one action: Join now while it goes on, Book before it (this one or the whole series for a
 *  repeating one), and a booked one's own choices, by the scope the hub says its booking covers. */
function MeetingRow({ e, s, labels }: { e: MeetingOccurrence; s: MeetingsState; labels: boolean }) {
  const [placements, formFactor] = usePlacementInputs();
  const placed = useMemo(() => projectOnlineMeetings(placements, formFactor), [placements, formFactor]);
  const menu = useMenu();
  const booked = Boolean(e.booking_id);
  const series = e.booking_repeat === "series";
  const organizer = !e.is_organizer && e.organizer_name?.trim() ? e.organizer_name.trim() : "";
  const overlaps = (e.overlaps?.length ?? 0) > 0;
  const live = liveState(e, s);
  const key = bookKey(e);
  const name = titleOf(e);
  const held = assistantHeld(s);
  // one badge for what is booked of it, or that it repeats
  const badge = booked
    ? series ? { tone: "green" as const, icon: "repeat", words: t("recording.meetings_booked_series") }
      : { tone: "green" as const, icon: "check", words: e.repeating ? t("recording.meetings_booked_single") : t("recording.meetings_booked_once") }
    : e.repeating ? { tone: undefined, icon: "repeat", words: t("recording.meetings_repeats") } : null;
  const doBook = async (repeat: MeetingBookingRepeat) => {
    const r = await book({ provider: e.provider, event_id: e.event_id, repeat }, key);
    if (!r) return; // asked already: its answer is the one said
    if (r.ok) bookedToast(r.booking);
    else toast(r.words || t("recording.meetings_book_failed"), "error");
  };
  const bookMeeting = () => void doBook("once");
  const bookThisOne = () => void doBook("once");
  const bookSeries = () => void doBook("series");
  const joinMeeting = () => void joinNow({ provider: e.provider, event_id: e.event_id }, (e.title ?? "").trim(), e.provider);
  const skipThisMeeting = async () => {
    if (!e.booking_id) return;
    skippedToast(await skipBooking(e.booking_id, e.event_id));
  };
  const cancelSeries = () => void (e.booking_id && cancelBooking(e.booking_id, "series").then(cancelToast));
  const cancelOnce = () => void (e.booking_id && cancelBooking(e.booking_id, "once").then(cancelToast));
  const openManage = menu.open;
  const chooseBooking = menu.open;
  return (
    <li>
      <div
        data-testid="meeting-row"
        data-event={e.event_id}
        data-booked={booked ? (series ? "series" : "once") : undefined}
        data-live={e.in_progress || undefined}
        data-state={live ?? undefined}
        className="grid grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-3 rounded-control px-2 py-2"
      >
        <span className="flex w-10 flex-col self-start pt-0.5 text-label leading-snug tabular-nums">
          <span className="text-ink">{hm(e.start)}</span>
          <span className="text-ink-3">{hm(e.end)}</span>
        </span>
        <span className="flex min-w-0 flex-col gap-0.5">
          <span className="flex min-w-0 items-start gap-1.5">
            <TitleText text={name} testId="meeting-row-title" />
            {e.private && (
              <span role="img" aria-label={t("recording.meetings_private")} title={t("recording.meetings_private")} className="mt-0.5 flex shrink-0 text-ink-3">
                <Icon name="lock" size={12} />
              </span>
            )}
          </span>
          <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-label text-ink-3">
            {live === "now" && (
              <span data-testid="meeting-row-now" className="flex shrink-0 items-center gap-1 font-medium text-green">
                <span aria-hidden className="size-1.5 rounded-full bg-green" />
                {t("recording.meetings_now")}
              </span>
            )}
            {live === "now" && held && (
              <span data-testid="meeting-row-held" className="flex min-w-0 items-start gap-1 text-orange">
                <Icon name="clock" size={11} className="mt-0.5 shrink-0" />
                {t("recording.meetings_join_held")}
              </span>
            )}
            {live === "waiting" && (
              <span data-testid="meeting-row-waiting" className="flex shrink-0 items-center gap-1 font-medium text-orange">
                <Icon name="clock" size={11} />
                {t("recording.meetings_live_waiting")}
              </span>
            )}
            {live === "joining" && (
              <span data-testid="meeting-row-joining" className="flex shrink-0 items-center gap-1 font-medium text-ink-2">
                <Spinner size={11} />
                {t("recording.meetings_live_joining")}
              </span>
            )}
            {live === "in" && (
              <span data-testid="meeting-row-in" className="flex shrink-0 items-center gap-1 font-medium text-red">
                <span aria-hidden className="size-1.5 rounded-full bg-red" />
                {t("recording.meetings_live_in")}
              </span>
            )}
            {organizer && <span className="min-w-0 truncate">{t("recording.meetings_organizer", { name: organizer })}</span>}
            {badge && (
              <Pill size="sm" tone={badge.tone} data-testid={booked ? "meeting-row-booked" : "meeting-row-repeats"}>
                <Icon name={badge.icon} size={11} stroke={2.2} className="mr-0.5" />
                {badge.words}
              </Pill>
            )}
            {labels && <Pill size="sm" tone="outline" data-testid="meeting-row-provider">{providerName(e.provider)}</Pill>}
          </span>
          {overlaps && (
            <span data-testid="meeting-row-overlap" className="flex items-start gap-1 text-label text-orange">
              <Icon name="warning" size={12} className="mt-0.5 shrink-0" />
              <span className="min-w-0">{overlapWords(e.overlaps, e.overlap_first, booked, s, e, e.event_id)}</span>
            </span>
          )}
        </span>
        {placed.shown && (booked ? (
          <Button
            tone="secondary"
            size="sm"
            busy={Boolean(e.booking_id && s.busy[e.booking_id])}
            // what the booking covers is not known (an older hub): nothing is offered that could cancel more than shown
            disabled={e.booking_repeat !== "series" && e.booking_repeat !== "once"}
            testId="meeting-row-manage"
            data-ui-placement={ONLINE_MEETINGS}
            aria-haspopup="menu"
            aria-label={t("recording.meetings_actions", { name })}
            className={TOUCH}
            onClick={openManage}
          >
            {t("recording.meetings_manage")}
            <Icon name="chevron-down" size={12} stroke={2.2} className="-mr-0.5 text-ink-3" />
          </Button>
        ) : e.in_progress ? (
          <Button tone="primary" size="sm" icon="video" testId="meeting-row-join" data-ui-placement={ONLINE_MEETINGS} className={TOUCH} disabled={held}
            title={held ? t("recording.meetings_join_blocked") : undefined}
            onClick={joinMeeting}>
            {t("recording.meetings_join_now")}
          </Button>
        ) : e.repeating ? (
          <Button tone="secondary" size="sm" busy={Boolean(s.busy[key])} testId="meeting-row-book" data-ui-placement={ONLINE_MEETINGS} aria-haspopup="menu" className={TOUCH} onClick={chooseBooking}>
            {t("recording.meetings_book")}
            <Icon name="chevron-down" size={12} stroke={2.2} className="-mr-0.5 text-ink-3" />
          </Button>
        ) : (
          <Button tone="secondary" size="sm" busy={Boolean(s.busy[key])} testId="meeting-row-book" data-ui-placement={ONLINE_MEETINGS} className={TOUCH} onClick={bookMeeting}>
            {t("recording.meetings_book")}
          </Button>
        ))}
        {/* a booked meeting's choices by the scope its booking covers; a repeating one's two ways to book it */}
        {placed.shown && menu.anchor && (booked || e.repeating) && (
          <Menu
            data-ui-placement={ONLINE_MEETINGS}
            anchor={menu.anchor}
            onClose={menu.close}
            align="right"
            width={booked ? 240 : 280}
            items={boundRows(booked ? (series ? [
              { placementId: ONLINE_MEETINGS, key: "skip", label: t("recording.meetings_skip_this"), icon: "forward", onSelect: () => void skipThisMeeting() },
              { placementId: ONLINE_MEETINGS, key: "cancel", label: t("recording.meetings_cancel_series"), icon: "x", danger: true, divider: true, confirm: t("recording.meetings_cancel_series_confirm"), confirmDetail: t("recording.meetings_cancel_series_ask"), onSelect: cancelSeries },
            ] : [
              { placementId: ONLINE_MEETINGS, key: "cancel", label: t("recording.meetings_cancel_booking"), icon: "x", danger: true, onSelect: cancelOnce },
            ]) : [
              { placementId: ONLINE_MEETINGS, key: "once", label: t("recording.meetings_book_only_this"), detail: whenLabel(e.start, e.end), icon: "calendar", onSelect: bookThisOne },
              { placementId: ONLINE_MEETINGS, key: "series", label: t("recording.meetings_book_series"), detail: t("recording.meetings_book_series_detail"), icon: "repeat", onSelect: bookSeries },
            ])}
          />
        )}
      </div>
    </li>
  );
}

function bookedToast(b: MeetingBooking) {
  if (b.overlaps?.length) toast(t("recording.meetings_booked_overlap_toast"), "info");
  else toast(b.repeat === "series" ? t("recording.meetings_booked_series_toast") : t("recording.meetings_booked_toast"), "ok");
}

/** Null: a cancel of it was asked already, and that one's answer is the one said. */
function cancelToast(r: CancelResult | null) {
  if (r === "changed") toast(t("recording.meetings_booking_changed"), "error");
  else if (r === "failed") toast(t("recording.meetings_cancel_failed"), "error");
}

/** Null: a skip of it was asked already, and that one's answer is the one said. */
function skippedToast(done: boolean | null) {
  if (done === true) toast(t("recording.meetings_skipped_toast"), "ok");
  else if (done === false) toast(t("recording.meetings_skip_failed"), "error");
}

/** A meeting link or number pasted, with an optional start: none joins now (not while a join is under way), one books it
 *  for then. */
function PasteMeeting({ s, field }: { s: MeetingsState; field: React.RefObject<HTMLInputElement | null> }) {
  const [placements, formFactor] = usePlacementInputs();
  const placed = useMemo(() => projectOnlineMeetings(placements, formFactor), [placements, formFactor]);
  const [input, setInput] = useState("");
  const [when, setWhen] = useState("");
  const [passcode, setPasscode] = useState("");
  const [passcodeOpen, setPasscodeOpen] = useState(false);
  const [wrong, setWrong] = useState(false);
  const fieldId = useId();
  const whenId = useId();
  const errorId = useId();
  const blockedId = useId();
  const passcodeId = useId();
  const start = typedStart(when);
  const blocked = !start && assistantHeld(s);
  const ready = input.trim() !== "" && (when === "" || start !== null) && !blocked;
  const busy = Boolean(s.busy[TYPED_KEY]) || s.join?.phase === "joining";
  const clear = () => {
    setInput("");
    setWhen("");
    setPasscode("");
    setPasscodeOpen(false);
  };
  const toggleExpanded = () => setPasscodeOpen((o) => !o);
  const go = async () => {
    setWrong(false);
    const code = passcode.trim();
    if (!start) {
      const r = await joinNow({ input: input.trim(), ...(code ? { passcode: code } : {}) }, "");
      if (r === "input") setWrong(true);
      else if (r !== "busy") clear();
      return;
    }
    const r = await book({ input: input.trim(), start, ...(code ? { passcode: code } : {}) }, TYPED_KEY);
    if (!r) return; // asked already: its answer is the one said
    if (r.ok) {
      bookedToast(r.booking);
      clear();
    } else if (r.input) setWrong(true);
    else toast(r.words || t("recording.meetings_book_failed"), "error");
  };
  return (
    <section data-testid="meetings-paste" className="-mx-4 flex flex-col gap-2 border-t border-line px-4 pt-3">
      <label htmlFor={fieldId} className="px-1 text-label font-semibold text-ink-3">{t("recording.meetings_paste_label")}</label>
      <input
        ref={field}
        id={fieldId}
        data-testid="meetings-input"
        value={input}
        onChange={(ev) => {
          setInput(ev.target.value);
          setWrong(false);
        }}
        onKeyDown={(ev) => ev.key === "Enter" && placed.shown && ready && !busy && void go()}
        placeholder={t("recording.meetings_paste_placeholder")}
        autoComplete="off"
        spellCheck={false}
        aria-invalid={wrong || undefined}
        aria-describedby={wrong ? errorId : blocked ? blockedId : undefined}
        className={cx(FIELD, wrong && "ring-1 ring-orange")}
      />
      {wrong && <p id={errorId} role="alert" className="px-1 text-label text-orange">{t("recording.meetings_input_invalid")}</p>}
      <div className="flex flex-wrap items-center gap-2">
        <label htmlFor={whenId} className="shrink-0 px-1 text-label text-ink-2">{t("recording.meetings_paste_when")}</label>
        <input
          id={whenId}
          type="datetime-local"
          data-testid="meetings-when"
          value={when}
          onChange={(ev) => setWhen(ev.target.value)}
          className={cx(FIELD, "min-w-0 flex-1 tabular-nums max-sm:basis-full")}
        />
        {placed.shown && (
          <Button
            tone="primary"
            icon={start ? "calendar" : "video"}
            busy={busy}
            disabled={!ready}
            testId="meetings-paste-go"
            data-ui-placement={ONLINE_MEETINGS}
            data-mode={start ? "book" : "join"}
            className={cx(TOUCH, "max-sm:w-full")}
            onClick={() => void go()}
          >
            {start ? t("recording.meetings_book") : t("recording.meetings_join_now")}
          </Button>
        )}
      </div>
      {blocked ? (
        <p id={blockedId} data-testid="meetings-join-blocked" className="px-1 text-label text-orange">{t("recording.meetings_join_blocked")}</p>
      ) : (
        <p className="px-1 text-label text-ink-3">{t("recording.meetings_paste_when_hint")}</p>
      )}
      <DisclosureHeader
        open={passcodeOpen}
        onToggle={toggleExpanded}
        controls={passcodeId}
        testId="meetings-passcode-toggle"
        className={cx("flex items-center gap-1.5 self-start rounded-control px-1 py-1 text-label text-ink-2 hover:text-ink", TOUCH)}
      >
        {t("recording.meetings_passcode_optional")}
      </DisclosureHeader>
      <DisclosureBody open={passcodeOpen} id={passcodeId}>
        <input
          {...PASSCODE_FIELD}
          data-testid="meetings-passcode"
          value={passcode}
          onChange={(ev) => setPasscode(ev.target.value)}
          aria-label={t("recording.meetings_passcode")}
          placeholder={t("recording.meetings_passcode")}
          className={cx(FIELD, "w-full")}
        />
      </DisclosureBody>
    </section>
  );
}

// ---- booked ----

const SOURCE_WORDS: Record<MeetingBookingSource, string> = {
  owner: "recording.meetings_source_owner",
  chat: "recording.meetings_source_chat",
  rule: "recording.meetings_source_rule",
};

/** Who booked it, in words: a source this app does not know reads as the owner's (the contract says so). */
const sourceWords = (source: string) => t((SOURCE_WORDS as Partial<Record<string, string>>)[source] ?? SOURCE_WORDS.owner);

function BookedView({ s }: { s: MeetingsState }) {
  const list = s.bookings;
  const failed = s.bookingsFailed;
  const retry = () => void readBookings();
  const failedNote = (
    <div data-testid="bookings-failed" className="flex items-center gap-2 rounded-control bg-orange-tint px-3 py-2.5">
      <Icon name="warning" size={15} className="shrink-0 text-orange" />
      <p className="min-w-0 flex-1 text-meta text-ink">{t("recording.meetings_bookings_failed")}</p>
      <Button tone="secondary" size="sm" icon="retry" testId="bookings-retry" className={TOUCH} onClick={retry}>{t("recording.meetings_retry")}</Button>
    </div>
  );
  if (list === null) {
    return failed ? failedNote : (
      <p role="status" className="flex items-center gap-2 px-1 py-2 text-meta text-ink-3">
        <Spinner size={12} />
        {t("recording.meetings_loading")}
      </p>
    );
  }
  if (!list.length && !failed) {
    return (
      <div data-testid="bookings-empty" className="flex flex-col items-center gap-1 px-4 py-6 text-center">
        <Icon name="calendar" size={20} className="text-ink-3" />
        <p className="text-meta font-medium text-ink-2">{t("recording.meetings_booked_empty_title")}</p>
        <p className="text-label text-ink-3">{t("recording.meetings_booked_empty")}</p>
      </div>
    );
  }
  return (
    <div className="flex flex-col gap-2">
      {failed && failedNote}
      <ul data-testid="bookings" className="flex flex-col gap-2">
        {list.map((b) => (
          <BookingRow key={b.id} b={b} busy={Boolean(s.busy[b.id])} s={s} locked={failed} labels={manyProviders(s)} />
        ))}
      </ul>
      {list.some((b) => b.overlaps?.length) && <p className="px-1 text-label text-ink-3">{t("recording.meetings_overlap_rule")}</p>}
    </div>
  );
}

/** Where the assistant's join of a booking's next meeting is, in words: asked (its answer not in yet), waiting, in it. */
function joinWords(b: MeetingBooking): string {
  if (!b.next?.join_id) return "";
  if (b.next.join_state === "joined") return t("recording.meetings_live_in");
  if (b.next.join_state === "waiting") return t("recording.meetings_live_waiting");
  return t("recording.meetings_join_requested");
}

function BookingRow({ b, busy, s, locked, labels }: { b: MeetingBooking; busy: boolean; s: MeetingsState; locked: boolean; labels: boolean }) {
  const [placements, formFactor] = usePlacementInputs();
  const placed = useMemo(() => projectOnlineMeetings(placements, formFactor), [placements, formFactor]);
  const [asking, setAsking] = useState(false);
  const series = b.repeat === "series";
  // what the booking covers is not known (a newer hub): nothing is offered that could cancel more than shown
  const scoped = series || b.repeat === "once";
  const name = bookingName(b);
  const next = b.next ? whenLabel(b.next.start, b.next.end) : "";
  const source = sourceWords(b.source);
  const joining = joinWords(b);
  const cancelBookingNow = async () => {
    setAsking(false);
    cancelToast(await cancelBooking(b.id, b.repeat));
  };
  // a series asks first (Keep dismisses the question); one meeting is cancelled at once
  const cancelOrAsk = () => (series ? setAsking(true) : void cancelBookingNow());
  const dismiss = () => setAsking(false);
  // the meeting shown, by its id: a list behind the hub never skips one the owner did not see
  const skipNextMeeting = async () => skippedToast(await skipBooking(b.id, b.next?.event_id));
  return (
    <li data-testid="booking-row" data-booking={b.id} data-repeat={b.repeat} className="flex flex-col gap-2 rounded-control bg-field px-3 py-2.5">
      <div className="flex min-w-0 items-start gap-3">
        <span aria-hidden className="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-full bg-surface text-ink-2 shadow-hairline">
          <Icon name={series ? "repeat" : "calendar"} size={15} />
        </span>
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex min-w-0 items-start gap-1.5">
            <TitleText text={name} testId="booking-title" />
            {b.private && (
              <span role="img" aria-label={t("recording.meetings_private")} title={t("recording.meetings_private")} className="mt-0.5 flex shrink-0 text-ink-3">
                <Icon name="lock" size={12} />
              </span>
            )}
          </span>
          <span data-testid="booking-next" className="text-label text-ink-2 tabular-nums">
            {next ? t("recording.meetings_next", { when: next }) : t("recording.meetings_next_unknown")}
          </span>
          <span className="mt-0.5 flex flex-wrap items-center gap-1.5 text-label text-ink-3">
            {scoped && <Pill size="sm">{series ? t("recording.meetings_every") : t("recording.meetings_once")}</Pill>}
            {joining && <Pill size="sm" tone={b.next?.join_state === "joined" ? "red" : "orange"} data-testid="booking-joining">{joining}</Pill>}
            {labels && <Pill size="sm" tone="outline" data-testid="booking-provider">{providerName(b.provider)}</Pill>}
            <span data-testid="booking-source">{source}</span>
          </span>
          {b.passcode_unreadable && (
            <span data-testid="booking-passcode" className="mt-0.5 flex items-start gap-1 text-label text-orange">
              <Icon name="warning" size={12} className="mt-0.5 shrink-0" />
              {t("recording.meetings_passcode_unreadable")}
            </span>
          )}
          {(b.overlaps?.length ?? 0) > 0 && b.next && (
            <span data-testid="booking-overlap" className="mt-0.5 flex items-start gap-1 text-label text-orange">
              <Icon name="warning" size={12} className="mt-0.5 shrink-0" />
              <span className="min-w-0">{overlapWords(b.overlaps, b.overlap_first, true, s, b.next, b.next.event_id)}</span>
            </span>
          )}
        </div>
      </div>
      {placed.shown && (asking ? (
        <div role="group" className="flex flex-wrap items-center justify-end gap-2">
          <span className="min-w-0 flex-1 text-label text-ink-2">{t("recording.meetings_cancel_series_ask")}</span>
          <Button tone="quiet" size="sm" testId="booking-keep" className={TOUCH} onClick={dismiss}>{t("recording.meetings_keep")}</Button>
          <Button tone="danger" size="sm" busy={busy} disabled={locked} testId="booking-cancel-confirm" data-ui-placement={ONLINE_MEETINGS} className={TOUCH} onClick={() => void cancelBookingNow()}>{t("recording.meetings_cancel_series")}</Button>
        </div>
      ) : (
        <div className="flex flex-wrap justify-end gap-2">
          {series && (
            <Button tone="quiet" size="sm" icon="forward" busy={busy} disabled={!b.next || locked} testId="booking-skip" data-ui-placement={ONLINE_MEETINGS} className={TOUCH} onClick={() => void skipNextMeeting()}>
              {t("recording.meetings_skip_next")}
            </Button>
          )}
          <Button tone="secondary" size="sm" busy={busy && !series} disabled={busy || locked || !scoped} testId="booking-cancel" data-ui-placement={ONLINE_MEETINGS} className={TOUCH} onClick={cancelOrAsk}>
            {series ? t("recording.meetings_cancel_series") : t("recording.meetings_cancel_booking")}
          </Button>
        </div>
      ))}
    </li>
  );
}

// ---- the join asked for now ----

function useWaitingPoll(join: JoinView | null) {
  const waiting = join?.phase === "waiting" && Boolean(join.joinId);
  useEffect(() => {
    if (!waiting) return;
    if (Date.now() - (meetingsState().join?.readAt ?? 0) > WAITING_POLL_MS && document.visibilityState === "visible") void pollJoin();
    let timer: ReturnType<typeof setTimeout>;
    const tick = () => {
      if (document.visibilityState === "visible") void pollJoin();
      timer = setTimeout(tick, WAITING_POLL_MS);
    };
    timer = setTimeout(tick, WAITING_POLL_MS);
    const shown = () => document.visibilityState === "visible" && void pollJoin();
    document.addEventListener("visibilitychange", shown);
    return () => {
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", shown);
    };
  }, [waiting, join?.joinId]);
}

function JoinCard({ join, labels }: { join: JoinView; labels: boolean }) {
  const [placements, formFactor] = usePlacementInputs();
  const placed = useMemo(() => projectOnlineMeetings(placements, formFactor), [placements, formFactor]);
  const { phase } = join;
  const dismiss = leaveJoin;
  const openNotes = () => {
    const id = join.recordingId!;
    leaveJoin();
    navigate(`/kb/recordings/${id}`);
  };
  // the meeting's notes, once the assistant is in it
  const notes = placed.shown && phase === "joined" && join.recordingId && (
    <div className="flex flex-wrap gap-2">
      <Button tone="secondary" size="sm" icon="file-text" testId="meeting-join-open" data-ui-placement={ONLINE_MEETINGS} className={TOUCH} onClick={openNotes}>
        {t("recording.meetings_open_notes")}
      </Button>
    </div>
  );
  const name = join.title.trim() || t("recording.meetings_typed_join_title");
  const words =
    phase === "joining" ? t("recording.meetings_joining")
      : phase === "joined" && join.note === "late" ? t("recording.meetings_cancel_late")
      : phase === "joined" ? t("recording.meetings_joined")
        : phase === "waiting" ? join.message || t("recording.meetings_waiting")
          : t("recording.meetings_failed_title");
  return (
    <section data-testid="meeting-join" data-phase={phase} className={cx("flex flex-col gap-3 rounded-control p-3", phase === "failed" ? "bg-orange-tint" : "bg-field")}>
      <div className="flex min-w-0 items-start gap-3">
        <StatusMark phase={phase} />
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-1.5">
            <span className="truncate text-meta font-semibold text-ink">{name}</span>
            {labels && join.provider && <Pill size="sm" tone="outline">{providerName(join.provider)}</Pill>}
          </div>
          <p role="status" className={cx("mt-0.5 text-label", phase === "failed" ? "font-medium text-orange" : "text-ink-2")}>{words}</p>
        </div>
        {(phase === "joined" || phase === "failed") && (
          <IconButton icon="x" label={t("recording.meetings_dismiss")} testId="meeting-join-dismiss" onClick={dismiss} size={26} iconSize={13} />
        )}
      </div>
      {notes}
      {phase === "waiting" && <Waiting join={join} />}
      {phase === "failed" && <Failed join={join} />}
    </section>
  );
}

function StatusMark({ phase }: { phase: JoinView["phase"] }) {
  return (
    <span aria-hidden className={cx("flex size-8 shrink-0 items-center justify-center rounded-full", phase === "failed" ? "bg-surface text-orange" : "bg-surface text-ink-2 shadow-hairline")}>
      {phase === "joining" ? (
        <Spinner size={14} />
      ) : phase === "joined" ? (
        <span className="size-2.5 rounded-full bg-red" />
      ) : phase === "waiting" ? (
        <Icon name="clock" size={16} />
      ) : (
        <Icon name="warning" size={16} />
      )}
    </span>
  );
}

function Waiting({ join }: { join: JoinView }) {
  const giveUp = join.giveUpAt ? hm(join.giveUpAt) : "";
  // the join asked for is called off; the card then shows where it really is
  // null: a cancel was asked already, and that one's answer is the one said
  const cancel = () => void cancelJoin().then((done) => done === false && toast(t("recording.meetings_cancel_failed"), "error"));
  return (
    <div className="flex flex-wrap items-center gap-2">
      {giveUp && <p className="min-w-0 flex-1 text-label text-ink-3">{t("recording.meetings_gives_up", { time: giveUp })}</p>}
      <Button
        tone="secondary"
        size="sm"
        icon="x"
        busy={join.cancelling}
        testId="meeting-join-cancel"
        className={cx("ml-auto", TOUCH)}
        onClick={cancel}
      >
        {t("recording.meetings_cancel")}
      </Button>
    </div>
  );
}

function Failed({ join }: { join: JoinView }) {
  const [passcode, setPasscode] = useState("");
  // the hub says what to offer: Try again, the passcode, the provider's settings; never read from the reason here
  const asksPasscode = join.offer === "passcode";
  const settings = join.offer === "provider_settings";
  const message = join.message
    || (join.note === "off" ? t("recording.meetings_off") : join.note === "forbidden" ? t("recording.meetings_forbidden") : t("recording.meetings_failed"));
  const retry = () => void retryJoin(asksPasscode ? passcode : undefined);
  const openSettings = () => navigate(integrationHref({ kind: "list" }));
  return (
    <>
      <p data-testid="meeting-join-message" className="text-meta leading-relaxed text-ink">{message}</p>
      {asksPasscode && (
        <input
          {...PASSCODE_FIELD}
          data-testid="meeting-join-passcode"
          value={passcode}
          onChange={(e) => setPasscode(e.target.value)}
          onKeyDown={(e) => e.key === "Enter" && join.retryable && passcode.trim() && retry()}
          aria-label={t("recording.meetings_passcode")}
          placeholder={t("recording.meetings_passcode")}
          autoFocus
          className={cx(FIELD, "bg-surface")}
        />
      )}
      <div className="flex flex-wrap items-center gap-2">
        {join.retryable && (
          <Button tone="primary" size="sm" icon="retry" testId="meeting-join-retry" className={TOUCH} disabled={asksPasscode && !passcode.trim()} onClick={retry}>
            {t("recording.meetings_try_again")}
          </Button>
        )}
        {settings && (
          <Button tone="secondary" size="sm" icon="external" testId="meeting-join-settings" className={TOUCH} onClick={openSettings}>
            {t("recording.meetings_open_settings")}
          </Button>
        )}
      </div>
    </>
  );
}
