// The token calendar on the assistant's new-chat page (#9549, the iPhone's #9506; docs/web/web.md): every
// computer's tokens a day (lib/usage-history.ts), one square a day, a column a week, this week last, today outlined,
// the theme color in four steps by rank. Its line says today's and the last 30 days' tokens; a clicked day (or the
// arrow keys on the grid) shows that day's tokens and four kinds. Read when the page opens and when the tab comes back
// to the front, never on a timer. Not on the first screen: a lazy import, its strings the namespace `tokencalendar`.
// The line opens the Resources page at its token usage (#21789; it was a dialog, #10042), where Token usage
// (TokenUsagePage.tsx) draws the calendar again (`page`): its squares sized to fill their room (12 to 18 px), every
// weekday named when the rows have room, the last 7 and 30 days' tokens over them, a day's tokens over the square under
// the pointer, and the picked day (a click, the arrow keys; the last day until one is) in depth beside them
// (TokenDayPanel.tsx).
import { useCallback, useEffect, useMemo, useState } from "react";
import { formatDate, t } from "../../i18n";
import { tRich } from "../../i18n/rich";
import { navigate } from "../../lib/router";
import { formatTokens } from "../../lib/tokens";
import { calendarLayout, dayTotal, fetchUsageDays, lastDays, weeksThatFit, type UsageDay, type UsageDays, type UsageHours } from "../../lib/usage-history";
import { TokenDayPanel } from "./TokenDayPanel";

// The squares' size and spacing (the iPhone's Theme.Heat, a little smaller for a page's 13 px text), and the theme
// color's strength at each step above none: inline, so no class is added to the first screen's styles.
const CELL = 12;
const GAP = 3;
const RADIUS = 2.5;
const STEPS = [28, 50, 75, 100];
/** What it reads: as many days as the new-chat page's 640 px column can show. */
const READ_DAYS = 40 * 7;

function fill(level: number): string {
  if (level <= 0) return "var(--field)";
  return level >= STEPS.length ? "var(--accent)" : `color-mix(in srgb, var(--accent) ${STEPS[level - 1]}%, transparent)`;
}

/** The page's squares: as large as fit a year of weeks across, within these. */
const PAGE_CELL = { min: 12, max: 18 };
/** From this square size the page names all seven weekdays (short names), below it Monday, Wednesday and Friday. */
const ALL_WEEKDAYS_FROM = 14;
const YEAR_WEEKS = 53;
/** Allowance for the short weekday column + gap so `allWeekdays` depends only on `.tc-body` width and never forms a
 *  ResizeObserver feedback loop with the `flex-1` grid sibling (#31319). */
const ALL_WEEKDAYS_ROOM = 36;

