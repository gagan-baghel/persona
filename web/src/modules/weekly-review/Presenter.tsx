// The weekly review presenter (docs/assistant/weekly-review.md): one page at a time, full screen on request, turned with
// the arrow keys, Page Up / Page Down, the space bar, a swipe or the buttons and dots. Every number and word on a page
// is the hub's; the presenter only draws it, wording the units in the interface language.
import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { formatLocale, t } from "../../i18n";
import { navigate } from "../../lib/router";
import { IconButton } from "../../ui/atoms";
import { reviewSettingsHref } from "./api";
import { MeetingBar } from "./Meeting";
import {
  parseWeeklyReviewPageKind, parseWeeklyReviewUnit,
  type WeeklyReview, type WeeklyReviewDay, type WeeklyReviewItem, type WeeklyReviewMeasure, type WeeklyReviewPage,
} from "../../lib/weekly-review-wire";

/** How far a swipe must travel, in CSS pixels, to turn the page. */
const SWIPE = 48;

export function Presenter({ review, manager, onToggleSidebar, onReview, onStale, page: shownPage, onTurn, callBar }: {
  review: WeeklyReview; manager?: string; onToggleSidebar?: () => void;
  /** The review as the hub answered a meeting pick, and a read of it again (a time taken meanwhile); without them no meeting is shown. */
  onReview?: (r: WeeklyReview) => void; onStale?: () => void;
  /** On a review meeting's call (#19127): the page Persona is on, a turn the owner asks for, and the call's bar, drawn
   *  where the meeting bar is (in full screen too). */
  page?: number; onTurn?: (n: number) => void; callBar?: ReactNode;
}) {
  const pages = review.pages ?? [];
  const [ownIndex, setOwnIndex] = useState(0);
  const index = shownPage ?? ownIndex;
  const last = Math.max(pages.length - 1, 0);
  const go = useCallback((n: number) => {
    const to = Math.min(Math.max(n, 0), last);
    if (onTurn) onTurn(to);
    else setOwnIndex(to);
  }, [last, onTurn]);
  const stage = useRef<HTMLDivElement>(null);
  const [full, setFull] = useState(false);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const typing = e.target instanceof Element && e.target.closest("input, textarea, select, [contenteditable='true']");
      if (e.metaKey || e.ctrlKey || e.altKey || typing) return;
      const step: Record<string, number> = { ArrowRight: 1, ArrowDown: 1, PageDown: 1, " ": 1, ArrowLeft: -1, ArrowUp: -1, PageUp: -1 };
      if (e.key in step) {
        e.preventDefault();
        go(index + step[e.key]!);
      } else if (e.key === "Home") {
        e.preventDefault();
        go(0);
      } else if (e.key === "End") {
        e.preventDefault();
        go(last);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [go, index, last]);

  useEffect(() => {
    const onChange = () => setFull(document.fullscreenElement === stage.current && stage.current !== null);
    document.addEventListener("fullscreenchange", onChange);
    return () => document.removeEventListener("fullscreenchange", onChange);
  }, []);
  const canFull = typeof document !== "undefined" && document.fullscreenEnabled === true;
  const toggleFull = () => {
    if (document.fullscreenElement) void document.exitFullscreen();
    else void stage.current?.requestFullscreen();
  };

  const startX = useRef<number | null>(null);
  const page = pages[Math.min(index, last)];
  return (
    <div ref={stage} className="flex h-full flex-col bg-page" data-testid="weekly-review-presenter">
      <header className="flex h-14 shrink-0 items-center gap-2 px-3 sm:px-4">
        {!full && onToggleSidebar && <IconButton icon="sidebar" label={t("weekly-review.sidebar")} onClick={onToggleSidebar} className="lg:hidden" />}
        {!full && <IconButton icon="arrowLeft" label={t("weekly-review.back")} onClick={() => navigate(reviewSettingsHref(manager))} />}
        <div className="min-w-0 flex-1">
          <h1 className="truncate text-card-title font-semibold text-ink">{review.title}</h1>
          <p className="truncate text-label text-ink-3">{windowText(review.from, review.to)}</p>
        </div>
        {pages.length > 0 && <span className="text-meta tabular-nums text-ink-3" aria-live="polite">{t("weekly-review.page_of", { n: index + 1, total: pages.length })}</span>}
        {canFull && <IconButton icon={full ? "collapse" : "expand"} label={t(full ? "weekly-review.exit_full_screen" : "weekly-review.full_screen")} onClick={toggleFull} />}
      </header>
      <main
        className="flex min-h-0 flex-1 touch-pan-y flex-col overflow-y-auto px-5 py-6 sm:px-12 sm:py-10"
        onPointerDown={(e) => { startX.current = e.clientX; }}
        onPointerUp={(e) => {
          const from = startX.current;
          startX.current = null;
          if (from === null || Math.abs(e.clientX - from) < SWIPE) return;
          go(index + (e.clientX < from ? 1 : -1));
        }}
      >
        {page ? <Slide page={page} /> : <p className="m-auto text-meta text-ink-2">{t("weekly-review.no_pages")}</p>}
      </main>
      {callBar ?? (!full && onReview && onStale && <MeetingBar review={review} manager={manager} onReview={onReview} onStale={onStale} />)}
      {pages.length > 1 && (
        <footer className="flex shrink-0 items-center justify-center gap-3 px-4 pb-4">
          <IconButton icon="chevronLeft" label={t("weekly-review.previous")} onClick={() => go(index - 1)} disabled={index === 0} />
          <div className="flex items-center gap-1.5" role="tablist" aria-label={t("weekly-review.pages")}>
            {pages.map((p, i) => (
              <button key={i} type="button" role="tab" aria-selected={i === index} aria-label={p.title} onClick={() => go(i)}
                className={`h-2 rounded-full transition-all ${i === index ? "w-5 bg-accent" : "w-2 bg-line-strong hover:bg-ink-3"}`} />
            ))}
          </div>
          <IconButton icon="chevronRight" label={t("weekly-review.next")} onClick={() => go(index + 1)} disabled={index === last} />
        </footer>
      )}
    </div>
  );
}

