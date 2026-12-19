import { readFileSync as fsReadFileSync } from "node:fs";
import { availableParallelism as osAvailableParallelism, cpus as osCpus, freemem as osFreemem, totalmem as osTotalmem } from "node:os";
import { performance } from "node:perf_hooks";
import { setTimeout as delay } from "node:timers/promises";

export const SHARED_ACP_MIN = 1;
export const SHARED_ACP_MAX = 64;
export const SHARED_ACP_FALLBACK = 4;
export const SHARED_ACP_BYTES_PER_WORKER = 2 * 1024 * 1024 * 1024;
// SHARED_ACP_WORKERS_PER_CORE bounds the default cap by CPU as well as memory (#23413): a worker mostly waits on the
// model, so two per core keep a computer with plenty of memory and few cores responsive.
export const SHARED_ACP_WORKERS_PER_CORE = 2;
export const DEFAULT_COLD_START_GATE_MS = 3_000;
export const MAX_COLD_START_GATE_MS = 15_000;
export const DEFAULT_SHARED_ADMISSION_WAIT_MS = 5_000;
export const MAX_SHARED_ADMISSION_WAIT_MS = 30_000;

export interface ReadAvailableMemoryOptions {
  platform?: string;
  readFileSync?: (path: string, encoding: BufferEncoding) => string;
  totalmem?: () => number;
  freemem?: () => number;
}

export interface ResolveSharedAcpMaxOptions {
  option?: number | string;
  env?: string;
  availableBytes?: number;
  readAvailable?: () => number;
  cores?: number;
  readCores?: () => number;
}

export interface SharedAcpMaxResolution {
  limit: number;
  source: "option" | "env" | "memory" | "cpu" | "fallback";
  availableBytes: number;
  cores: number;
}

export interface ReadCpuCoresOptions {
  platform?: string;
  readFileSync?: (path: string, encoding: BufferEncoding) => string;
  availableParallelism?: () => number;
  cpus?: () => unknown[];
}

export type ColdStartBusyResult = boolean | string;

export interface WaitForColdStartOptions {
  busy: (startedAt?: number) => ColdStartBusyResult;
  signal?: AbortSignal;
  log?: (line: string) => void;
  maxMs?: number;
  pollMs?: number;
}

export type ColdStartOutcome = "skipped" | "idle" | "timeout" | "skipped_sustained";

export interface CreateColdStartGateOptions {
  cooldownMs?: number;
  maxCooldownMs?: number;
  now?: () => number;
}

export interface ColdStartGate {
  wait(options: WaitForColdStartOptions): Promise<ColdStartOutcome>;
  reset(): void;
}

export function boundedOption(value: unknown, fallback: number, max: number): number {
  if (value === undefined || value === "") return fallback;
  const n = Number(value);
  return Number.isFinite(n) && n >= 0 ? Math.min(Math.floor(n), max) : fallback;
}

function readIntFile(
  path: string,
  readFileSync: (path: string, encoding: BufferEncoding) => string,
): number {
  try {
    const text = String(readFileSync(path, "utf8")).trim();
    if (!text || text === "max") return NaN;
    const value = Number(text);
    return Number.isFinite(value) && value >= 0 ? value : NaN;
  } catch {
    return NaN;
  }
}

function parseLinuxMeminfoBytes(text: string): number {
  const field = (name: string): number => {
    const match = new RegExp(`^${name}:\\s+(\\d+)\\s+kB\\b`, "m").exec(text);
    return match ? Number(match[1]) * 1024 : NaN;
  };
  const available = field("MemAvailable");
  if (Number.isFinite(available) && available > 0) return available;
  const parts = [field("MemFree"), field("Buffers"), field("Cached")].filter(
    (v) => Number.isFinite(v) && v >= 0,
  );
  return parts.length ? parts.reduce((sum, v) => sum + v, 0) : NaN;
}