function useWidthObserver(): [number, (el: HTMLDivElement | null) => (() => void) | undefined] {
  const [width, setWidth] = useState(0);
  const ref = useCallback((el: HTMLDivElement | null) => {
    if (!el) return;
    const ro = new ResizeObserver((entries) => {
      const e = entries[0];
      if (e) setWidth(e.contentRect.width);
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return [width, ref];
}

const utc = (date: string) => new Date(`${date}T00:00:00Z`);
const dayName = (date: string) => formatDate(utc(date), { month: "short", day: "numeric", weekday: "short", timeZone: "UTC" });

/** The page's square size for the room it has: a year of weeks across, within PAGE_CELL. */
export function pageCell(width: number, gap = GAP): number {
  if (width <= 0) return CELL;
  return Math.max(PAGE_CELL.min, Math.min(PAGE_CELL.max, Math.floor((width + gap) / YEAR_WEEKS) - gap));
}

/** The days, read on mount and when the tab comes back to the front. */
export function useUsageDays(enabled = true): UsageDays | null {
  const [data, setData] = useState<UsageDays | null>(null);
  useEffect(() => {
    if (!enabled) return;
    let live = true;
    const read = () => fetchUsageDays(READ_DAYS).then((u) => live && setData(u), () => {}); // an older hub: no card
    read();
    const onVisible = () => document.visibilityState === "visible" && read();
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      live = false;
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [enabled]);
  return data;
}

/** page: the Resources page's calendar (its squares sized to the card, the totals over them and the picked day's panel
 *  beside them); hours: the page's last 7 days by the hour, for that panel; footer: under the squares (the legend). */
export default function TokenCalendar({ days, page, hours, footer }: { days?: UsageDays | null; page?: boolean; hours?: UsageHours | null; footer?: React.ReactNode } = {}) {
  const own = useUsageDays(days === undefined); // the page reads them for its totals and hands them in
  const data = days !== undefined ? days : own;
  // The outer `.tc-body` width is invariant to the weekday label column, while the inner `flex-1` column measures
  // the room remaining beside it so a narrow window shows fewer weeks and `size` fits without horizontal overflow.
  const [width, measure] = useWidthObserver();
  const [bodyWidth, measureBody] = useWidthObserver();
  const [picked, setPicked] = useState<string | null>(null);
  const [hovered, setHovered] = useState<{ date: string; c: number; r: number } | null>(null);
  const size = page ? pageCell(width) : CELL;
  const weeks = weeksThatFit(width, size, GAP);
  const layout = useMemo(() => calendarLayout(data?.days ?? [], weeks), [data, weeks]);
  const byDate = useMemo(() => new Map((data?.days ?? []).map((d) => [d.date, d])), [data]);
  const shown = useMemo(() => layout.columns.flat().flatMap((c) => (c.date ? [c.date] : [])), [layout]);
  const allWeekdays = Boolean(page && pageCell(bodyWidth - ALL_WEEKDAYS_ROOM) >= ALL_WEEKDAYS_FROM);
  const weekdays = useMemo(
    () =>
      (allWeekdays ? [0, 1, 2, 3, 4, 5, 6] : [0, 2, 4]).map((r) => ({
        r,
        name: formatDate(Date.UTC(2024, 0, 1 + r), { weekday: allWeekdays ? "short" : "narrow", timeZone: "UTC" }),
      })),
    [allWeekdays],
  );
  if (!data || !data.days.some((d) => dayTotal(d) > 0)) return null; // an older hub, or no usage yet
  const day: UsageDay | undefined = picked ? byDate.get(picked) : undefined;
  const step = size + GAP;
  const move = (by: number) => {
    const at = picked ? shown.indexOf(picked) : shown.length - 1;
    setHovered(null);
    setPicked(shown[Math.min(shown.length - 1, Math.max(0, at + by))] ?? null);
  };

  const lastDate = data.days[data.days.length - 1].date;
  const panelDate = picked ?? lastDate;
  const tipAt = page && hovered ? { ...hovered, total: dayTotal(byDate.get(hovered.date) ?? { date: hovered.date }) } : null;
  const body = (
    <div ref={page ? measureBody : undefined} className={page ? "tc-body flex gap-1.5 text-submeta text-ink-3" : "mt-2 flex gap-1 text-submeta text-ink-3"}>
      <div aria-hidden style={{ display: "grid", gridTemplateRows: `${CELL + 13}px repeat(7, ${size}px)`, rowGap: GAP, flexShrink: 0, whiteSpace: "nowrap" }}>
        <span />
        {Array.from({ length: 7 }, (_, r) => (
          <span key={r} style={{ lineHeight: `${size}px` }}>{weekdays.find((w) => w.r === r)?.name ?? ""}</span>
        ))}
      </div>
      <div ref={measure} className="min-w-0 flex-1">
        <div aria-hidden style={{ position: "relative", height: CELL + 13 }}>
          {layout.months.map((m) => (
            <span key={m.column} style={{ position: "absolute", left: m.column * step, whiteSpace: "nowrap" }}>
              {formatDate(utc(m.first), { month: "short", timeZone: "UTC" })}
            </span>
          ))}
        </div>
        <div style={{ position: "relative" }}>
          <div
            role="img"
            tabIndex={0}
            className={page ? "tc-grid" : undefined}
            onMouseLeave={page ? () => setHovered(null) : undefined}
            aria-label={picked && day ? t("tokencalendar.read_day", { day: dayName(picked), tokens: formatTokens(dayTotal(day)) }) : t("tokencalendar.grid")}
            onKeyDown={(e) => {
              const by = { ArrowUp: -1, ArrowDown: 1, ArrowLeft: -7, ArrowRight: 7 }[e.key];
              if (by) {
                e.preventDefault();
                move(by);
              } else if (e.key === "Escape") setPicked(null);
            }}
            style={{ display: "grid", gridAutoFlow: "column", gridTemplateRows: `repeat(7, ${size}px)`, gridAutoColumns: `${size}px`, gap: GAP, outline: page ? undefined : "none" }}
          >
            {layout.columns.map((column, c) =>
              column.map((cell, r) =>
                cell.date === null ? (
                  <span key={`${c}-${r}`} />
                ) : (
                  <span
                    key={cell.date}
                    title={page ? undefined : `${dayName(cell.date)} · ${formatTokens(dayTotal(byDate.get(cell.date) ?? { date: cell.date }))}`}
                    data-day={cell.date}
                    onClick={() => setPicked(picked === cell.date ? null : cell.date)}
                    onMouseEnter={page ? () => setHovered({ date: cell.date!, c, r }) : undefined}
                    style={{
                      background: fill(cell.level),
                      borderRadius: RADIUS,
                      cursor: "pointer",
                      boxShadow: cell.date === picked
                        ? "0 0 0 2px var(--ink)"
                        : page && cell.date === hovered?.date
                          ? "0 0 0 1.5px var(--ink-2)"
                          : layout.today && layout.today[0] === c && layout.today[1] === r ? "inset 0 0 0 1.5px var(--ink)" : undefined,
                    }}
                  />
                ),
              ),
            )}
          </div>
          {tipAt && (
            <span
              className="tc-tip"
              data-tc-tip={tipAt.date}
              data-align={tipAt.c < 3 ? "start" : tipAt.c > layout.columns.length - 4 ? "end" : "middle"}
              style={{ left: tipAt.c * step + size / 2, top: tipAt.r * step - 6 }}
            >
              <b>{formatTokens(tipAt.total)}</b>
              {dayName(tipAt.date)}
            </span>
          )}
        </div>
      </div>
    </div>
  );

  if (page) {
    return (
      <div className="tc-page text-left" data-token-calendar>
        <div className="tc-layout">
          <div className="tc-main">
            <div className="tc-top">
              <div className="tc-stats">
                {(
                  [
                    ["last_7", 7],
                    ["last_30", 30],
                  ] as const
                ).map(([key, n]) => (
                  <div key={key} className="tc-stat" data-tc-stat={key}>
                    <div className="tc-stat-label">{t(`tokencalendar.${key}`)}</div>
                    <div className="tc-stat-value">{formatTokens(lastDays(data.days, n))}</div>
                  </div>
                ))}
              </div>
            </div>
            {body}
            {footer}
          </div>
          <TokenDayPanel date={panelDate} day={byDate.get(panelDate) ?? { date: panelDate }} hours={hours} today={panelDate === lastDate} />
        </div>
      </div>
    );
  }
  return (
    <div className="mt-4 rounded-[10px] px-3 py-3 text-left shadow-hairline" data-token-calendar>
      <div className="text-meta text-ink-2" aria-live="polite">
        {day && picked ? (
          <>
            <div>{tRich("tokencalendar.day_line", { day: <b className="font-semibold text-ink">{dayName(picked)}</b>, tokens: <b className="font-semibold text-ink">{formatTokens(dayTotal(day))}</b> })}</div>
            <div className="mt-0.5 text-submeta">
              {t("tokencalendar.kinds", { input: formatTokens(day.in ?? 0), output: formatTokens(day.out ?? 0), write: formatTokens(day.cache_write ?? 0), read: formatTokens(day.cache_read ?? 0) })}
            </div>
          </>
        ) : (
          <button type="button" onClick={() => navigate({ name: "machines" }, false, { resourcesSection: "tokens" })} title={t("tokencalendar.open_page")} className="text-left hover:underline" data-token-calendar-line>
            {tRich("tokencalendar.line", {
              today: <b className="font-semibold text-ink">{formatTokens(lastDays(data.days, 1))}</b>,
              month: <b className="font-semibold text-ink">{formatTokens(lastDays(data.days, 30))}</b>,
            })}
          </button>
        )}
      </div>
      {body}
    </div>
  );
}
