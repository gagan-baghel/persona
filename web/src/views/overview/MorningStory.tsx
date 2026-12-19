// The morning glance's left column (views/Home.tsx), the day as a story: what got done since yesterday and what did not go
// through as a timeline, what to follow up, and today by the clock with a line where now is (lib/morning.ts). Each line
// opens what it is about: the to-do, the routines.
import { Fragment } from "react";
import { runStatusWord } from "../../lib/routines";
import { formatDate, t } from "../../i18n";
import type { AgendaRow, FollowRow, RecapRow } from "../../lib/morning";
import type { Todo } from "../../lib/todos";
import { href, onLinkClick, type Route } from "../../lib/router";
import { showOnlyTodos } from "../../lib/todo-only";
import { todoLook } from "../../lib/todo-wait-reason";
import { cx } from "../../ui/atoms";
import { Icon, type IconName } from "../../ui/icons";
import { clock, Quiet, Rule } from "./MorningParts";
import { OVERVIEW_FOLLOW_ALL } from "../overview-header-placements";

function Line({ to, className, children, before }: { to: Route; className?: string; children: React.ReactNode; /** Runs as the link is followed. */ before?: () => void }) {
  return <a href={href(to)} onClick={(e) => { before?.(); onLinkClick(e, to); }} className={cx("min-w-0 hover:underline", className)}>{children}</a>;
}

/** Since yesterday, newest first: a time, a tick or a cross on a thread, the title and why one failed. */
export function Yesterday({ rows, fromBrief }: { rows: RecapRow[]; fromBrief: boolean }) {
  return (
    <section>
      <Rule title={t("overview-morning.yesterday")} link={fromBrief ? { to: { name: "routines" }, label: t("overview-morning.from_brief") } : undefined} />
      {rows.length === 0 ? <Quiet>{t("overview-morning.yesterday_empty")}</Quiet> : (
        <ol>
          {rows.map((r, i) => {
            const last = i === rows.length - 1;
            const to: Route = r.ok ? { name: "todos", id: r.key.slice("done:".length) } : r.key.startsWith("failed:routine:") ? { name: "routines" } : { name: "todos" };
            return (
              <li key={r.key} className="flex gap-2">
                <span className="w-12 shrink-0 pt-0.5 font-mono text-label text-ink-3 tabular-nums">{clock(r.at)}</span>
                <span aria-hidden className="flex w-5 shrink-0 flex-col items-center">
                  <Icon name={r.ok ? "check" : "x"} size={13} stroke={2.6} className={cx("mt-1", r.ok ? "text-green" : "text-red")} />
                  {!last && <span className="mt-1 w-px flex-1 bg-line" />}
                </span>
                <div className={cx("min-w-0 flex-1", !last && "pb-4")}>
                  <Line to={to} className={cx("block truncate text-card-title font-semibold", r.ok ? "text-ink" : "text-red")}>{r.title}</Line>
                  {r.why && <p className="mt-0.5 truncate text-meta text-ink-2">{r.why}</p>}
                </div>
              </li>
            );
          })}
        </ol>
      )}
    </section>
  );
}

/** When it is due, in the row's corner: overdue in red, today in amber, a day this week by name. */
function DueWord({ row }: { row: FollowRow }) {
  if (!row.due || row.due === "later" || !row.dueDay) return null;
  const word = row.due === "overdue" ? t("overview-morning.due_overdue") : row.due === "today" ? t("overview-morning.due_today") : formatDate(row.dueDay, { weekday: "short" });
  return <span className={cx("shrink-0 text-label font-semibold whitespace-nowrap", row.due === "overdue" ? "text-red" : row.due === "today" ? "text-attention" : "text-ink-2")}>{word}</span>;
}

/** What to follow up: the to-do, where it stands (the To-dos page's words; with what tells it from another of the same
 *  title), and when it is due. The overdue ones it has no place for (overdue for more than a week, or more than three):
 *  one line says how many and opens just them on the To-dos page, to be done, moved or deleted together. */
