/**
 * Pure TypeScript parsing and presentation logic for `Session.workflows`,
 * `Session.subagents`, and `<session>@<agent>` read-only transcript drilldown.
 * Mirrors `apple/Shared/Workflow.swift` and `apple/Persona/Views/Chat/SubagentCard.swift`.
 */

export type WorkflowOutcome = 'running' | 'completed' | 'failed' | 'stopped' | 'stalled';
export type WorkflowAgentRunState = 'running' | 'done' | 'failed' | 'stopped';
export type WorkflowPhaseBlockState = 'done' | 'current' | 'next' | 'stopped';
export type SubagentCardStatus = 'running' | 'done' | 'failed' | 'stopped';

export interface WorkflowToolInfo {
  readonly id?: string;
  readonly name: string;
  readonly summary?: string;
}

export interface WorkflowPhaseStats {
  readonly title: string;
  readonly started: number;
  readonly done: number;
  readonly running: number;
  readonly failed: number;
}

export interface WorkflowAgent {
  readonly id: string;
  readonly session_id?: string;
  readonly label?: string;
  readonly phase?: string;
  readonly running: boolean;
  readonly status?: string;
  readonly started_at?: string;
  readonly ended_at?: string;
  readonly updated_at?: string;
  readonly last_text?: string;
  readonly model?: string;
  readonly latest_tool?: WorkflowToolInfo;
  readonly tokens?: number;
  readonly calls?: number;
}

export interface WorkflowRun {
  readonly task_id: string;
  readonly run_id?: string;
  readonly name?: string;
  readonly summary?: string;
  readonly status: string;
  readonly running: boolean;
  readonly phases: readonly string[];
  readonly phase?: string;
  readonly phase_index?: number;
  readonly phase_count?: number;
  readonly tool_use_id?: string;
  readonly phase_stats: readonly WorkflowPhaseStats[];
  readonly agents_started?: number;
  readonly agents_done?: number;
  readonly agents_failed?: number;
  readonly agents_running?: number;
  readonly tokens?: number;
  readonly calls?: number;
  readonly started_at?: string;
  readonly ended_at?: string;
  readonly updated_at?: string;
  readonly error?: string;
  readonly agents: readonly WorkflowAgent[];
}

export interface WorkflowTally {
  readonly started: number;
  readonly done: number;
  readonly running: number;
  readonly failed: number;
  readonly stopped: number;
}

export interface WorkflowPhaseRows {
  readonly rows: readonly WorkflowAgent[];
  readonly folded: number;
  readonly breakAt: number;
  readonly unlisted: number;
}

export interface WorkflowPhaseBlock {
  readonly id: string;
  readonly index: number;
  readonly title: string;
  readonly started: number;
  readonly done: number;
  readonly running: number;
  readonly failed: number;
  readonly agents: readonly WorkflowAgent[];
  readonly state: WorkflowPhaseBlockState;
  readonly current: boolean;
  readonly growing: boolean;
}

export interface SubagentItem {
  readonly id: string;
  readonly session_id: string;
  readonly type?: string;
  readonly description?: string;
  readonly tool_use_id?: string;
  readonly parent_id?: string;
  readonly fork?: boolean;
  readonly running: boolean;
  readonly background?: boolean;
  readonly started_at?: string;
  readonly updated_at?: string;
  readonly last_text?: string;
  readonly steps?: number;
  readonly last_tool?: WorkflowToolInfo;
  readonly model?: string;
  readonly tokens?: number;
}

export const WORKFLOW_PHASE_ROW_LIMIT: number = 12;

export function isSubagentSessionId(sessionId: string | undefined): boolean {
  return typeof sessionId === 'string' && sessionId.includes('@');
}

function asRecord(value: Object | undefined): Record<string, Object> | undefined {
  if (value === null || value === undefined || typeof value !== 'object' || Array.isArray(value)) {
    return undefined;
  }
  return value as Record<string, Object>;
}

function str(rec: Record<string, Object> | undefined, key: string): string {
  const val = rec?.[key];
  return typeof val === 'string' ? val.trim() : '';
}

