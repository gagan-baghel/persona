// The Resources page's token squares by the hour and its tokens by kind (#29410, out of TokenUsagePage.tsx): the hours
// of the range picked on the page's breakdown (TokenProjects.tsx UsageBreakdown), the legend the calendar shares, and a
// range's four kinds. The calendar's look: squares in four steps of the theme color, inline (no first-screen class).
// Its strings are the calendar's namespace.
import { useMemo, useState } from "react";
import { formatDate, formatNumber, t } from "../../i18n";
import { formatTokens, USAGE_COLOR, type UsageKind } from "../../lib/tokens";
import { dayTotal, hourLayout, type UsageHours } from "../../lib/usage-history";

// The hours' squares a little taller than the calendar's so the days' names have room; the legend's are the calendar's.
const CELL = 12;
const HOUR_ROW = 14;
const GAP = 3;
const RADIUS = 2.5;
const STEPS = [28, 50, 75, 100];
const KINDS: UsageKind[] = ["cache_read", "cache_write", "out", "in"];

function fill(level: number): string {
  if (level < 0) return "transparent";
  if (level === 0) return "var(--field)";
  return level >= STEPS.length ? "var(--accent)" : `color-mix(in srgb, var(--accent) ${STEPS[level - 1]}%, transparent)`;
}

const utc = (date: string) => new Date(`${date}T00:00:00Z`);
const hourName = (h: number) => formatDate(Date.UTC(2024, 0, 1, h), { hour: "numeric", timeZone: "UTC" });

/** The last `days` days by the hour (the page reads 7), a row a day, today last: an hour under the pointer, picked (a
 *  click, the arrow keys) or none named over the squares; the steps ranked across all the hours read, so a range's rows
 *  shade as the week's. */
export function HourGrid({ hours, days = 7 }: { hours: UsageHours; days?: number }) {
  const all = useMemo(() => hourLayout(hours.hours), [hours]);
  const layout = useMemo(() => {
    const from = Math.max(0, all.dates.length - days);
    return { dates: all.dates.slice(from), levels: all.levels.slice(from), tokens: all.tokens.slice(from) };
  }, [all, days]);
  const [picked, setPicked] = useState<[number, number] | null>(null);
  const [hovered, setHovered] = useState<[number, number] | null>(null);
  const today = layout.dates.length - 1;
  const dayName = (r: number) =>
    r === today ? t("tokencalendar.today") : formatDate(utc(layout.dates[r]), { month: "short", day: "numeric", weekday: "short", timeZone: "UTC" });
  // a row's name beside the squares: the weekday and the day of the month (the line over them says the month too)
  const rowName = (r: number) =>
    r === today ? t("tokencalendar.today") : formatDate(utc(layout.dates[r]), { day: "numeric", weekday: "short", timeZone: "UTC" });
  const shown = hovered ?? picked;
  const move = (dr: number, dc: number) => {
    const [r, c] = picked ?? [today, 0];
    const nr = Math.min(today, Math.max(0, r + dr));
    const nc = Math.min(23, Math.max(0, c + dc));
    if (layout.levels[nr]?.[nc] !== undefined && layout.levels[nr][nc] >= 0) {
      setHovered(null);
      setPicked([nr, nc]);
    }
  };
  return (
    <div>
      <div className="mb-2 text-meta text-ink-2" aria-live="polite" style={{ minHeight: "1.25em" }}>
        {shown &&
          t("tokencalendar.hour_line", { day: dayName(shown[0]), hour: hourName(shown[1]), tokens: formatTokens(layout.tokens[shown[0]][shown[1]]) })}
      </div>
      <div className="flex gap-2 text-submeta text-ink-3">
        <div aria-hidden className="grid shrink-0 text-right" style={{ gridTemplateRows: `repeat(${layout.dates.length}, ${HOUR_ROW}px)`, rowGap: GAP }}>
          {layout.dates.map((d, r) => (
            <span key={d} className={r === today ? "whitespace-nowrap text-ink-2" : "whitespace-nowrap"} style={{ lineHeight: `${HOUR_ROW}px` }}>
              {rowName(r)}
            </span>
          ))}
        </div>
        <div className="min-w-0 flex-1">
          <div
            role="img"
            tabIndex={0}
            className="tu-grid"
            onMouseLeave={() => setHovered(null)}
            aria-label={t("tokencalendar.hour_grid")}
            onKeyDown={(e) => {
              const by = ({ ArrowUp: [-1, 0], ArrowDown: [1, 0], ArrowLeft: [0, -1], ArrowRight: [0, 1] } as Record<string, [number, number]>)[e.key];
              if (by) {
                e.preventDefault();
                move(by[0], by[1]);
              } else if (e.key === "Escape") setPicked(null);
            }}
            style={{ display: "grid", gridTemplateColumns: "repeat(24, minmax(0, 1fr))", gridAutoRows: `${HOUR_ROW}px`, gap: GAP }}
          >
            {layout.levels.map((row, r) =>
              row.map((level, c) => (
                <span
                  key={`${r}-${c}`}
                  data-hour={level < 0 ? undefined : `${r}-${c}`}
                  data-tokens={level < 0 ? undefined : formatTokens(layout.tokens[r][c])}
                  onClick={() => level >= 0 && setPicked(picked && picked[0] === r && picked[1] === c ? null : [r, c])}
                  onMouseEnter={() => setHovered(level < 0 ? null : [r, c])}
                  style={{
                    background: fill(level),
                    borderRadius: RADIUS,
                    cursor: level < 0 ? undefined : "pointer",
                    boxShadow: picked && picked[0] === r && picked[1] === c
                      ? "0 0 0 2px var(--ink)"
                      : hovered && hovered[0] === r && hovered[1] === c ? "0 0 0 1.5px var(--ink-2)" : undefined,
                  }}
                />
              )),
            )}
          </div>
          <div aria-hidden className="relative mt-1" style={{ height: 14 }}>
            {[0, 6, 12, 18].map((h) => (
              <span key={h} className="absolute whitespace-nowrap" style={{ left: `${(100 * h) / 24}%` }}>
                {hourName(h)}
              </span>
            ))}
          </div>
        </div>
      </div>
      <Legend />
    </div>
  );
}

