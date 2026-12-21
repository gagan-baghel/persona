// Background workflows (#2935, docs/protocol/agent-states.md "Background workflows and Monitor"): what the first
// screen reads about them is in lib/workflow-reads.ts, which this file re-exports. Here: the run's own card (#3434: one
// block per phase, a progress bar in parts) as its detail (views/chat/WorkflowRun.tsx, a lazy chunk) draws it.
import { t } from "../i18n";
import { took } from "./tasks";
import type { Workflow, WorkflowAgent, WorkflowPhaseStats } from "./types";
import { agentLabel, agentRunState, ms, workflowStatus, type WorkflowTally } from "./workflow-reads";

export {
  activeBackgroundCommands,
  agentLabel,
  agentRunState,
  backgroundCommandLine,
  backgroundCount,
  backgroundLine,
  backgroundWaitLine,
  heldBackgroundCommands,
  NO_WORKFLOW_CALLS,
  otherBackground,
  recentWorkflows,
  runningWorkflows,
  STRIP_CELLS,
  waitingOnWorkflow,
  WORKFLOW_KEEP_MS,
  workflowAgentFor,
  workflowCalls,
  workflowCallsKey,
  workflowCounts,
  workflowDurationMs,
  workflowElapsed,
  workflowLine,
  workflowName,
  workflowPhase,
  workflowProgress,
  workflowShortLine,
  workflowStatus,
  workflowStrip,
  workflowTally,
  workflowTaskStatus,
  type AgentRunState,
  type BackgroundLine,
  type HeldBackgroundInput,
  type StripCell,
  type WaitLine,
  type WorkflowCalls,
  type WorkflowStatus,
  type WorkflowTally,
} from "./workflow-reads";

/** How long an agent has run (or ran): "2 min"; "" when the hub does not say when it started. */
export function agentElapsed(a: WorkflowAgent, now: number): string {
  const start = ms(a.started_at);
  if (start === null) return "";
  const end = a.running ? now : (ms(a.ended_at) ?? ms(a.updated_at));
  return end === null ? "" : took(Math.max(0, Math.floor((end - start) / 1000)));
}

/** Its model and latest tool, for a wide row: "claude-sonnet · Reading example.go". */
export function agentDetail(a: WorkflowAgent): string {
  const tool = a.latest_tool ? a.latest_tool.summary?.trim() || a.latest_tool.name : "";
  return [a.model?.trim() ?? "", tool].filter(Boolean).join(" · ");
}

/** Where a block stands: its agents all back (done), some running (current), none started yet (next), or the run
 *  ended with some of them not back (stopped). */
export type PhaseState = "done" | "current" | "next" | "stopped";

/** One phase of a run as its card draws it. */
export interface PhaseBlock {
  /** The phase as the script names it ("": the agents whose phase is not known). */
  title: string;
  started: number;
  done: number;
  running: number;
  failed: number;
  /** Its agents the hub listed (the newest 60 of the run), in the order they started. */
  agents: WorkflowAgent[];
  state: PhaseState;
  /** The run is in this phase now: its block is lit. */
  current: boolean;
  /** More may still start in it: its count reads "5/8+". */
  growing: boolean;
}

/** Counts from the agents listed, for a hub without phase_stats: declared phases first, then any other an agent names,
 *  then the agents without one. They undercount once a run has more agents than the hub lists. */
function statsFromAgents(w: Workflow, agents: WorkflowAgent[]): WorkflowPhaseStats[] {
  const titles = [...(w.phases ?? [])];
  for (const a of agents) if (!titles.includes(a.phase ?? "")) titles.push(a.phase ?? "");
  return titles.map((title) => {
    const in_ = agents.filter((a) => (a.phase ?? "") === title);
    const states = in_.map(agentRunState);
    return {
      title,
      started: in_.length,
      running: states.filter((s) => s === "running").length,
      done: states.filter((s) => s === "done").length,
      failed: states.filter((s) => s === "failed").length,
    };
  });
}