function optInt(rec: Record<string, Object> | undefined, key: string): number | undefined {
  const val = rec?.[key];
  return typeof val === 'number' && Number.isFinite(val) ? Math.max(0, Math.trunc(val)) : undefined;
}

function parseToolInfo(raw: Object | undefined): WorkflowToolInfo | undefined {
  const rec = asRecord(raw);
  if (!rec) return undefined;
  const name = str(rec, 'name');
  if (!name) return undefined;
  return {
    id: str(rec, 'id') || undefined,
    name,
    summary: str(rec, 'summary') || undefined
  };
}

export function parseWorkflowAgent(raw: Object | undefined): WorkflowAgent | undefined {
  const rec = asRecord(raw);
  if (!rec) return undefined;
  const id = str(rec, 'id');
  if (!id) return undefined;
  const status = str(rec, 'status') || undefined;
  const running = rec['running'] === true || (rec['running'] === undefined && status === 'running');
  return {
    id,
    session_id: str(rec, 'session_id') || undefined,
    label: str(rec, 'label') || undefined,
    phase: str(rec, 'phase') || undefined,
    running,
    status,
    started_at: str(rec, 'started_at') || undefined,
    ended_at: str(rec, 'ended_at') || undefined,
    updated_at: str(rec, 'updated_at') || undefined,
    last_text: str(rec, 'last_text') || undefined,
    model: str(rec, 'model') || undefined,
    latest_tool: parseToolInfo(rec['latest_tool']),
    tokens: optInt(rec, 'tokens'),
    calls: optInt(rec, 'calls')
  };
}

export function parseWorkflowRun(raw: Object | undefined): WorkflowRun | undefined {
  const rec = asRecord(raw);
  if (!rec) return undefined;
  const runId = str(rec, 'run_id') || undefined;
  const taskId = str(rec, 'task_id') || runId || '';
  if (!taskId) return undefined;
  const status = str(rec, 'status') || (rec['running'] === true ? 'running' : 'completed');
  const running = typeof rec['running'] === 'boolean' ? rec['running'] === true : status === 'running';

  const phases: string[] = Array.isArray(rec['phases'])
    ? (rec['phases'] as Object[]).filter((v: Object) => typeof v === 'string').map((v: Object) => v as string)
    : [];

  const phaseStats: WorkflowPhaseStats[] = [];
  if (Array.isArray(rec['phase_stats'])) {
    for (const item of rec['phase_stats'] as Object[]) {
      const p = asRecord(item);
      if (!p) continue;
      phaseStats.push({
        title: str(p, 'title'),
        started: optInt(p, 'started') ?? 0,
        done: optInt(p, 'done') ?? 0,
        running: optInt(p, 'running') ?? 0,
        failed: optInt(p, 'failed') ?? 0
      });
    }
  }

  const agents: WorkflowAgent[] = [];
  if (Array.isArray(rec['agents'])) {
    for (const item of rec['agents'] as Object[]) {
      const a = parseWorkflowAgent(item);
      if (a) agents.push(a);
    }
  }

  return {
    task_id: taskId,
    run_id: runId,
    name: str(rec, 'name') || undefined,
    summary: str(rec, 'summary') || undefined,
    status,
    running,
    phases,
    phase: str(rec, 'phase') || undefined,
    phase_index: optInt(rec, 'phase_index'),
    phase_count: optInt(rec, 'phase_count'),
    tool_use_id: str(rec, 'tool_use_id') || undefined,
    phase_stats: phaseStats,
    agents_started: optInt(rec, 'agents_started'),
    agents_done: optInt(rec, 'agents_done'),
    agents_failed: optInt(rec, 'agents_failed'),
    agents_running: optInt(rec, 'agents_running'),
    tokens: optInt(rec, 'tokens'),
    calls: optInt(rec, 'calls'),
    started_at: str(rec, 'started_at') || undefined,
    ended_at: str(rec, 'ended_at') || undefined,
    updated_at: str(rec, 'updated_at') || undefined,
    error: str(rec, 'error') || undefined,
    agents
  };
}