export function FollowUps({ rows, moreOverdue = [], showFollowAll = true }: { rows: FollowRow[]; moreOverdue?: readonly Todo[]; showFollowAll?: boolean }) {
  return (
    <section>
      <Rule
        title={t("overview-morning.follow")}
        count={rows.length || undefined}
        tone="text-attention"
        link={showFollowAll ? { to: { name: "todos" }, label: t("overview-morning.follow_all"), placementId: OVERVIEW_FOLLOW_ALL } : undefined}
      />
      {rows.length === 0 ? <Quiet>{t("overview-morning.follow_empty")}</Quiet> : rows.map((r) => {
        const pressing = r.due === "today" || r.due === "overdue";
        return (
          <div key={r.todo.id} className="flex items-center gap-3 border-t border-line py-2.5">
            <span aria-hidden className={cx("w-0.5 self-stretch rounded-full", pressing ? "bg-attention" : "bg-transparent")} />
            <div className="min-w-0 flex-1">
              <Line to={{ name: "todos", id: r.todo.id }} className="block truncate text-card-title font-medium text-ink">{r.todo.title}</Line>
              <p className="truncate text-tree-row text-ink-3">
                {todoLook(r.todo, r.status, r.wait, r.status).label}
                {(r.hint || r.madeOn) && ` · ${r.hint ?? t("overview-morning.made_on", { date: formatDate(r.madeOn!, { month: "short", day: "numeric" }) })}`}
              </p>
            </div>
            <DueWord row={r} />
          </div>
        );
      })}
      {moreOverdue.length > 0 && (
        <Line to={{ name: "todos", view: "list" }} before={() => showOnlyTodos(moreOverdue.map((x) => x.id))} className="flex items-center gap-1 border-t border-line py-2.5 text-tree-row text-ink-2 hover:text-ink">
          {t("overview-morning.more_overdue", { count: moreOverdue.length })}
          <Icon name="chevronRight" size={11} className="text-ink-3" />
        </Line>
      )}
    </section>
  );
}

const KIND_ICON: Record<AgendaRow["kind"], IconName> = { meeting: "video", todo: "todo", routine: "clock" };

/** Today by the clock: all-day to-dos first, then each thing at its time, a line where now is; what is past is grey. */
export function Today({ rows, now }: { rows: AgendaRow[]; now: Date }) {
  const nowAt = rows.findIndex((r) => r.at && r.at > now);
  const nowLine = (
    <div className="my-0.5 flex items-center gap-2" aria-label={t("overview-morning.now")}>
      <span className="w-12 shrink-0 font-mono text-submeta font-semibold text-red tabular-nums">{clock(now)}</span>
      <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-red" />
      <span aria-hidden className="h-px flex-1 bg-red" />
    </div>
  );
  return (
    <section>
      <Rule title={t("overview-morning.today")} />
      {rows.length === 0 ? <Quiet>{t("overview-morning.today_empty")}</Quiet> : (
        <>
          {rows.map((r, i) => {
            const past = Boolean(r.at && r.at <= now);
            const note = r.phase || r.ran ? runStatusWord({ phase: r.phase, status: r.ran ?? "" }) : r.kind === "meeting" && r.end ? t("overview-morning.meeting_until", { time: clock(r.end) }) : "";
            const to: Route | undefined = r.kind === "todo" ? { name: "todos", id: r.id } : r.kind === "routine" ? { name: "routines" } : undefined;
            const title = <span className={cx("truncate text-card-title font-medium", past ? "text-ink-3" : "text-ink")}>{r.title}</span>;
            return (
              <Fragment key={r.key}>
                {i === nowAt && nowLine}
                <div className="flex items-center gap-2 py-1.5">
                  <span className="w-12 shrink-0 font-mono text-label text-ink-3 tabular-nums">{r.at ? clock(r.at) : t("overview-morning.all_day")}</span>
                  <Icon name={KIND_ICON[r.kind]} size={14} className={cx("w-5 shrink-0", r.kind === "meeting" ? "text-accent" : "text-ink-3")} />
                  {to ? <Line to={to} className="flex min-w-0 flex-1">{title}</Line> : <span className="flex min-w-0 flex-1">{title}</span>}
                  {note && <span className={cx("shrink-0 text-label whitespace-nowrap", (r.phase ?? r.ran) === "failed" ? "text-red" : "text-ink-3")}>{note}</span>}
                </div>
              </Fragment>
            );
          })}
          {nowAt < 0 && nowLine}
        </>
      )}
    </section>
  );
}
