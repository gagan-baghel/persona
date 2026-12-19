// Background workflows (#2935, docs/protocol/agent-states.md "Background workflows and Monitor"): a Claude Code agent whose turn ended to
// wait for its Workflow run is still at work. What the rows, the chat's header, the task cards and the run's own card
// (#3434: one block per phase, a progress bar in parts) say about them.
// Newer hubs send Session.workflows; an older one only lists the run in background (kind "workflow"). Fields a hub may
// not have yet (phase_stats, tool_use_id, agents_failed…) are read when they are there; without them it says less.
// What the first screen reads (the rows, the chat's header and Background chip, the run's card in the chat) is here;
// the run's detail (views/chat/WorkflowRun.tsx: its phase blocks, rows and progress bar) reads lib/workflows.ts, which
// only lazy chunks import, so that part loads with it (src/chunk-groups.ts).
import { t } from "../i18n";
import { backgroundWaiting, stateOf } from "./format";
import { took } from "./tasks";
import { isBlockingBackground } from "./types";
import type { AgentState, Session, Workflow, WorkflowAgent } from "./types";
import type { AgentStatus } from "./work-groups";

export type WorkflowStatus = "running" | "completed" | "failed" | "killed" | "stalled";

export function workflowStatus(w: Workflow): WorkflowStatus {
  if (w.running) return "running";
  return (["failed", "killed", "stalled"] as const).find((s) => s === w.status) ?? "completed";
}

/** Its runs still running. On a summary row (`summary=1`) its `workflow_progress`, the newest running run without its
 *  agents and phases, stands for them (#5888), even when the store kept an older complete row's `workflows`: fresh
 *  summary counts win, as in `backgroundWork`. */
export function runningWorkflows(s: Session | undefined): Workflow[] {
  if (typeof s?.waiting === "boolean") return s.workflow_progress?.running ? [s.workflow_progress] : [];
  return (s?.workflows ?? []).filter((w) => w.running);
}

/** Its background tasks other than workflow runs (those have their own cards), newest hub or not. */
export function otherBackground(s: Session | undefined) {
  const runs = s?.workflows;
  // An older hub lists a run only in background: there it is a task like the others.
  return (s?.background ?? []).filter((b) => b.kind !== "workflow" || !runs);
}

/** Complete details count workflow runs once. The panel retains services too. Summary background_count excludes services and can include workflows,
 * so their separate scalar must not be added to it. */
export function backgroundCount(s: Session | undefined): number {
  if (typeof s?.waiting === "boolean") return s.background_count ?? 0;
  return otherBackground(s).length + runningWorkflows(s).length;
}

export function workflowName(w: Workflow): string {
  return w.name?.trim() || w.summary?.trim() || t("lib-workflows.untitled");
}

/** "Verify 2/2", "Verify", "" */
export function workflowPhase(w: Workflow): string {
  if (!w.phase) return "";
  const n = w.phases?.length || w.phase_count || 0; // a summary row's run has no phases, only how many (#5888)
  return w.phase_index && n ? `${w.phase} ${w.phase_index}/${n}` : w.phase;
}

/** How long it has run (or ran): "14 min". */
export function workflowElapsed(w: Workflow, now: number): string {
  const start = Date.parse(w.started_at ?? "");
  if (!Number.isFinite(start)) return "";
  const end = w.running ? now : Date.parse(w.ended_at ?? "") || now;
  return took(Math.max(0, Math.floor((end - start) / 1000)));
}

/** "169/185+" — the total is not known before it ends: done of those started so far, "+" while it runs (the script
 *  starts more as it goes); "169/185" once it has ended. */
export function workflowCounts(w: Workflow): string {
  return `${w.agents_done ?? 0}/${w.agents_started ?? 0}${w.running ? "+" : ""}`;
}

/** For a narrow row: what moves first, so truncation keeps it: 169/185+ · parity-audit · Verify (+1). */
export function workflowShortLine(s: Session | undefined): string {
  const runs = runningWorkflows(s);
  if (!runs.length) return (s?.running_workflows ?? 0) > 0 || (s?.background ?? []).some((b) => b.kind === "workflow") ? t("lib-workflows.running_in_background") : "";
  const w = runs[0];
  const line = [workflowCounts(w), workflowName(w), w.phase ?? ""].filter(Boolean).join(" · ");
  return runs.length > 1 ? `${line} +${runs.length - 1}` : line;
}

