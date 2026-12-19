export const DEFAULT_LIVE_THROTTLE_MS = 600;
export const DEFAULT_LIVE_HEARTBEAT_MS = 5000;

export interface LiveStepLike {
  type?: string;
  step_index?: number;
  status?: string;
  error?: unknown;
  content?: unknown;
  output_tokens?: number | string;
  usage?: {
    output_tokens?: number | string;
  };
}

/** A model request agy is retrying on its own: its error without agy's "API error (attempt N):" prefix, and the
 *  attempt now running. agy does not say how many attempts it will make, so there is no maximum. */
export interface LiveRetry {
  error: string;
  attempt: number;
}

export interface LivePayload {
  at: string;
  verb?: string;
  elapsed_s?: number;
  tokens_down?: number;
  thinking?: boolean;
  paused?: boolean;
  retry_error?: string;
  retry_attempt?: number;
}

export interface TurnLiveTrackerOptions {
  startedAtMs?: number;
  throttleMs?: number;
  heartbeatMs?: number;
  now?: () => number;
  isWatching?: () => boolean;
  onEmit?: (payload: LivePayload | null) => boolean | void;
}

export interface TurnLiveTracker {
  readonly closed: boolean;
  readonly tokensDown: number;
  readonly paused: boolean;
  readonly thinking: boolean;
  onChunk(kind: string, text: string): void;
  onToolStart(toolCallId?: string): void;
  onToolEnd(toolCallId?: string): void;
  retry(next: LiveRetry | null): boolean;
  calibrate(realTotal: number): boolean;
  syncWatch(): boolean;
  end(): void;
}

export function estimateChunkTokens(text: string): number {
  if (typeof text !== "string" || !text) return 0;
  let total = 0;
  for (let i = 0; i < text.length; i++) {
    const c = text.charCodeAt(i);
    if (c >= 0xd800 && c <= 0xdbff && i + 1 < text.length) {
      const next = text.charCodeAt(i + 1);
      if (next >= 0xdc00 && next <= 0xdfff) {
        total += 1;
        i++;
        continue;
      }
    }
    if (
      (c >= 0x3000 && c <= 0x30ff) ||
      (c >= 0x3400 && c <= 0x4dbf) ||
      (c >= 0x4e00 && c <= 0x9fff) ||
      (c >= 0xac00 && c <= 0xd7af) ||
      (c >= 0xf900 && c <= 0xfaff) ||
      (c >= 0xff00 && c <= 0xffef)
    ) {
      total += 0.85;
    } else if (c === 0x0a || c === 0x0d) {
      total += 0.5;
    } else if (c === 0x20 || c === 0x09) {
      total += 0.15;
    } else if ((c >= 0x30 && c <= 0x39) || (c >= 0x41 && c <= 0x5a) || (c >= 0x61 && c <= 0x7a)) {
      total += 0.25;
    } else if (c < 0x80) {
      total += 0.45;
    } else {
      total += 0.6;
    }
  }
  return total;
}

export function turnOutputTokensFromSteps(steps: readonly LiveStepLike[] | undefined | null, baseMax = -1): number {
  if (!Array.isArray(steps) || !steps.length) return 0;
  let total = 0;
  for (let i = 0; i < steps.length; i++) {
    const step = steps[i];
    if (!step || step.type !== "PLANNER_RESPONSE") continue;
    const idx = typeof step.step_index === "number" && Number.isInteger(step.step_index) ? step.step_index : i;
    if (idx <= baseMax) continue;
    const out = Number(step.output_tokens ?? step.usage?.output_tokens ?? 0);
    if (Number.isFinite(out) && out > 0) total += Math.floor(out);
  }
  return total;
}

// agy's transcript records each failed model request it retries as an ERROR_MESSAGE whose error reads
// "API error (attempt 1): stream reading error: unexpected EOF"; the retry follows a few seconds later.
const AGY_RETRY_RE = /^API error \(attempt (\d+)\):[ \t]*([\s\S]*)$/;

function failedStatus(status: unknown): boolean {
  if (typeof status !== "string") return false;
  const norm = status.startsWith("CORTEX_STEP_STATUS_") ? status.slice(19) : status;
  return norm === "ERROR" || norm === "CANCELLED" || norm === "CANCELED";
}