export function parseSessionWorkflows(sessionData: Record<string, Object> | undefined): WorkflowRun[] {
  if (!sessionData || !Array.isArray(sessionData['workflows'])) return [];
  const runs: WorkflowRun[] = [];
  for (const item of sessionData['workflows'] as Object[]) {
    const parsed = parseWorkflowRun(item);
    if (parsed) runs.push(parsed);
  }
  return runs;
}

export function shownWorkflows(runs: readonly WorkflowRun[], nowMs: number = Date.now()): WorkflowRun[] {
  const recent = runs.filter((w: WorkflowRun) => {
    if (w.running) return true;
    const stamp = Date.parse(w.ended_at || w.updated_at || '');
    return Number.isFinite(stamp) && nowMs - stamp < 3600 * 1000;
  });
  return recent
    .map((run: WorkflowRun, index: number) => ({ run, index }))
    .sort((a, b) => {
      if (a.run.running !== b.run.running) return a.run.running ? -1 : 1;
      return a.index - b.index;
    })
    .map((entry) => entry.run);
}

export function workflowRunId(run: WorkflowRun): string {
  return run.run_id || run.task_id;
}

export function workflowTitle(run: WorkflowRun): string {
  return run.name || run.summary || 'Workflow';
}

export function workflowOutcome(run: WorkflowRun): WorkflowOutcome {
  if (run.running) return 'running';
  if (run.status === 'failed') return 'failed';
  if (run.status === 'killed') return 'stopped';
  if (run.status === 'stalled') return 'stalled';
  return 'completed';
}

export function workflowAgentRunState(agent: WorkflowAgent): WorkflowAgentRunState {
  if (agent.running) return 'running';
  if (agent.status === 'failed') return 'failed';
  if (agent.status === 'stopped') return 'stopped';
  return 'done';
}

export function workflowAgentTitle(agent: WorkflowAgent): string {
  return agent.label || agent.id;
}

export function workflowAgentDetail(agent: WorkflowAgent): string {
  const toolText = agent.latest_tool
    ? (agent.latest_tool.summary || agent.latest_tool.name)
    : '';
  const parts = [agent.model || '', toolText].filter((part: string) => part.length > 0);
  return parts.join(' · ');
}

export function workflowCountsLabel(run: WorkflowRun): string {
  const done = run.agents_done ?? run.agents.filter((a: WorkflowAgent) => workflowAgentRunState(a) === 'done').length;
  const started = Math.max(run.agents_started ?? run.agents.length, done);
  if (started <= 0) return '';
  return String(done) + '/' + String(started) + (run.running ? '+' : '');
}

export function workflowPhaseLabel(run: WorkflowRun): string {
  if (!run.phase) return '';
  const n = run.phase_count ?? run.phases.length;
  if (run.phase_index && run.phase_index >= 1 && n > 1) {
    return run.phase + ' ' + String(run.phase_index) + '/' + String(n);
  }
  return run.phase;
}

export function workflowTally(run: WorkflowRun): WorkflowTally {
  const listed = run.agents;
  const started = Math.max(0, run.agents_started ?? listed.length);
  const doneRaw = run.agents_done ?? listed.filter((a: WorkflowAgent) => workflowAgentRunState(a) === 'done').length;
  const done = Math.min(started, Math.max(0, doneRaw));
  const runningRaw = run.agents_running ?? listed.filter((a: WorkflowAgent) => a.running).length;
  const running = run.running ? Math.min(started - done, Math.max(0, runningRaw)) : 0;
  const failedListed = run.agents_done === undefined
    ? listed.filter((a: WorkflowAgent) => workflowAgentRunState(a) === 'failed').length
    : 0;
  const failed = Math.min(started - done - running, Math.max(0, run.agents_failed ?? failedListed));
  const stopped = run.running ? 0 : Math.max(0, started - done - running - failed);
  return { started, done, running, failed, stopped };
}

