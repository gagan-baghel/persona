import { useEffect, useId, useMemo, useRef, useState } from "react";
import { formatDate, t } from "../../i18n";
import { parseCommentBlock } from "../../lib/comments";
import { fetchTodoTimeline } from "../../lib/todo-timeline";
import { onTodoReadsChanged } from "../../lib/todo-read-changes";
import type { TodoRound, TodoTimelineEntry } from "../../lib/todo-view-wire";
import { cx } from "../../ui/atoms";
import { DisclosureButton } from "../../ui/Disclosure";
import { useClamped } from "../../ui/use-clamped";
import { Icon } from "../../ui/icons";
import type { TodoTimelineProps } from "./TodoTimelineLazy";

const RECENT_COUNT = 4;
const KNOWN_TYPES: readonly TodoTimelineEntry["type"][] = [
  "instruction", "answer", "relay", "run", "run_started", "run_ended", "run_failed", "interrupted", "ask",
  "decision", "result", "closed", "scope", "review", "parked", "report", "overdue",
];

function entryText(entry: TodoTimelineEntry): string {
  // A fixed owner reply to a needs-user review (server timeline ownerResponse) is an answer entry with only the
  // question and an owner_response line, no text or choice: handle the line before the generic answer fallback or
  // its localized copy never renders.
  if (entry.line?.key === "owner_response") {
    const response = entry.line.args?.response;
    if (response === "decide_yourself") return t("todo-timeline.response_decide");
    if (response === "not_what_i_asked") return t("todo-timeline.response_not_asked");
    if (response === "explain_first") return t("todo-timeline.response_explain");
    return entry.choice || entry.text || t("todo-timeline.entry_answer");
  }
  if (entry.type === "answer") return entry.choice || entry.text || t("todo-timeline.entry_answer");
  if (entry.text) return entry.text;
  const args = entry.line?.args ?? {};
  const run = args.run || entry.run?.title || t("todo-timeline.agent");
  switch (entry.line?.key) {
    case "run_started": return t("todo-timeline.run_started", { run });
    case "continues": return t("todo-timeline.continues", { title: args.title || args.todo || t("todo-timeline.earlier_todo") });
    case "run_ended": return t("todo-timeline.run_ended", { run });
    case "run_failed": return t("todo-timeline.run_failed", { run });
    case "interrupted": return t("todo-timeline.interrupted", { run });
    case "review":
      if (args.verdict === "accepted") return t("todo-timeline.review_accepted");
      if (args.verdict === "cancelled") return t("todo-timeline.review_cancelled");
      if (args.verdict === "rework") return t("todo-timeline.review_rework");
      if (args.verdict === "pending_review") return t("todo-timeline.review_pending");
      return t("todo-timeline.entry_review");
    case "parked": return args.reason || t("todo-timeline.entry_parked");
    case "overdue": return t("todo-timeline.entry_overdue");
    case "scope": return args.change ? t("todo-timeline.scope_changed", { change: args.change }) : t("todo-timeline.entry_scope");
    case "closed":
      if (args.outcome === "canceled") return t("todo-timeline.closed_cancelled");
      if (args.outcome === "reported") return t("todo-timeline.closed_reported");
      return t("todo-timeline.entry_closed");
    case "cannot": return t("todo-timeline.cannot");
    case "report":
      if (args.kind === "question") return t("todo-timeline.report_question");
      if (args.kind === "blocked") return t("todo-timeline.report_blocked");
      if (args.kind === "done") return t("todo-timeline.report_done");
      return t("todo-timeline.entry_report");
    case "answered_by_persona": return args.answer || t("todo-timeline.answered_by_persona");
    case "superseded":
      return args.todo_title ? t("todos.covered_by_todo", { title: args.todo_title }) : t("todos.covered_by_other");
  }
  if (entry.choice) return entry.choice;
  return t(`todo-timeline.entry_${entry.type}`);
}

function actorText(entry: TodoTimelineEntry): string {
  switch (entry.actor.kind) {
    case "owner": return t("todo-timeline.actor_owner");
    case "run": return entry.run?.title || t("todo-timeline.agent");
    case "extension": return t("todo-timeline.actor_extension");
    case "hub": return t("todo-timeline.actor_hub");
    case "lead": return t("todo-timeline.actor_lead");
    default: return t("todo-timeline.actor_persona");
  }
}