/** One line for a row or a card: Background workflow "parity-audit" · Verify 2/2 · 169/185+ · 14 min (waiting on 2). */
export function workflowLine(s: Session | undefined, now: number): string {
  const runs = runningWorkflows(s);
  if (!runs.length) {
    // an older hub: it only says a workflow runs (a summary's background is an older row's, kept by the store)
    const said = typeof s?.waiting === "boolean" ? (s.running_workflows ?? 0) > 0 : (s?.background ?? []).some((b) => b.kind === "workflow");
    return said ? t("lib-workflows.running_in_background") : "";
  }
  const w = runs[0];
  const parts = [t("lib-workflows.line_name", { name: workflowName(w) }), workflowPhase(w), workflowCounts(w), workflowElapsed(w, now)].filter(Boolean);
  const line = parts.join(" · ");
  return runs.length > 1 ? t("lib-workflows.line_more", { line, count: runs.length }) : line;
}

/** The workflow agent with this session id among s's runs, for the side panel's title. */
export function workflowAgentFor(s: Session | undefined, sid: string): { run: Workflow; agent: WorkflowAgent } | null {
  for (const run of s?.workflows ?? []) {
    const agent = run.agents?.find((a) => a.session_id === sid);
    if (agent) return { run, agent };
  }
  return null;
}

// ── the run's card (#3434) ──

/** Ended runs stay listed (and the chat's "Background" chip stays) this long after they ended: the node's workflowKeep. */
export const WORKFLOW_KEEP_MS = 24 * 60 * 60 * 1000;

export const ms = (ts?: string): number | null => {
  const v = Date.parse(ts ?? "");
  return Number.isFinite(v) ? v : null;
};

/** When it ended, or its last sign of life when the hub does not say. */
function endedAt(w: Workflow): number | null {
  return ms(w.ended_at) ?? ms(w.updated_at) ?? ms(w.started_at);
}

/** Its runs still running, and those that ended within the last day (the node lists them that long; an older one may
 *  list them longer): what the chat's Background tasks button and panel show. */
export function recentWorkflows(s: Session | undefined, now: number): Workflow[] {
  return (s?.workflows ?? []).filter((w) => {
    if (w.running) return true;
    const end = endedAt(w);
    return end === null || now - end <= WORKFLOW_KEEP_MS;
  });
}

/** What one of its agents is doing: running, back with its result, failed, or stopped when the run ended without it. */
export type AgentRunState = "running" | "done" | "failed" | "stopped";

export function agentRunState(a: WorkflowAgent): AgentRunState {
  if (a.running) return "running";
  if (a.status === "failed") return "failed";
  if (a.status === "stopped") return "stopped";
  return "done";
}

export function agentLabel(a: WorkflowAgent): string {
  return a.label?.trim() || t("lib-workflows.agent");
}

/** Its agents by how they stand, for the progress bar: those back, still running, failed, and stopped by its end. */
export interface WorkflowTally {
  started: number;
  done: number;
  running: number;
  failed: number;
  stopped: number;
}

export function workflowTally(w: Workflow): WorkflowTally {
  const started = Math.max(0, w.agents_started ?? 0);
  const done = Math.min(started, Math.max(0, w.agents_done ?? 0));
  const running = w.running ? Math.min(started - done, Math.max(0, w.agents_running ?? 0)) : 0;
  const failed = Math.min(started - done - running, Math.max(0, w.agents_failed ?? 0));
  // the ones not back when it ended (while it runs, the rest is not known yet: a hub before #5511 counts failures as done)
  const stopped = w.running ? 0 : started - done - running - failed;
  return { started, done, running, failed, stopped };
}

// ── the run's card in the chat (#5030, after cindy's AgentTaskCard) ──

/** The task card's status word for a run: killed (stopped by hand) and stalled (no word from it for 30 minutes, its
 *  claude gone) both read Stopped; neither is known to have failed, and only a failure is red. */
export function workflowTaskStatus(w: Workflow): AgentStatus {
  const s = workflowStatus(w);
  return s === "killed" || s === "stalled" ? "stopped" : s;
}