/** The retry agy is in after the turn's newest steps (those past `baseMax`), or null. An ERROR_MESSAGE with agy's
 *  retry prefix starts one; the failed model step written with it does not end it; any other step does (the retry
 *  produced something), and so does an error without the prefix (agy gave up). */
export function turnRetryFromSteps(steps: readonly LiveStepLike[] | undefined | null, baseMax = -1): LiveRetry | null {
  if (!Array.isArray(steps) || !steps.length) return null;
  let retry: LiveRetry | null = null;
  for (let i = 0; i < steps.length; i++) {
    const step = steps[i];
    if (!step) continue;
    const idx = typeof step.step_index === "number" && Number.isInteger(step.step_index) ? step.step_index : i;
    if (idx <= baseMax) continue;
    if (step.type === "ERROR_MESSAGE") {
      const text = typeof step.error === "string" && step.error ? step.error : typeof step.content === "string" ? step.content : "";
      const m = AGY_RETRY_RE.exec(text.trim());
      const failed = m ? Number(m[1]) : 0;
      retry = m && Number.isSafeInteger(failed) && failed >= 1 ? { error: (m[2] ?? "").trim(), attempt: failed + 1 } : null;
      continue;
    }
    if (step.type === "PLANNER_RESPONSE" && failedStatus(step.status)) continue;
    retry = null;
  }
  return retry;
}