/** Its phases, one block each, in the script's order (then undeclared ones, then agents without a phase). */
export function workflowPhaseBlocks(w: Workflow): PhaseBlock[] {
  const agents = w.agents ?? [];
  const stats = w.phase_stats?.length ? w.phase_stats : statsFromAgents(w, agents);
  // a run that names no phases at all: one block of its agents, or nothing when it has none
  if (stats.length === 1 && !stats[0].title && !stats[0].started) return [];
  const titled = Boolean(w.phase) && stats.some((s) => s.title === w.phase);
  // where the run is now: the phase of its newest running agent, else the first block with an agent running
  const currentAt = titled ? stats.findIndex((s) => s.title === w.phase) : w.running ? stats.findIndex((s) => s.running > 0) : -1;
  return stats.map((st, i) => {
    const failed = st.failed ?? 0;
    const current = w.running && i === currentAt;
    let state: PhaseState;
    if (st.running > 0 || current) state = "current";
    // none started (as far as the hub says): passed when the run went on beyond it; the phase an ended run stopped in
    // (a hub that lists neither its agents nor phase_stats) did run, done or not
    else if (!st.started) state = currentAt >= 0 && i < currentAt ? "done" : i === currentAt && !w.running ? (workflowStatus(w) === "completed" ? "done" : "stopped") : "next";
    else if (st.done + failed >= st.started) state = "done";
    else state = w.running ? "done" : "stopped";
    return {
      title: st.title,
      started: st.started,
      done: st.done,
      running: w.running ? st.running : 0,
      failed,
      agents: agents.filter((a) => (a.phase ?? "") === st.title || (!st.title && !stats.some((x) => x.title === a.phase))),
      state,
      current,
      growing: w.running && (st.running > 0 || current),
    };
  });
}

/** A block's count: done of started, "+" while more may start in it ("5/8+"). */
export function phaseCount(b: PhaseBlock): string {
  return `${b.done}/${b.started}${b.growing ? "+" : ""}`;
}

/** A block's name ("" is the agents whose phase is not known). */
export function phaseTitle(b: PhaseBlock): string {
  return b.title || t("lib-workflows.phase_untitled");
}

/** At most this many agents are rows in a block; the quiet ones after them fold into "n more". */
export const PHASE_ROWS = 12;

/** How a block's rows stand: `rows` in start order; `folded` the listed ones not shown ("n more" opens them all), the
 *  first of them where `breakAt` rows have been shown; `unlisted` the block's earliest agents, which the hub no longer
 *  lists (it keeps the run's newest 60), said above its first row. */
export interface PhaseRows {
  rows: WorkflowAgent[];
  folded: number;
  breakAt: number;
  unlisted: number;
}

/**
 * The rows a block shows, in the order its agents started (never reordered, so nothing jumps as they finish), running
 * ones always. Normally its first PHASE_ROWS: the quiet tail folds. Once the hub's cap has cut into the block (it drops
 * the run's oldest agent each time one starts anywhere in the run), its last PHASE_ROWS instead: anchored to the end,
 * the rows stay put as the cap moves on, and all that is hidden comes before them.
 */
export function phaseRows(b: PhaseBlock, all = false, limit = PHASE_ROWS): PhaseRows {
  const unlisted = Math.max(0, b.started - b.agents.length);
  if (all) return { rows: b.agents, folded: 0, breakAt: b.agents.length, unlisted };
  const from = unlisted > 0 ? Math.max(0, b.agents.length - limit) : 0;
  const shown = (a: WorkflowAgent, i: number) => a.running || (i >= from && i < from + limit);
  const rows = b.agents.filter(shown);
  const firstHidden = b.agents.findIndex((a, i) => !shown(a, i));
  const breakAt = firstHidden < 0 ? rows.length : b.agents.slice(0, firstHidden).filter(shown).length;
  return { rows, folded: b.agents.length - rows.length, breakAt, unlisted };
}

/** "Verify: verify:chat-rich" while it runs: the phase it is in and its newest agent running there. */
export function workflowCurrent(w: Workflow): { phase: string; agent: string } | null {
  if (!w.running) return null;
  const agents = [...(w.agents ?? [])].reverse();
  const phase = w.phase ?? "";
  const lead = agents.find((a) => a.running && (!phase || a.phase === phase)) ?? agents.find((a) => a.running);
  const agent = lead ? agentLabel(lead) : "";
  return phase || agent ? { phase, agent } : null;
}

/** The bar's parts in order (done, running, failed, stopped): where each starts and how much of the bar it is (0…1). */
export function tallyParts(c: WorkflowTally): { key: "done" | "running" | "failed" | "stopped"; from: number; size: number }[] {
  const total = c.started || 1;
  let at = 0;
  return (["done", "running", "failed", "stopped"] as const).map((key) => {
    const size = c.started ? c[key] / total : 0;
    const part = { key, from: at, size };
    at += size;
    return part;
  });
}