export function readAvailableMemoryBytes({
  platform = process.platform,
  readFileSync = fsReadFileSync,
  totalmem = osTotalmem,
  freemem = osFreemem,
}: ReadAvailableMemoryOptions = {}): number {
  const safeTotal = (): number => {
    try {
      const n = Number(totalmem());
      return Number.isFinite(n) && n > 0 ? n : NaN;
    } catch {
      return NaN;
    }
  };
  const safeFree = (): number => {
    try {
      const n = Number(freemem());
      return Number.isFinite(n) && n > 0 ? n : NaN;
    } catch {
      return NaN;
    }
  };
  if (platform === "linux") {
    let available = NaN;
    try {
      available = parseLinuxMeminfoBytes(String(readFileSync("/proc/meminfo", "utf8")));
    } catch {
      // Ignore unreadable /proc/meminfo; fallback below uses safeTotal/cgroup.
    }
    const total = safeTotal();
    if (!Number.isFinite(available) || available <= 0) available = total;
    const cgroupV2Max = readIntFile("/sys/fs/cgroup/memory.max", readFileSync);
    if (Number.isFinite(cgroupV2Max) && cgroupV2Max > 0) {
      const current = readIntFile("/sys/fs/cgroup/memory.current", readFileSync);
      const remaining = Number.isFinite(current) ? Math.max(0, cgroupV2Max - current) : cgroupV2Max;
      available = Number.isFinite(available) ? Math.min(available, remaining) : remaining;
    } else {
      const cgroupV1Max = readIntFile("/sys/fs/cgroup/memory/memory.limit_in_bytes", readFileSync);
      const cap = Number.isFinite(total) && total > 0 ? total * 2 : 1e15;
      if (Number.isFinite(cgroupV1Max) && cgroupV1Max > 0 && cgroupV1Max < cap) {
        const usage = readIntFile("/sys/fs/cgroup/memory/memory.usage_in_bytes", readFileSync);
        const remaining = Number.isFinite(usage) ? Math.max(0, cgroupV1Max - usage) : cgroupV1Max;
        available = Number.isFinite(available) ? Math.min(available, remaining) : remaining;
      }
    }
    return Number.isFinite(available) && available > 0 ? available : NaN;
  }
  if (platform === "win32") {
    const free = safeFree();
    return Number.isFinite(free) ? free : safeTotal();
  }
  return safeTotal();
}

export function estimateSharedAcpMax(availableBytes: number): number {
  if (!Number.isFinite(availableBytes) || availableBytes <= 0) return SHARED_ACP_FALLBACK;
  return Math.max(
    SHARED_ACP_MIN,
    Math.min(SHARED_ACP_MAX, Math.floor(availableBytes / SHARED_ACP_BYTES_PER_WORKER)),
  );
}

// readCpuCores is the CPUs this process may use: the scheduler's parallelism (CPU affinity), narrowed on Linux by a
// cgroup v2 CPU quota (cpu.max "<quota> <period>", rounded up) such as a container's --cpus. NaN when unknown.
export function readCpuCores({
  platform = process.platform,
  readFileSync = fsReadFileSync as (path: string, encoding: BufferEncoding) => string,
  availableParallelism = osAvailableParallelism,
  cpus = osCpus,
}: ReadCpuCoresOptions = {}): number {
  let cores = NaN;
  try {
    const n = Number(availableParallelism());
    if (Number.isFinite(n) && n > 0) cores = Math.floor(n);
  } catch {}
  if (!(cores > 0)) {
    try {
      const n = cpus().length;
      if (n > 0) cores = n;
    } catch {}
  }
  if (platform === "linux") {
    try {
      const [quota, period] = String(readFileSync("/sys/fs/cgroup/cpu.max", "utf8")).trim().split(/\s+/);
      const q = Number(quota), p = Number(period);
      if (quota !== "max" && Number.isFinite(q) && q > 0 && Number.isFinite(p) && p > 0) {
        const limit = Math.max(1, Math.ceil(q / p));
        cores = cores > 0 ? Math.min(cores, limit) : limit;
      }
    } catch {}
  }
  return cores > 0 ? cores : NaN;
}

// estimateSharedAcpCpuMax is the CPU side of the default cap: SHARED_ACP_WORKERS_PER_CORE per usable core, clamped to
// 1..64; NaN when the core count is unknown (the CPU side then imposes nothing).
export function estimateSharedAcpCpuMax(cores: number): number {
  if (!Number.isFinite(cores) || cores <= 0) return NaN;
  return Math.max(SHARED_ACP_MIN, Math.min(SHARED_ACP_MAX, Math.floor(cores) * SHARED_ACP_WORKERS_PER_CORE));
}