export function createTurnLiveTracker({
  startedAtMs = Date.now(),
  throttleMs = DEFAULT_LIVE_THROTTLE_MS,
  heartbeatMs = DEFAULT_LIVE_HEARTBEAT_MS,
  now = Date.now,
  isWatching = () => true,
  onEmit = () => false,
}: TurnLiveTrackerOptions = {}): TurnLiveTracker {
  let estFloat = 0;
  let calibratedTotal = 0;
  let tokensDown = 0;
  let thinking = false;
  let paused = false;
  let verb = "";
  let retrying: LiveRetry | null = null;
  let hasActivity = false;
  let hasEmitted = false;
  let closed = false;
  let lastEmitMs = -Infinity;
  let lastEmitAtIso = "";
  let emitTimer: ReturnType<typeof setTimeout> | undefined;
  let heartbeatTimer: ReturnType<typeof setTimeout> | undefined;
  const activeTools = new Set<string>();

  function clearTimers(): void {
    if (emitTimer) {
      clearTimeout(emitTimer);
      emitTimer = undefined;
    }
    if (heartbeatTimer) {
      clearTimeout(heartbeatTimer);
      heartbeatTimer = undefined;
    }
  }

  function scheduleHeartbeat(): void {
    if (heartbeatTimer) {
      clearTimeout(heartbeatTimer);
      heartbeatTimer = undefined;
    }
    if (closed || !paused || !hasEmitted || !(heartbeatMs > 0) || !isWatching()) return;
    heartbeatTimer = setTimeout(() => {
      heartbeatTimer = undefined;
      if (closed || !paused || !isWatching()) return;
      emitNow({ reuseAt: false });
    }, heartbeatMs);
    heartbeatTimer.unref?.();
  }

  function buildPayload(tNow: number, reuseAt: boolean): LivePayload {
    const elapsedS = Math.max(0, Math.floor((tNow - startedAtMs) / 1000));
    const at = reuseAt && lastEmitAtIso ? lastEmitAtIso : new Date(tNow).toISOString();
    const payload: LivePayload = { at };
    if (verb) payload.verb = verb;
    if (elapsedS > 0) payload.elapsed_s = elapsedS;
    if (tokensDown > 0) payload.tokens_down = tokensDown;
    if (retrying) {
      // A retry keeps the counters; it is not thinking while it waits for the model again (docs/protocol "Live status").
      payload.retry_error = retrying.error;
      payload.retry_attempt = retrying.attempt;
    } else if (thinking) payload.thinking = true;
    if (paused) payload.paused = true;
    return payload;
  }

  function emitNow({ reuseAt = false }: { reuseAt?: boolean } = {}): boolean {
    if (closed || !hasActivity) return false;
    if (emitTimer) {
      clearTimeout(emitTimer);
      emitTimer = undefined;
    }
    if (!isWatching()) {
      if (heartbeatTimer) {
        clearTimeout(heartbeatTimer);
        heartbeatTimer = undefined;
      }
      return false;
    }
    const tNow = now();
    const payload = buildPayload(tNow, reuseAt);
    const sent = onEmit(payload) !== false;
    if (sent) {
      hasEmitted = true;
      lastEmitMs = tNow;
      lastEmitAtIso = payload.at;
    }
    if (paused) scheduleHeartbeat();
    else if (heartbeatTimer) {
      clearTimeout(heartbeatTimer);
      heartbeatTimer = undefined;
    }
    return sent;
  }

  function scheduleEmit(): void {
    if (closed || !hasActivity || !isWatching()) return;
    const wait = Math.max(0, lastEmitMs + throttleMs - now());
    if (wait === 0) {
      emitNow();
      return;
    }
    if (emitTimer) return;
    emitTimer = setTimeout(() => {
      emitTimer = undefined;
      emitNow();
    }, wait);
    emitTimer.unref?.();
  }

  return {
    get closed(): boolean {
      return closed;
    },
    get tokensDown(): number {
      return tokensDown;
    },
    get paused(): boolean {
      return paused;
    },
    get thinking(): boolean {
      return thinking;
    },
    onChunk(kind: string, text: string): void {
      if (closed || typeof text !== "string" || !text) return;
      hasActivity = true;
      const wasPaused = paused;
      const nextThinking = kind === "thought";
      const phaseChanged = wasPaused || thinking !== nextThinking || !hasEmitted || retrying !== null;
      retrying = null;
      activeTools.clear();
      paused = false;
      thinking = nextThinking;
      verb = nextThinking ? "Thinking" : "Generating";
      estFloat += estimateChunkTokens(text);
      const nextTokens = Math.max(tokensDown, calibratedTotal, Math.floor(estFloat));
      const becamePositive = tokensDown === 0 && nextTokens > 0;
      tokensDown = nextTokens;
      if (phaseChanged || becamePositive) emitNow();
      else scheduleEmit();
    },
    onToolStart(toolCallId?: string): void {
      if (closed) return;
      hasActivity = true;
      activeTools.add(toolCallId || "__tool__");
      const changed = !paused || thinking || verb !== "Working" || retrying !== null;
      retrying = null;
      paused = true;
      thinking = false;
      verb = "Working";
      if (changed) emitNow();
    },
    onToolEnd(toolCallId?: string): void {
      if (closed) return;
      if (toolCallId) activeTools.delete(toolCallId);
      else activeTools.clear();
    },
    retry(next: LiveRetry | null): boolean {
      if (closed) return false;
      const error = next && typeof next.error === "string" ? next.error.trim() : "";
      const attempt = next && Number.isSafeInteger(next.attempt) && next.attempt > 0 ? next.attempt : 0;
      const value = attempt > 0 ? { error: error || "API Error", attempt } : null;
      if (value?.error === retrying?.error && value?.attempt === retrying?.attempt) return false;
      retrying = value;
      if (value) hasActivity = true;
      return emitNow();
    },
    calibrate(realTotal: number): boolean {
      if (closed || !Number.isFinite(realTotal) || realTotal <= 0) return false;
      const total = Math.floor(realTotal);
      if (total <= calibratedTotal) return false;
      calibratedTotal = total;
      if (total > estFloat) estFloat = total;
      if (total <= tokensDown) return false;
      hasActivity = true;
      tokensDown = total;
      if (!verb) verb = paused ? "Working" : thinking ? "Thinking" : "Generating";
      // Reuse lastEmitAtIso so token-rate.ts applies the correction with gap <= 0 (zero TPS spike).
      emitNow({ reuseAt: Boolean(lastEmitAtIso) });
      return true;
    },
    syncWatch(): boolean {
      if (closed || !hasActivity) return false;
      return emitNow();
    },
    end(): void {
      if (closed) return;
      closed = true;
      clearTimers();
      if (hasEmitted) {
        hasEmitted = false;
        onEmit(null);
      }
    },
  };
}