/** One page: its title and lead, then what its kind shows. A kind this app does not know shows its items and measures. */
export function Slide({ page }: { page: WeeklyReviewPage }) {
  const kind = parseWeeklyReviewPageKind(page.kind);
  return (
    <section className="m-auto flex w-full max-w-3xl flex-col gap-6 sm:gap-8" data-kind={page.kind}>
      <div className="flex flex-col gap-3">
        <h2 className="text-3xl font-semibold text-ink sm:text-4xl">{page.title}</h2>
        {page.lead && <p className="text-lg text-ink-2 sm:text-xl">{page.lead}</p>}
      </div>
      {kind === "summary" && <Numbers measures={page.measures ?? []} />}
      {kind === "effort" && <Bars measures={page.measures ?? []} />}
      {kind === "rhythm" && <Rhythm days={page.days ?? []} />}
      {kind !== "summary" && kind !== "effort" && kind !== "rhythm" && (
        <>
          <Items items={page.items ?? []} more={page.more ?? 0} />
          {(page.measures?.length ?? 0) > 0 && <Bars measures={page.measures ?? []} />}
        </>
      )}
    </section>
  );
}

function Numbers({ measures }: { measures: WeeklyReviewMeasure[] }) {
  return (
    <dl className="grid grid-cols-2 gap-3 sm:grid-cols-3 sm:gap-4">
      {measures.map((m, i) => (
        // On a phone (two to a row) a lone last card takes the whole row, so no row leaves a hole.
        <div key={i} className={`flex flex-col gap-2 rounded-2xl border border-line bg-surface p-5 sm:p-6 ${measures.length % 2 === 1 && i === measures.length - 1 ? "col-span-2 sm:col-span-1" : ""}`}>
          <dd className="text-4xl font-semibold tabular-nums text-ink sm:text-5xl">{m.value}</dd>
          <dt className="text-base text-ink-2">{m.label}</dt>
        </div>
      ))}
    </dl>
  );
}