export function resolveSharedAcpMax({
  option,
  env,
  availableBytes,
  readAvailable = readAvailableMemoryBytes,
  cores,
  readCores = readCpuCores,
}: ResolveSharedAcpMaxOptions = {}): SharedAcpMaxResolution {
  const hasOption = option !== undefined && option !== "";
  const raw = hasOption ? option : env;
  if (raw !== undefined && raw !== "") {
    const n = Number(raw);
    if (Number.isFinite(n) && n >= 0) {
      return {
        limit: Math.max(SHARED_ACP_MIN, Math.min(SHARED_ACP_MAX, Math.floor(n))),
        source: hasOption ? "option" : "env",
        availableBytes: NaN,
        cores: NaN,
      };
    }
  }
  // The default is the smaller of the memory estimate (one worker per 2 GiB available, 4 when unknown) and the CPU
  // estimate (two per core); PERSONA_AGY_SHARED_MAX above always overrides both (#23413).
  const bytes = availableBytes !== undefined ? availableBytes : readAvailable();
  const known = Number.isFinite(bytes) && bytes > 0;
  const cpuCount = cores !== undefined ? cores : readCores();
  const knownCores = Number.isFinite(cpuCount) && cpuCount > 0;
  const memoryLimit = estimateSharedAcpMax(bytes);
  const cpuLimit = estimateSharedAcpCpuMax(cpuCount);
  const cpuBound = Number.isFinite(cpuLimit) && cpuLimit < memoryLimit;
  return {
    limit: cpuBound ? cpuLimit : memoryLimit,
    source: cpuBound ? "cpu" : known ? "memory" : "fallback",
    availableBytes: known ? bytes : NaN,
    cores: knownCores ? Math.floor(cpuCount) : NaN,
  };
}

function busySourceOf(value: ColdStartBusyResult): string {
  return typeof value === "string" ? value : "";
}

function abortErrorOf(signal: AbortSignal): unknown {
  if (signal.reason !== undefined) return signal.reason;
  const err = new Error("The operation was aborted");
  err.name = "AbortError";
  return err;
}

// This is a courtesy window, not an inter-process lock. Never extend the deadline
// when activity changes: a new user message must eventually start even if busy.
export async function waitForColdStart({
  busy,
  signal,
  log = () => {},
  maxMs = DEFAULT_COLD_START_GATE_MS,
  pollMs = 250,
}: WaitForColdStartOptions): Promise<ColdStartOutcome> {
  if (!(maxMs > 0)) {
    signal?.throwIfAborted?.();
    return "skipped";
  }
  const deadline = performance.now() + maxMs;
  let waiting = false;
  let lastSource = "";
  let curBusy: ColdStartBusyResult = false;
  while (!signal?.aborted && performance.now() < deadline && (curBusy = busy())) {
    lastSource = busySourceOf(curBusy) || lastSource;
    if (!waiting) {
      waiting = true;
      log(JSON.stringify({ event: "agy_cold_start_gate", outcome: "waiting", maxMs, ...(lastSource ? { source: lastSource } : {}) }));
    }
    await delay(Math.min(pollMs, Math.max(0, deadline - performance.now())), undefined, signal ? { signal } : undefined);
  }
  signal?.throwIfAborted?.();
  if (!waiting) return "idle";
  const finalBusy = performance.now() >= deadline ? busy() : false;
  const outcome: ColdStartOutcome = finalBusy ? "timeout" : "idle";
  const outSource = outcome === "timeout" ? busySourceOf(finalBusy) || lastSource : "";
  log(JSON.stringify({ event: "agy_cold_start_gate", outcome, ...(outSource ? { source: outSource } : {}) }));
  return outcome;
}

