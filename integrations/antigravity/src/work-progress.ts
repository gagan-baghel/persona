import { lstatSync, readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { nonDaemonShell, toolName, toolString } from "./background.js";
import { completedReply } from "./map.js";
import { explicitInput, lastRelevantStep, liveToolStep, selectForegroundCompletion } from "./turn-lifecycle.js";

interface Worker {
  proc: object | null;
  startedAt: number;
  loadedSessions: ReadonlyMap<string, { loadedAt?: number; inspectOnly?: boolean }>;
  isSessionLoaded(id: string): boolean;
}

interface Task {
  id: string;
  kind: string;
  started_at?: string;
  command?: string;
  [nonDaemonShell]?: true;
}

interface Inventory {
  runningAll: readonly Task[];
  invokedSubagents?: ReadonlyMap<string, string>;
}

interface NativeState {
  killed?: boolean;
  status?: string;
  not_fully_idle?: boolean | number;
  step_count?: number;
  last_modified_time?: string | number | null;
}

export const PROBE_MS = 8 * 60_000;
export const FOREGROUND_LIMIT_MS = 16 * 60_000;
export const CONVERSATION_ID = /^[\da-f]{8}(?:-[\da-f]{4}){3}-[\da-f]{12}$/i;
export const STALE_WORKING = ".persona-stale-working";

export type StaleWorkingRecord =
  | { kind: "step"; mark: number }
  | { kind: "owner"; pid: number; childPid: number };

export function parseStaleWorking(text: string | undefined): StaleWorkingRecord | undefined {
  const trimmed = text?.trim();
  if (!trimmed) return undefined;
  if (trimmed.startsWith("p:")) {
    const parts = trimmed.slice(2).split(":");
    if (parts.length !== 2) return undefined;
    const pid = Number(parts[0]), childPid = Number(parts[1]);
    return Number.isSafeInteger(pid) && pid > 0 && Number.isSafeInteger(childPid) && childPid > 0
      ? { kind: "owner", pid, childPid }
      : undefined;
  }
  const mark = Number(trimmed);
  return Number.isInteger(mark) && mark >= -1 ? { kind: "step", mark } : undefined;
}

const unknownOutcome: Record<string, string> = {
  en: "Result unconfirmed. Check the conversation before retrying.",
  zh: "结果尚未确认。请先查看对话，再重试。",
  ja: "結果を確認できません。再試行の前に会話を確認してください。",
};

export function unknownOutcomeText(locale = process.env.PERSONA_LANG || Intl.DateTimeFormat().resolvedOptions().locale) {
  return unknownOutcome[locale.slice(0, 2).toLowerCase()] ?? unknownOutcome.en;
}

export function promptProbeMs() {
  const raw = process.env.PERSONA_AGY_PROMPT_INACTIVITY_MS;
  const value = Number(raw);
  return raw && Number.isFinite(value) && value >= 0 ? Math.floor(value) : PROBE_MS;
}

function workFloor(worker: Worker, id: string) {
  return Math.max(worker.startedAt, worker.loadedSessions.get(id)?.loadedAt ?? 0) - 2_000;
}

export function ownedTasks(worker: Worker | undefined, id: string, tasks: Inventory) {
  if (!worker?.proc || !worker.isSessionLoaded(id) || worker.loadedSessions.get(id)?.inspectOnly) return [];
  const floor = workFloor(worker, id);
  // An undated record can protect a loaded conversation without proving progress.
  return tasks.runningAll.filter(task => !(Date.parse(task.started_at ?? "") < floor));
}

function swarmWorkers(file: string, coordinator: string): string[] {
  try {
    if (statSync(file).size > 64 << 10) return [];
    const { members } = JSON.parse(readFileSync(file, "utf8"));
    return Object.values(members ?? {}).flatMap(member => {
      const { conversation_id: id, role, killed } = (member ?? {}) as { conversation_id?: unknown; role?: string; killed?: boolean };
      return typeof id === "string" && CONVERSATION_ID.test(id) && id.toLowerCase() !== coordinator &&
        role !== "coordinator" && killed !== true ? [id.toLowerCase()] : [];
    });
  } catch {
    return [];
  }
}

type Export = Parameters<typeof selectForegroundCompletion>[1];
type Step = Export["steps"][number];
type ForegroundTurn = Parameters<typeof selectForegroundCompletion>[0] & Foreground & {
  baseMaxIndex: number;
  workProbed?: boolean;
  yielded?: boolean;
};

interface Foreground {
  exportedBaseMax: number;
  exportBranch: string;
  inputCount: number;
  foregroundAt: number;
  /** Stable hard-cap anchor; steers restart foregroundAt but never this. */
  hardLimitAt?: number;
  foregroundWorkAt?: number;
  wakeCheckedMax: number;
  bgSettledIndex?: number;
  exportProgressIndex?: number;
  wakeScan?: { exportedInputs: number };
}

export function exportProgress(turn: Foreground, exported: Export, now: number, epoch: number): number | undefined {
  if (exported.branch !== turn.exportBranch || turn.wakeScan?.exportedInputs !== turn.inputCount) return;
  const last = lastRelevantStep(exported.steps, turn.exportProgressIndex ?? turn.exportedBaseMax);
  if (last?.type !== "PLANNER_RESPONSE" || last.step_index === undefined) return;
  turn.exportProgressIndex = last.step_index;
  const woke = turn.bgSettledIndex !== undefined && turn.wakeCheckedMax > turn.bgSettledIndex;
  if (completedReply(last) && !woke) return;
  const at = Math.min(now, Date.parse(last.created_at ?? "") - epoch);
  return at > turn.foregroundAt ? at : undefined;
}

function waitsForSwarm(steps: readonly Step[], after: number) {
  const last = lastRelevantStep(steps, after);
  if (last?.step_index === undefined) return false;
  if (last.type === "PLANNER_RESPONSE") return last.tool_calls?.some(isSwarmWait);
  const status = typeof last.status === "string" ? last.status.trim().toUpperCase().replace(/^CORTEX_STEP_STATUS_/, "") : "";
  // agy closes the swarm_wait result at once (DONE) and then stays silent until a board message wakes it (#40640).
  if (last.type !== "GENERIC" || (status !== "PENDING" && status !== "RUNNING" && status !== "DONE")) return false;
  for (let i = steps.length - 1; i >= 0; i--) {
    const step = steps[i]!;
    if ((step.step_index ?? i) <= after || explicitInput(step)) break;
    if (step.type === "PLANNER_RESPONSE") return isSwarmWait(step.tool_calls?.[last.step_index - (step.step_index ?? i) - 1]);
  }
  return false;
}

function isSwarmWait(call: unknown) {
  const name = (call as { name?: string } | undefined)?.name;
  return name === "swarm_wait" || name === "default_api:swarm_wait";
}

type ForegroundDecision =
  | { kind: "done"; reply: NonNullable<ReturnType<typeof selectForegroundCompletion>> }
  | { kind: "background" | "unknown" };

export function createWorkProgress(dir: string, nativeWorking: (state?: NativeState) => boolean, timing: {
  grace: number; quiet: number; probe: number; limit: number; epoch: number;
}, log: (line: string) => void, convDirOf: (id: string) => string | undefined = () => dir) {
  const generated = (id: string, ...parts: string[]) => join(dir, "brain", id, ".system_generated", ...parts);
  const resolveConvDir = (id: string) => convDirOf(id) || dir;

  function phase(turn: ForegroundTurn, now: number) {
    // The hard cap is anchored to the episode's genuine activity timeline. A steer
    // restarts the quiet anchor (foregroundAt) for the new reply but must not extend
    // this deadline, so prefer the steer-stable hardLimitAt when present.
    const limitElapsed = now - (turn.hardLimitAt ?? turn.foregroundAt);
    if (limitElapsed >= timing.limit) return "expired";
    const activityElapsed = now - turn.foregroundAt;
    if (timing.probe > 0 && activityElapsed >= timing.probe && !turn.workProbed) return "probe";
    return "";
  }

  function writtenAt(id: string, requireContent: boolean, convDir = resolveConvDir(id)) {
    const db = join(convDir, "conversations", `${id}.db`);
    let latest = 0;
    for (const file of [db, `${db}-wal`, generated(id, "logs", "transcript.jsonl"), generated(id, "logs", "transcript_full.jsonl")]) {
      try {
        const stat = statSync(file);
        if (!requireContent || stat.size > 0) latest = Math.max(latest, stat.mtimeMs);
      } catch (error) {
        const { code } = error as NodeJS.ErrnoException;
        if (code !== "ENOENT" && code !== "ENOTDIR") return -1;
      }
    }
    return latest;
  }

  /** Newest background task log of a conversation: 0 without one, -1 when they cannot be read. */
  function taskLogsAt(id: string) {
    const tasksDir = generated(id, "tasks");
    let latest = 0;
    try {
      for (const name of readdirSync(tasksDir)) {
        if (!name.endsWith(".log")) continue;
        try {
          latest = Math.max(latest, statSync(join(tasksDir, name)).mtimeMs);
        } catch (error) {
          const { code } = error as NodeJS.ErrnoException;
          if (code !== "ENOENT" && code !== "ENOTDIR") return -1;
        }
      }
    } catch (error) {
      const { code } = error as NodeJS.ErrnoException;
      if (code !== "ENOENT" && code !== "ENOTDIR") return -1;
    }
    return latest;
  }

  function activityAt(id: string, nativeModifiedMs: number, convDir = resolveConvDir(id), quietAfterMs = 0, now = Date.now()) {
    const filesAt = writtenAt(id, false, convDir);
    if (filesAt < 0) return 0;
    let latest = Math.max(nativeModifiedMs > 0 ? nativeModifiedMs : 0, filesAt);
    if (quietAfterMs > 0 && latest > 0 && now - latest >= quietAfterMs) {
      const tasksAt = taskLogsAt(id);
      if (tasksAt < 0) return 0;
      latest = Math.max(latest, tasksAt);
    }
    return latest;
  }

  function swarmProgress(worker: Worker, id: string, states: ReadonlyMap<string, NativeState>) {
    const since = Math.max(Date.now() - (timing.probe || PROBE_MS), workFloor(worker, id));
    const coordDir = resolveConvDir(id);
    return swarmWorkers(generated(id, "swarm", "members.json"), id.toLowerCase()).some(child => {
      if (!nativeWorking(states.get(child))) return false;
      const childDir = resolveConvDir(child);
      return writtenAt(child, true, childDir !== dir ? childDir : coordDir) >= since || taskLogsAt(child) >= since;
    });
  }

  // The worker can own tasks left by another turn, including one in a different loaded session.
  function protectsWorker(worker: Worker, id: string, states: ReadonlyMap<string, NativeState>, inventory: Inventory, finite: boolean) {
    if (!worker.proc || !worker.isSessionLoaded(id) || worker.loadedSessions.get(id)?.inspectOnly) return false;
    if (ownedTasks(worker, id, inventory).some(task => !finite || task.command || task.kind === "workflow" || task.kind === "agent")) return true;
    const floor = workFloor(worker, id);
    for (const [child, at] of inventory.invokedSubagents ?? []) {
      if (Date.parse(at) >= floor && nativeWorking(states.get(child))) return true;
    }
    return swarmProgress(worker, id, states);
  }

  function shellSample(worker: Worker, id: string, inventory: Inventory) {
    const floor = workFloor(worker, id);
    const shells = ownedTasks(worker, id, inventory).filter(task =>
      task[nonDaemonShell] && Date.parse(task.started_at ?? "") >= floor);
    if (!shells.length) return;
    let latest = shells[0]!;
    let latestMs = Date.parse(latest.started_at ?? "");
    for (let i = 1; i < shells.length; i++) {
      const candidate = shells[i]!;
      const ms = Date.parse(candidate.started_at ?? "");
      if (ms >= latestMs) {
        latest = candidate;
        latestMs = ms;
      }
    }
    let bytes;
    try {
      const stat = lstatSync(generated(id, "tasks", latest.id.slice(id.length + 1) + ".log"));
      if (stat.isFile()) bytes = stat.size;
    } catch {}
    return [{ task: latest.id, bytes, ...(shells.length > 1 ? { shell_count: shells.length } : {}) }, latest.command] as const;
  }

  function foreground(worker: Worker, id: string, turn: ForegroundTurn, exported: Export, now: number,
    states: () => ReadonlyMap<string, NativeState>, tasks: () => Inventory): ForegroundDecision | undefined {
    const stage = phase(turn, now);
    let cachedStates: ReadonlyMap<string, NativeState> | undefined;
    const readStates = () => cachedStates ??= states();
    let rejectReason: string | undefined;
    let rejectDetail: Record<string, unknown> | undefined;
    const reply = selectForegroundCompletion(turn, exported, {
      now, graceMs: timing.grace, quietMs: timing.quiet, since: workFloor(worker, id), tasks,
      nativeIdle: stepIndex => {
        const native = readStates().get(id);
        return !!native && !native.killed && native.status === "CASCADE_RUN_STATUS_IDLE" &&
          !native.not_fully_idle && Number.isInteger(native.step_count) && native.step_count! > stepIndex;
      },
      forceAfter: stage === "expired" ? timing.epoch + (turn.foregroundWorkAt ?? turn.foregroundAt) : undefined,
      onReject: (reason, detail) => {
        rejectReason = reason;
        rejectDetail = detail;
      },
    });
    if (reply) return { kind: "done", reply } as const;
    if (!stage || turn.yielded) return;
    const waiting = exported.branch === turn.exportBranch && turn.wakeScan?.exportedInputs === turn.inputCount &&
      (waitsForSwarm(turn.liveSteps, turn.baseMaxIndex) || waitsForSwarm(exported.steps, turn.exportedBaseMax));
    const background = waiting && swarmProgress(worker, id, readStates());
    const [shell, shellCmd] = shellSample(worker, id, tasks()) ?? [];
    if (stage === "expired") {
      // Release as background only when unclosed live run_command work owns the sampled shell and thinking is idle (#39600).
      const shellRelease = !!shell && rejectReason === "foreground_work_active" && !turn.activeThoughtStep && !turn.pendingThought.trim() &&
        turn.liveSteps.some(s => liveToolStep(s) && ((s.tool_calls ?? []) as { name?: unknown; args?: { CommandLine?: unknown; command?: unknown } }[])
          .some(c => toolName(c?.name) === "run_command" && toolString(c?.args?.CommandLine ?? c?.args?.command).trim() === shellCmd?.trim()));
      const outcome = background || shellRelease ? "background" : "unknown";
      log(JSON.stringify({
        event: "agy_foreground_deadline",
        session: id,
        outcome,
        reason: rejectReason ?? "unconfirmed",
        elapsed_ms: now - (turn.hardLimitAt ?? turn.foregroundAt),
        ...(rejectDetail ?? {}),
        ...(shell ?? {}),
        swarm: background,
      }));
      return { kind: outcome } as const;
    }
    turn.workProbed = true;
    if (shell || background) log(JSON.stringify({ event: "agy_prompt_wait", session: id, ...shell, swarm: background }));
    return undefined;
  }

  return {
    protectsWorker, foreground, phase, activityAt,
    quiet(id: string, knownFileMtimeMs = 0) {
      const now = Date.now();
      if (knownFileMtimeMs > 0 && now - knownFileMtimeMs < 60_000) return false;
      const at = writtenAt(id, false);
      return at > 0 && now - at >= 60_000;
    },
  };
}