/** How long an ended run ran (ms), to its end or its last sign of life; null while it runs or when the hub does not say. */
export function workflowDurationMs(w: Workflow): number | null {
  const start = ms(w.started_at);
  const end = w.running ? null : (ms(w.ended_at) ?? ms(w.updated_at));
  return start === null || end === null ? null : Math.max(0, end - start);
}

/** The card's progress line: its agents back (done or failed) of those started, and the phase it is in while it runs. */
export function workflowProgress(w: Workflow): { phase: string; done: number; total: number } | null {
  const c = workflowTally(w);
  if (!c.started) return null;
  return { phase: w.running ? (w.phase?.trim() ?? "") : "", done: c.done + c.failed, total: c.started };
}

/** One square of the card's strip: how an agent stands ("unknown": one the hub no longer lists that the counts do not
 *  account for), and its label when the hub lists it. */
export interface StripCell {
  state: AgentRunState | "unknown";
  label?: string;
}

/** At most this many squares in the strip; the rest is "+n". */
export const STRIP_CELLS = 40;

/**
 * The card's strip: one square per agent in the order they started, the first `max` of them, and how many more. The
 * hub lists only the run's newest agents: the earlier ones it leaves out are squares too, their states what the run's
 * counts leave over once the listed ones are counted (done first: the oldest are the likeliest back).
 */
export function workflowStrip(w: Workflow, max = STRIP_CELLS): { cells: StripCell[]; more: number } {
  const listed = w.agents ?? [];
  const tally = workflowTally(w);
  const total = Math.max(tally.started, listed.length);
  const cells: StripCell[] = [];
  let unlisted = total - listed.length;
  if (unlisted > 0) {
    const seen = { done: 0, running: 0, failed: 0, stopped: 0 };
    for (const a of listed) seen[agentRunState(a)]++;
    for (const s of ["done", "failed", "stopped", "running"] as const) {
      const n = Math.min(unlisted, Math.max(0, tally[s] - seen[s]));
      for (let i = 0; i < n && cells.length < max; i++) cells.push({ state: s });
      unlisted -= n;
    }
    for (let i = 0; i < unlisted && cells.length < max; i++) cells.push({ state: "unknown" });
  }
  for (const a of listed) {
    if (cells.length >= max) break;
    cells.push({ state: agentRunState(a), label: agentLabel(a) });
  }
  return { cells, more: total - cells.length };
}

/** The Workflow calls of a chat with a run the hub lists (#3434), by tool_use_id, with when each run started (ms, NaN when
 *  the hub does not say): those draw the run's card, inside the turn's folded work like every tool call (super rule 2). */
export interface WorkflowCalls {
  known: ReadonlySet<string>;
  startedAt: ReadonlyMap<string, number>;
}

export const NO_WORKFLOW_CALLS: WorkflowCalls = { known: new Set(), startedAt: new Map() };

/** What `workflowCalls` depends on: it is the same while this is (a run's progress, or its end, does not change it). */
export function workflowCallsKey(runs: Workflow[] | undefined): string {
  return (runs ?? []).filter((w) => w.tool_use_id).map((w) => `${w.tool_use_id}:${w.started_at ?? ""}`).join(",");
}

export function workflowCalls(runs: Workflow[] | undefined): WorkflowCalls {
  const known = new Set<string>();
  const startedAt = new Map<string, number>();
  for (const w of runs ?? []) {
    if (!w.tool_use_id) continue;
    known.add(w.tool_use_id);
    startedAt.set(w.tool_use_id, ms(w.started_at) ?? NaN);
  }
  return known.size ? { known, startedAt } : NO_WORKFLOW_CALLS;
}

/** What the running bar says once the turn is over and a workflow keeps the agent working (#3434): the run it waits for
 *  (the first running one, as the rows say) and where its clock starts. Background subagents, waiting commands and
 *  working commands have their own selectors below and in background-work.ts. */
export interface BackgroundLine {
  run: Workflow;
  /** Other runs running besides it. */
  more: number;
  /** The run's start. */
  since?: string;
  /** A hub from before background_working (#3127) running a workflow: background only when no turn of the agent's
   *  own shows (no status line, no live work line). */
  guessed: boolean;
}