export function workflowNowInfo(run: WorkflowRun): { phase: string; agent: string } | undefined {
  if (!run.running) return undefined;
  const p = run.phase || '';
  let lead: WorkflowAgent | undefined = undefined;
  for (let i = run.agents.length - 1; i >= 0; i--) {
    const a = run.agents[i];
    if (a.running && (!p || a.phase === p)) {
      lead = a;
      break;
    }
  }
  if (!lead) {
    for (let i = run.agents.length - 1; i >= 0; i--) {
      if (run.agents[i].running) {
        lead = run.agents[i];
        break;
      }
    }
  }
  const agent = lead ? workflowAgentTitle(lead) : '';
  if (!p && !agent) return undefined;
  return { phase: p, agent };
}

function buildFallbackPhaseStats(phases: readonly string[], agents: readonly WorkflowAgent[]): WorkflowPhaseStats[] {
  const titles = phases.slice();
  for (const a of agents) {
    const p = a.phase || '';
    if (!titles.includes(p)) titles.push(p);
  }
  return titles.map((t: string): WorkflowPhaseStats => {
    const own = agents.filter((a: WorkflowAgent) => (a.phase || '') === t);
    return {
      title: t,
      started: own.length,
      done: own.filter((a: WorkflowAgent) => workflowAgentRunState(a) === 'done').length,
      running: own.filter((a: WorkflowAgent) => a.running).length,
      failed: own.filter((a: WorkflowAgent) => workflowAgentRunState(a) === 'failed').length
    };
  });
}

export function workflowPhaseBlocks(run: WorkflowRun): WorkflowPhaseBlock[] {
  const listed = run.agents;
  const stats = run.phase_stats.length > 0 ? run.phase_stats : buildFallbackPhaseStats(run.phases, listed);
  if (stats.length === 1 && !stats[0].title && stats[0].started === 0) return [];
  const titles = new Set<string>(stats.map((s: WorkflowPhaseStats) => s.title));
  let currentAt = -1;
  if (run.phase && titles.has(run.phase)) {
    currentAt = stats.findIndex((s: WorkflowPhaseStats) => s.title === run.phase);
  } else if (run.running) {
    currentAt = stats.findIndex((s: WorkflowPhaseStats) => s.running > 0);
  }
  const outcome = workflowOutcome(run);

  return stats.map((st: WorkflowPhaseStats, i: number): WorkflowPhaseBlock => {
    const current = run.running && i === currentAt;
    const running = run.running ? st.running : 0;
    let state: WorkflowPhaseBlockState;
    if (running > 0 || current) {
      state = 'current';
    } else if (st.started === 0) {
      if (currentAt >= 0 && i < currentAt) state = 'done';
      else if (i === currentAt && !run.running) state = outcome === 'completed' ? 'done' : 'stopped';
      else state = 'next';
    } else if (st.done + st.failed >= st.started) {
      state = 'done';
    } else {
      state = run.running ? 'done' : 'stopped';
    }
    const own = listed.filter((a: WorkflowAgent) => (a.phase || '') === st.title || (!st.title && !titles.has(a.phase || '')));
    return {
      id: String(i) + ':' + st.title,
      index: i,
      title: st.title,
      started: st.started,
      done: st.done,
      running,
      failed: st.failed,
      agents: own,
      state,
      current,
      growing: run.running && (running > 0 || current)
    };
  });
}

export function workflowPhaseBlockRows(
  block: WorkflowPhaseBlock,
  showAll: boolean = false,
  limit: number = WORKFLOW_PHASE_ROW_LIMIT
): WorkflowPhaseRows {
  const unlisted = Math.max(0, block.started - block.agents.length);
  if (showAll) {
    return { rows: block.agents, folded: 0, breakAt: block.agents.length, unlisted };
  }
  const from = unlisted > 0 ? Math.max(0, block.agents.length - limit) : 0;
  const shown = block.agents.map((a: WorkflowAgent, i: number) => a.running || (i >= from && i < from + limit));
  const rows = block.agents.filter((_a: WorkflowAgent, i: number) => shown[i]);
  const firstHidden = shown.indexOf(false);
  const breakAt = firstHidden >= 0 ? shown.slice(0, firstHidden).filter((v: boolean) => v).length : rows.length;
  return {
    rows,
    folded: block.agents.length - rows.length,
    breakAt,
    unlisted
  };
}