/** The steps' squares from less to more. */
export function Legend() {
  return (
    <div aria-hidden className="mt-2 flex items-center justify-end gap-1 text-submeta text-ink-3">
      <span className="mr-1">{t("tokencalendar.less")}</span>
      {[0, 1, 2, 3, 4].map((l) => (
        <span key={l} style={{ width: CELL, height: CELL, borderRadius: RADIUS, background: fill(l) }} />
      ))}
      <span className="ml-1">{t("tokencalendar.more")}</span>
    </div>
  );
}

/** A range's tokens by kind: a bar of their shares, then each with its tokens and share. */
export function Kinds({ total }: { total: UsageHours["total"] }) {
  const all = Math.max(1, dayTotal({ ...total, date: "" }));
  const value = (k: UsageKind) => total[k] ?? 0;
  return (
    <div>
      <div className="flex h-1.5 overflow-hidden rounded-full bg-inset">
        {KINDS.map((k) => (
          <span key={k} style={{ width: `${(100 * value(k)) / all}%`, background: USAGE_COLOR[k] }} />
        ))}
      </div>
      <div className="mt-2 grid items-center gap-x-3 gap-y-1.5" style={{ gridTemplateColumns: "1fr auto auto" }}>
        {KINDS.map((k) => (
          <div key={k} className="contents text-meta">
            <span className="flex items-center gap-2 text-ink">
              <span aria-hidden className="inline-block h-2 w-2 shrink-0 rounded-full" style={{ background: USAGE_COLOR[k] }} />
              {t(`machines-usage.kind_${k}`)}
            </span>
            <span className="text-right text-label text-ink-3 tabular-nums">{formatTokens(value(k))}</span>
            <span className="text-right text-label text-ink-3 tabular-nums">
              {formatNumber(value(k) / all, { style: "percent", maximumSignificantDigits: 3 })}
            </span>
          </div>
        ))}
      </div>
    </div>
  );
}