/** A hub from #3127 on: it sends background_working (omitted when false), and with it each run's tool_use_id and each
 *  agent's status. */
function knowsBackgroundWorking(runs: Workflow[]): boolean {
  return runs.some((w) => w.tool_use_id || w.phase_count || w.agents?.some((a) => a.status));
}

export function backgroundLine(s: Session | undefined): BackgroundLine | null {
  if (!s) return null;
  const runs = runningWorkflows(s);
  if (!runs.length) return null;
  const guessed = s.background_working === undefined && stateOf(s) === "working" && !knowsBackgroundWorking(s.workflows ?? []);
  if (s.background_working !== true && !guessed) return null;
  const run = runs[0];
  return { run, more: runs.length - 1, ...(run.started_at ? { since: run.started_at } : {}), guessed };
}

/** What an agent waiting in the background waits on (#6045, Session.background_waiting): its first background
 *  command's description (or command, on one line), how many more, and since when it waits. Null otherwise. */
export interface WaitLine {
  what: string;
  more: number;
  since?: string;
  /** Since when its commands used no CPU and wrote no output (#13744): a Working line that says it looks stuck. */
  stalled?: string;
}

function backgroundCommands(s: Session) {
  const tasks = s.background?.filter(isBlockingBackground) ?? [];
  // Keep the label-only line for peers that supply the flag without a task list.
  if (s.background?.length && !tasks.length) return null;
  return tasks.filter((b) => b.kind === "shell" || b.kind === "monitor");
}

function commandLine(tasks: NonNullable<Session["background"]>, since?: string): WaitLine {
  const first = tasks[0];
  const description = first?.description?.trim() ?? "";
  const text = description.startsWith("Cron:")
    ? description.match(/(?:,|\n)\s*Prompt:[ \t]*([^\r\n]*)/)?.[1] ?? ""
    : description || first?.command || "";
  const what = text.split("\n", 1)[0]!.trim();
  return { what, more: Math.max(0, tasks.length - 1), ...(since ? { since } : {}) };
}

export function backgroundWaitLine(s: Session | undefined): WaitLine | null {
  if (!s || !backgroundWaiting(s)) return null;
  const tasks = backgroundCommands(s);
  return tasks && commandLine(tasks, s.state_since);
}

/** A real background command after the turn (#7341): the same first command and count as the wait line, but timed from
 *  that command's own start. No listed command still returns the empty line, so the bar can show its label alone. */
export function backgroundCommandLine(s: Session | undefined): WaitLine | null {
  if (s?.background_working !== true) return null;
  const tasks = backgroundCommands(s);
  if (!tasks) return null;
  const line = commandLine(tasks, tasks[0]?.started_at);
  return s.background_stalled_since && !s.background_waiting ? { ...line, stalled: s.background_stalled_since } : line;
}

const TERMINAL_TASK_STATUSES = new Set(["completed", "ended", "done", "failed", "killed", "stopped"]);

export interface HeldBackgroundInput {
  state: AgentState;
  backgroundEnded: boolean;
  streaming: boolean;
  outgoing: boolean;
  awaiting: boolean;
  replyFinished: boolean;
}

/** Running shell/monitor background commands still open (no terminal status or ended_at). */
export function activeBackgroundCommands(s: Session | undefined): NonNullable<Session["background"]> {
  if (!s) return [];
  return (backgroundCommands(s) ?? []).filter((b) => (!b.status || !TERMINAL_TASK_STATUSES.has(b.status)) && !b.ended_at);
}

/** Running shell/monitor background commands still holding an open foreground turn after the reply is written. */
export function heldBackgroundCommands(
  s: Session | undefined,
  active: HeldBackgroundInput,
): NonNullable<Session["background"]> {
  if (!s || active.state !== "working" || active.backgroundEnded || active.streaming || active.outgoing || active.awaiting || !active.replyFinished) {
    return [];
  }
  return activeBackgroundCommands(s);
}

/** The hub says the agent's turn is over and a workflow it launched keeps it working: the chat draws that turn finished. */
export function waitingOnWorkflow(s: Session | undefined): boolean {
  return Boolean(s?.background_working) && runningWorkflows(s).length > 0;
}