export function workflowElapsedSeconds(run: WorkflowRun, nowMs: number = Date.now()): number | undefined {
  const start = Date.parse(run.started_at || '');
  if (!Number.isFinite(start)) return undefined;
  const endStr = run.ended_at || (run.running ? '' : run.updated_at || '');
  const end = endStr ? Date.parse(endStr) : nowMs;
  if (!Number.isFinite(end)) return undefined;
  return Math.max(0, Math.floor((end - start) / 1000));
}

export function formatWorkflowDuration(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  if (s < 60) return String(s) + 's';
  if (s < 3600) return String(Math.floor(s / 60)) + 'm ' + String(s % 60) + 's';
  return String(Math.floor(s / 3600)) + 'h ' + String(Math.floor((s % 3600) / 60)) + 'm';
}

export function parseSubagentItem(raw: Object | undefined, parentSessionId: string = ''): SubagentItem | undefined {
  const rec = asRecord(raw);
  if (!rec) return undefined;
  const id = str(rec, 'id');
  const sid = str(rec, 'session_id') || (parentSessionId && id ? parentSessionId + '@' + id : '');
  if (!id || !sid) return undefined;
  return {
    id,
    session_id: sid,
    type: str(rec, 'type') || undefined,
    description: str(rec, 'description') || undefined,
    tool_use_id: str(rec, 'tool_use_id') || undefined,
    parent_id: str(rec, 'parent_id') || undefined,
    fork: rec['fork'] === true ? true : undefined,
    running: rec['running'] === true,
    background: rec['background'] === true ? true : undefined,
    started_at: str(rec, 'started_at') || undefined,
    updated_at: str(rec, 'updated_at') || undefined,
    last_text: str(rec, 'last_text') || undefined,
    steps: optInt(rec, 'steps'),
    last_tool: parseToolInfo(rec['last_tool']),
    model: str(rec, 'model') || undefined,
    tokens: optInt(rec, 'tokens')
  };
}

export function parseSessionSubagents(sessionData: Record<string, Object> | undefined): SubagentItem[] {
  if (!sessionData || !Array.isArray(sessionData['subagents'])) return [];
  const parentId = str(sessionData, 'session_id') || str(sessionData, 'id');
  const out: SubagentItem[] = [];
  for (const item of sessionData['subagents'] as Object[]) {
    const parsed = parseSubagentItem(item, parentId);
    if (parsed) out.push(parsed);
  }
  return out;
}

export function buildSubagentPayload(
  parentData: Record<string, Object>,
  agent: { readonly id: string; readonly session_id?: string; readonly label?: string; readonly description?: string; readonly type?: string; readonly running?: boolean; readonly status?: string; readonly updated_at?: string; readonly started_at?: string; readonly last_text?: string; readonly model?: string }
): Record<string, Object> {
  const parentId = str(parentData, 'session_id') || str(parentData, 'id');
  const machine = str(parentData, 'machine_id');
  const manager = str(parentData, 'manager');
  const cwd = str(parentData, 'cwd');
  const sid = agent.session_id || (parentId + '@' + agent.id);
  const title = agent.description || agent.label || agent.type || agent.id;
  const archived = parentData['archived'] === true;
  const running = agent.running === true;
  const state = archived ? 'offline' : running ? 'working' : 'idle';
  const status = archived ? 'offline' : running ? 'working' : (agent.status || 'done');
  return {
    id: sid,
    session_id: sid,
    machine_id: machine,
    manager,
    cwd,
    agent: str(parentData, 'agent') || str(parentData, 'launcher') || 'claude',
    title,
    last_text: agent.last_text || '',
    updated_at: agent.updated_at || '',
    created_at: agent.started_at || '',
    model: agent.model || '',
    state,
    status,
    archived,
    parent_session_id: parentId,
    is_subagent: true,
    source_kind: 'subagent_transcript',
    read_only: true,
    can_fork: false,
    capabilities: {
      read: true,
      send: false,
      interrupt: false,
      approve: false,
      terminal: false,
      attach: false,
      fork: false,
      rewind: false,
      rewind_code: false,
      edit_in_place: false,
      modes: false
    }
  };
}