function Items({ items, more }: { items: WeeklyReviewItem[]; more: number }) {
  if (!items.length && !more) return null;
  return (
    <ul className="flex flex-col divide-y divide-line rounded-2xl border border-line bg-surface">
      {items.map((it, i) => {
        const meta = [it.detail, it.project, it.at ? timeText(it.at) : ""].filter(Boolean).join(" · ");
        return (
          <li key={i} className="flex flex-col gap-1 px-5 py-4">
            <span className="text-lg break-words text-ink">{it.text}</span>
            {meta && <span className="text-meta text-ink-3">{meta}</span>}
          </li>
        );
      })}
      {more > 0 && <li className="px-5 py-4 text-meta text-ink-3">{t("weekly-review.more", { count: more })}</li>}
    </ul>
  );
}

/** Measures as bars, largest first as the hub ordered them, each against the largest. */
function Bars({ measures }: { measures: WeeklyReviewMeasure[] }) {
  const top = Math.max(1, ...measures.map((m) => m.value));
  return (
    <ul className="flex flex-col gap-5">
      {measures.map((m, i) => (
        <li key={i} className="flex flex-col gap-2">
          <div className="flex items-baseline justify-between gap-3">
            <span className="min-w-0 truncate text-lg text-ink">{m.label}</span>
            <span className="shrink-0 text-base tabular-nums text-ink-2">{unitText(m)}</span>
          </div>
          <div className="h-3 overflow-hidden rounded-full bg-inset sm:h-4">
            <div data-bar className="h-full rounded-full bg-accent" style={{ width: `${(m.value / top) * 100}%` }} />
          </div>
        </li>
      ))}
    </ul>
  );
}

const HOURS = Array.from({ length: 24 }, (_, h) => h);

/** The owner's messages by day (rows) and hour (columns), each cell as strong as its count against the busiest. */
function Rhythm({ days }: { days: WeeklyReviewDay[] }) {
  const top = Math.max(1, ...days.flatMap((d) => d.hours));
  const grid = { display: "grid", gridTemplateColumns: "3.5rem repeat(24, minmax(0, 1fr))", gap: "4px" } as const;
  return (
    <div className="flex flex-col gap-1.5" role="img" aria-label={t("weekly-review.rhythm_label")}>
      {days.map((d) => (
        <div key={d.date} style={grid}>
          <span className="truncate text-meta text-ink-3">{weekdayText(d.date)}</span>
          {HOURS.map((h) => {
            const n = d.hours[h] ?? 0;
            return <span key={h} title={t("weekly-review.rhythm_cell", { day: weekdayText(d.date), hour: hourText(h), count: n })}
              className={`h-5 rounded sm:h-7 ${n ? "bg-accent" : "bg-inset"}`} style={n ? { opacity: 0.25 + (0.75 * n) / top } : undefined} />;
          })}
        </div>
      ))}
      <div style={grid} aria-hidden>
        <span />
        {HOURS.map((h) => <span key={h} className="whitespace-nowrap text-meta text-ink-3">{h % 6 === 0 ? hourText(h) : ""}</span>)}
      </div>
    </div>
  );
}

function unitText(m: WeeklyReviewMeasure): string {
  const unit = parseWeeklyReviewUnit(m.unit);
  if (unit === "todos") return t("weekly-review.unit_todos", { count: m.value });
  if (unit === "messages") return t("weekly-review.unit_messages", { count: m.value });
  return String(m.value);
}

/** The window as its dates, the last inclusive: the day of the window's last instant (`to` is exclusive). */
function windowText(from: string, to: string): string {
  const f = new Date(from);
  const e = new Date(new Date(to).getTime() - 1);
  if (Number.isNaN(f.getTime()) || Number.isNaN(e.getTime())) return "";
  const day = new Intl.DateTimeFormat(formatLocale(), { month: "short", day: "numeric" });
  return t("weekly-review.window", { from: day.format(f), to: day.format(e) });
}

function timeText(at: string): string {
  const d = new Date(at);
  if (Number.isNaN(d.getTime())) return "";
  return new Intl.DateTimeFormat(formatLocale(), { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" }).format(d);
}

/** A local date (YYYY-MM-DD) as its short weekday, read as that calendar day wherever the browser is. */
function weekdayText(date: string): string {
  const d = new Date(`${date}T12:00:00Z`);
  if (Number.isNaN(d.getTime())) return date;
  return new Intl.DateTimeFormat(formatLocale(), { weekday: "short", timeZone: "UTC" }).format(d);
}

function hourText(h: number): string {
  return `${String(h).padStart(2, "0")}:00`;
}