const RUN_LINES = new Set(["run_started", "run_ended", "run_failed", "interrupted"]);

// The actor label, or null when the entry's own words already name the run that wrote it ("<run> started"): the
// run's title would otherwise show twice on one row (#30201).
function shownActor(entry: TodoTimelineEntry): string | null {
  const actor = actorText(entry);
  if (entry.actor.kind !== "run" || entry.text || !RUN_LINES.has(entry.line?.key ?? "")) return actor;
  const run = entry.line?.args?.run || entry.run?.title || t("todo-timeline.agent");
  return run === actor ? null : actor;
}

function entryIcon(entry: TodoTimelineEntry): "activity" | "check" | "clock" | "warning" {
  if (entry.type === "run_failed" || entry.type === "interrupted") return "warning";
  if (entry.type === "parked" || entry.type === "overdue" || entry.type === "ask") return "clock";
  if (entry.type === "closed" || entry.type === "result" || entry.type === "answer") return "check";
  return "activity";
}

function roundEntries(round: TodoRound): TodoTimelineEntry[] {
  return [...(round.header ? [round.header] : []), ...round.entries].filter((entry) => KNOWN_TYPES.includes(entry.type));
}

function formattedTime(at: string, full = false): string {
  return formatDate(at, full
    ? { dateStyle: "medium", timeStyle: "short" }
    : { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
}

type TimelineState =
  | { kind: "loading" }
  | { kind: "unsupported" }
  | { kind: "error" }
  | { kind: "ok"; rounds: TodoRound[] };

// A timeline can contain either the quoted composer block or an older flattened projection.
// Require both a selection and a note so ordinary blockquotes keep their original wording.
function selectionComment(text: string) {
  const block = text.trim().replace(/\r\n/g, "\n");
  const flat = /^>?\s*Comment \d+\s*>\s*Selected text:\s*>\s*>\s*(.+?)\s+>\s*>\s*(.+)$/i.exec(block);
  if (flat) return { body: flat[2], quote: flat[1] };
  const raw = /^> ?Comment \d+\n/.test(block) ? block.replace(/^> ?/gm, "") : block;
  if (!/^Comment \d+\nSelected text:\n/.test(raw)) return null;
  const parsed = parseCommentBlock(raw);
  return parsed?.comment?.body && parsed.text ? { body: parsed.comment.body, quote: parsed.text } : null;
}

function progressAction(entry: TodoTimelineEntry, original: boolean) {
  const args = entry.line?.args;
  if (original) return t("todo-timeline.action_original");
  if (entry.type === "report") {
    if (args?.kind === "done") return t("todo-timeline.action_done");
    if (args?.kind === "blocked") return t("todo-timeline.action_blocked");
    if (args?.kind === "question") return t("todo-timeline.action_ask");
  }
  if (entry.type === "review" && args?.verdict === "accepted") return t("todo-timeline.action_accepted");
  return t(`todo-timeline.action_${entry.type}`);
}

function ProgressEntry({ entry, text, detail, agents, sessionTitle, original }: Pick<TodoTimelineProps, "agents" | "sessionTitle"> & {
  entry: TodoTimelineEntry; text: string; detail?: string; original: boolean;
}) {
  const [open, setOpen] = useState(false);
  const bodyId = useId();
  const { ref, cut } = useClamped<HTMLDivElement>(open);
  const run = entry.actor.run?.session_id ? entry.actor.run : entry.run ?? entry.actor.run;
  // Supervision reports can have a run actor without a run reference. Never guess between Agents.
  const matches = run?.session_id
    ? agents?.filter(a => a.session_id === run.session_id && (!run.machine_id || a.machine_id === run.machine_id))
    : agents;
  const linked = matches?.length === 1 ? matches[0] : undefined;
  const session = linked ?? run;
  const runLine = !entry.text && RUN_LINES.has(entry.line?.key ?? entry.type);
  const isAgent = entry.actor.kind === "run" || runLine;
  const name = isAgent && (entry.actor.run?.title?.trim() || entry.run?.title?.trim() ||
    (session && sessionTitle?.(session.machine_id, session.session_id)?.trim()) || linked?.title?.trim() || entry.line?.args?.run);
  const actor = isAgent ? name || t("todo-timeline.agent") : actorText(entry);
  const comment = selectionComment(text);
  const inline = entry.type === "run" && !!entry.text && !comment && !detail && text.length <= 32 && !text.includes("\n");
  const action = inline ? text : progressAction(entry, original);
  const actionOnly = inline || runLine || (!entry.text && (entry.type === "report" || entry.type === "run"));
  const body = actionOnly ? null : comment?.body ?? text;
  return (
    <li data-testid="todo-timeline-entry" data-entry-type={entry.type} className="task-progress-row">
      <span className="task-progress-dot" data-tone={entryIcon(entry)} aria-hidden />
      <div className="min-w-0 flex-1">
        <div className="task-progress-head">
          <strong data-testid="todo-timeline-actor">{actor}</strong>
          <span aria-hidden>·</span>
          <span className="text-ink-2">{action}</span>
          <time dateTime={entry.at} title={formattedTime(entry.at, true)}>{formattedTime(entry.at)}</time>
        </div>
        {(body || detail || comment) && (
          <div id={bodyId} ref={ref} className={open ? undefined : "max-h-[5lh] overflow-hidden"}>
            {body && <p>{body}</p>}
            {comment && <blockquote>{comment.quote}</blockquote>}
            {detail && <div className="mt-1 whitespace-pre-wrap text-meta text-ink-2">{detail}</div>}
          </div>
        )}
        {cut && <DisclosureButton kind="full" open={open} controls={bodyId} onToggle={() => setOpen(v => !v)} />}
      </div>
    </li>
  );
}

export function TodoTimelineSection({ todoId, manager, updatedAt, onProgress, agents, sessionTitle }: TodoTimelineProps) {
  const [state, setState] = useState<TimelineState>({ kind: "loading" });
  const [expanded, setExpanded] = useState(false);
  const [retryCount, setRetryCount] = useState(0);
  const [readRevision, setReadRevision] = useState(0);
  const sequence = useRef(0);
  const selectionKey = `${todoId}\u0000${manager ?? ""}`;
  const previousSelection = useRef(selectionKey);

  useEffect(() => onTodoReadsChanged((change) => {
    if (change === "detail" || (typeof change === "object" && change.id === todoId && (!change.manager || !manager || change.manager === manager))) {
      setReadRevision((n) => n + 1);
    }
  }), [todoId, manager]);

  useEffect(() => {
    if (previousSelection.current !== selectionKey) {
      previousSelection.current = selectionKey;
      setExpanded(false);
      // Switching to another to-do/manager: drop the previous conversation's timeline immediately.
      setState({ kind: "loading" });
    }
    // A refresh of the SAME selection (an `updatedAt` push or a retry) keeps the last rounds/error on screen
    // until the new fetch settles, so the section never blinks out while the owner is reading expanded history.
    const own = ++sequence.current;
    const controller = new AbortController();
    void fetchTodoTimeline(todoId, controller.signal, { manager }).then(
      (timeline) => {
        if (own !== sequence.current || controller.signal.aborted) return;
        setState(timeline === null ? { kind: "unsupported" } : { kind: "ok", rounds: timeline.rounds });
      },
      (error: unknown) => {
        if (own !== sequence.current || controller.signal.aborted || (error instanceof Error && error.name === "AbortError")) return;
        setState({ kind: "error" });
      },
    );
    return () => {
      controller.abort();
      if (sequence.current === own) sequence.current++;
    };
  }, [todoId, manager, updatedAt, retryCount, readRevision, selectionKey]);

  const entries = useMemo(() => state.kind === "ok" ? state.rounds.flatMap(roundEntries) : [], [state]);
  const vertical = !!onProgress;
  const original = vertical && state.kind === "ok" ? state.rounds.find(r => r.kind === "start")?.header : undefined;
  const latest = vertical ? entries.at(-1) : undefined;
  const latestText = latest ? entryText(latest) : "";
  useEffect(() => {
    if (state.kind !== "loading") onProgress?.({ count: entries.length, latest: latestText });
  }, [onProgress, entries.length, latestText, state.kind]);
  const limit = vertical ? 10 : RECENT_COUNT;
  const hasMore = entries.length > limit;
  const recent = expanded ? entries : entries.slice(-limit);
  const shown = vertical ? [...recent].reverse() : recent;

  if (state.kind === "loading" || state.kind === "unsupported" || (state.kind === "ok" && entries.length === 0)) return null;

  return (
    <section data-testid="todo-timeline" aria-label={t("todo-timeline.title")} className={vertical ? "task-progress" : "mt-6 rounded-control border border-line bg-canvas"}>
      {(!vertical || hasMore) && <div className="flex min-w-0 items-center justify-between gap-2 px-3 py-2">
        <h2 className="flex min-w-0 items-center gap-2 text-label font-medium text-ink-2">
          {!vertical && <Icon name="activity" size={12} className="shrink-0 text-ink-3" />}
          <span>{t("todo-timeline.title")}</span>
        </h2>
        {hasMore && (
          <button
            type="button"
            data-testid="todo-timeline-toggle"
            aria-expanded={expanded}
            aria-controls="todo-timeline-list"
            onClick={() => setExpanded((value) => !value)}
            className="touch-hit shrink-0 whitespace-nowrap text-label font-medium text-accent-ink transition-colors hover:text-ink focus-visible:outline-2 focus-visible:outline-accent"
          >
            {t(expanded ? "todo-timeline.show_less" : "todo-timeline.show_more")}
          </button>
        )}
      </div>}
      {state.kind === "error" ? (
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line px-3 py-2 text-meta text-ink-2">
          <span role="status">{t("todo-timeline.load_failed")}</span>
          <button
            type="button"
            data-testid="todo-timeline-retry"
            onClick={() => setRetryCount((value) => value + 1)}
            className="touch-hit shrink-0 whitespace-nowrap font-medium text-accent-ink transition-colors hover:text-ink focus-visible:outline-2 focus-visible:outline-accent"
          >
            {t("todo-timeline.retry")}
          </button>
        </div>
      ) : (
        <ol id="todo-timeline-list" className={vertical ? "px-1" : "border-t border-line px-3"}>
          {shown.map((entry) => {
            const text = entryText(entry);
            const actor = shownActor(entry);
            const detail = [entry.question, entry.reason, entry.line?.args?.error].find((value) => value && value !== text);
            if (vertical) return <ProgressEntry key={entry.id} original={entry === original && entry.type === "instruction"} entry={entry} text={text} detail={detail} agents={agents} sessionTitle={sessionTitle} />;
            return (
              <li
                key={entry.id}
                data-testid="todo-timeline-entry"
                data-entry-type={entry.type}
                className="flex min-w-0 items-start gap-3 border-t border-line/60 py-2.5 first:border-t-0"
              >
                <Icon
                  name={entryIcon(entry)}
                  size={12}
                  className={cx("mt-1 shrink-0", entry.type === "run_failed" || entry.type === "interrupted" ? "text-orange" : "text-ink-3")}
                />
                <div className="min-w-0 flex-1 break-words">
                  {/* The text keeps 12rem before it wraps under the actor, and a long actor truncates on its own line, so a
                      narrow detail pane never squeezes the text into a sliver beside the actor (#30201). */}
                  <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-1">
                    {actor !== null && (
                      <span data-testid="todo-timeline-actor" title={actor} className="min-w-0 max-w-full truncate text-submeta text-ink-3">
                        {actor}
                      </span>
                    )}
                    <span className="min-w-0 grow basis-48 text-meta leading-relaxed text-ink">{text}</span>
                  </div>
                  {detail && <div className="mt-1 whitespace-pre-wrap text-submeta leading-relaxed text-ink-2">{detail}</div>}
                </div>
                <time
                  dateTime={entry.at}
                  title={formattedTime(entry.at, true)}
                  className="shrink-0 text-right text-submeta whitespace-nowrap text-ink-3 tabular-nums"
                >
                  {formattedTime(entry.at)}
                </time>
              </li>
            );
          })}
        </ol>
      )}
    </section>
  );
}