// Coalesces concurrent cold starts onto one single-flight courtesy window and backs off repeated
// full-window waits while sustained long-running work remains active until an idle check clears it.
export function createColdStartGate({
  cooldownMs = 60_000,
  maxCooldownMs,
  now = () => performance.now(),
}: CreateColdStartGateOptions = {}): ColdStartGate {
  const capCooldownMs = Math.max(cooldownMs, maxCooldownMs ?? cooldownMs * 4);
  let sustainedUntil = 0;
  let consecutiveTimeouts = 0;
  let generation = 0;
  let inFlight: {
    deadline: number;
    controller: AbortController;
    waiters: Set<symbol>;
    promise: Promise<ColdStartOutcome>;
  } | null = null;
  return {
    async wait({
      busy,
      signal,
      log = () => {},
      maxMs = DEFAULT_COLD_START_GATE_MS,
      pollMs = 250,
    }: WaitForColdStartOptions): Promise<ColdStartOutcome> {
      signal?.throwIfAborted?.();
      if (!(maxMs > 0)) return "skipped";
      const gateStartedAt = Date.now();
      const firstBusy = busy(gateStartedAt);
      if (!firstBusy) {
        if (!inFlight) {
          sustainedUntil = 0;
          consecutiveTimeouts = 0;
        }
        return "idle";
      }
      const source = busySourceOf(firstBusy);
      const startAt = now();
      if (sustainedUntil > startAt) {
        log(JSON.stringify({ event: "agy_cold_start_gate", outcome: "skipped_sustained", maxMs, ...(source ? { source } : {}) }));
        return "skipped_sustained";
      }
      let flight = inFlight;
      if (!flight) {
        const gen = generation;
        const controller = new AbortController();
        const deadline = startAt + maxMs;
        const waiters = new Set<symbol>();
        const created: NonNullable<typeof inFlight> = {
          deadline,
          controller,
          waiters,
          promise: Promise.resolve("idle"),
        };
        flight = created;
        inFlight = created;
        created.promise = (async (): Promise<ColdStartOutcome> => {
          let waiting = false;
          let lastSource = source;
          try {
            let curBusy: ColdStartBusyResult = firstBusy;
            while (!controller.signal.aborted && now() < deadline && curBusy) {
              lastSource = busySourceOf(curBusy) || lastSource;
              if (!waiting) {
                waiting = true;
                log(JSON.stringify({ event: "agy_cold_start_gate", outcome: "waiting", maxMs, ...(lastSource ? { source: lastSource } : {}) }));
              }
              await delay(Math.min(pollMs, Math.max(0, deadline - now())), undefined, { signal: controller.signal });
              curBusy = busy(gateStartedAt);
            }
            if (controller.signal.aborted) return "idle";
            const stillBusy = waiting ? curBusy : busy(gateStartedAt);
            if (!stillBusy) {
              if (gen === generation) {
                sustainedUntil = 0;
                consecutiveTimeouts = 0;
              }
              if (waiting) log(JSON.stringify({ event: "agy_cold_start_gate", outcome: "idle" }));
              return "idle";
            }
            lastSource = busySourceOf(stillBusy) || lastSource;
            if (gen === generation) {
              const backoffMs = Math.min(capCooldownMs, cooldownMs * 2 ** Math.min(consecutiveTimeouts, 6));
              consecutiveTimeouts++;
              sustainedUntil = now() + backoffMs;
            }
            if (waiting) log(JSON.stringify({ event: "agy_cold_start_gate", outcome: "timeout", ...(lastSource ? { source: lastSource } : {}) }));
            return "timeout";
          } catch (err) {
            if (controller.signal.aborted) return "idle";
            throw err;
          } finally {
            if (inFlight === created) inFlight = null;
          }
        })();
      }
      const token = Symbol();
      flight.waiters.add(token);
      const callerDeadline = startAt + maxMs;
      const ownCapMs = callerDeadline < flight.deadline ? Math.max(0, callerDeadline - now()) : -1;
      let onAbort: (() => void) | undefined;
      let capTimer: ReturnType<typeof setTimeout> | undefined;
      const detach = () => {
        clearTimeout(capTimer);
        if (onAbort && signal) signal.removeEventListener("abort", onAbort);
        flight.waiters.delete(token);
        if (flight.waiters.size === 0 && !flight.controller.signal.aborted) {
          if (inFlight === flight) inFlight = null;
          flight.controller.abort();
        }
      };
      try {
        if (signal?.aborted) {
          detach();
          signal.throwIfAborted();
        }
        const races: Promise<ColdStartOutcome>[] = [flight.promise];
        if (signal) {
          races.push(new Promise<ColdStartOutcome>((_, reject) => {
            onAbort = () => {
              detach();
              reject(abortErrorOf(signal));
            };
            signal.addEventListener("abort", onAbort, { once: true });
          }));
        }
        if (ownCapMs >= 0) {
          races.push(new Promise<ColdStartOutcome>((resolve) => {
            capTimer = setTimeout(() => resolve("timeout"), ownCapMs);
            capTimer.unref?.();
          }));
        }
        const outcome = await Promise.race(races);
        signal?.throwIfAborted?.();
        return outcome;
      } finally {
        detach();
      }
    },
    reset(): void {
      generation++;
      sustainedUntil = 0;
      consecutiveTimeouts = 0;
      const prev = inFlight;
      inFlight = null;
      prev?.controller.abort();
    },
  };
}
