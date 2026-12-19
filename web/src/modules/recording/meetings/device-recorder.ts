// On-device meeting transcription controller for macOS desktop (device mode):
// creates the meeting via PUT /api/v1/recordings/{id} with transcription="device" and room={attendance:"notes"},
// streams finalized sentences from window.personaDesktop to POST /api/v1/recordings/{id}/live (matching iOS MeetingLive),
// and completes the recording with full segments + ended_at so the hub's existing minutes pipeline runs without audio upload.
import type { DesktopBridge, DesktopMeetingTranscriptionErrorCode, DesktopMeetingTranscriptionEvent } from "../../../lib/desktop-types";
import { api } from "../../../lib/api";
import type { Caption, Recording } from "./recorder";

export type MeetingTranscriptionMode = "hub" | "device";

export interface LiveSegment {
  start: number;
  end: number;
  text: string;
}

export interface DeviceLiveResponse {
  next: number;
  attendance?: string;
  fed?: number;
  problem?: string;
}

export interface DeviceRecorderDeps {
  bridge: () => DesktopBridge | undefined;
  /** `stop`: the hub ended this meeting (#22551): it ends here too. */
  upload: (id: string, body: Record<string, unknown>, opts?: { keepalive?: boolean }) => Promise<{ transcription?: string; transcription_problem?: string; stop?: boolean }>;
  postLive: (id: string, body: { from: number; segments: LiveSegment[] }) => Promise<DeviceLiveResponse>;
  now: () => number;
  uuid: () => string;
  language: () => string;
  setTimer: (f: () => void, ms: number) => unknown;
  clearTimer: (t: unknown) => void;
}

export interface DeviceRecorderCallbacks {
  setInitial: (rec: Recording) => void;
  patch: (p: Partial<Recording>) => void;
  meter: (rms: number) => void;
  state: () => Recording | null;
  guard: (on: boolean) => void;
  /** The hub says the owner ended this meeting elsewhere (an upload's `stop`, #22551). */
  endedElsewhere?: () => void;
}

/** Max sentences per POST /api/v1/recordings/{id}/live request (matches writers.MaxLiveRequest and iOS MeetingLive.batch). */
export const MAX_LIVE_BATCH = 200;
const UPLOAD_MS = 30_000;
const CLOCK_MS = 1_000;
const STOP_WAIT_MS = 3_500;
const LIVE_FLUSH_TIMEOUT_MS = 4_000;
/** First run may download on-device speech assets; if `ready` never arrives, fail with a readable error. */
const READY_TIMEOUT_MS = 120_000;
const RETRY_BASE_MS = 2_000;
const RETRY_MAX_MS = 60_000;
const MAX_LIVE_GAP_RECOVERIES = 2;
const MAX_ATTEND_RECOVERIES = 1;

export function desktopMeetingTranscriptionSupported(
  bridge: DesktopBridge | undefined = typeof window === "undefined" ? undefined : window.personaDesktop,
): boolean {
  return Boolean(
    bridge &&
      typeof bridge.meetingTranscribeSupported === "function" &&
      typeof bridge.startMeetingTranscription === "function" &&
      typeof bridge.onMeetingTranscriptionEvent === "function" &&
      bridge.meetingTranscribeSupported() === true,
  );
}

export function normalizeMeetingLanguage(lang?: string): string {
  const raw = (lang ?? "").trim();
  if (!raw) return "zh-CN";
  const lower = raw.toLowerCase();
  if (lower === "zh" || lower.startsWith("zh-hans") || lower === "zh_cn") return "zh-CN";
  if (lower.startsWith("zh-hant") || lower === "zh_tw") return "zh-TW";
  return raw;
}

function mapHelperError(code: DesktopMeetingTranscriptionErrorCode | string | undefined): string {
  switch (code) {
    case "not-allowed":
      return "not_allowed";
    case "speech-denied":
      return "speech_denied";
    case "audio-capture":
      return "audio_capture";
    case "model-unavailable":
      return "model_unavailable";
    case "unavailable":
      return "unavailable";
    default:
      return "failed";
  }
}

export function deviceUploadBody(params: {
  revision: number;
  startedAt: string;
  duration: number;
  language: string;
  title: string;
  segments: LiveSegment[];
  bookmarks: number[];
  complete: boolean;
  now: number;
}): Record<string, unknown> {
  return {
    revision: params.revision,
    started_at: params.startedAt,
    duration: params.duration,
    language: params.language,
    device: "computer",
    title: params.title,
    kind: "meeting",
    transcription: "device",
    room: { attendance: "notes" },
    segments: params.segments.map((s) => ({ start: s.start, end: s.end, text: s.text })),
    bookmarks: params.bookmarks.map((at) => ({ at, label: "" })),
    complete: params.complete,
    ...(params.complete ? { ended_at: new Date(params.now).toISOString() } : {}),
  };
}

function defaultDeps(): DeviceRecorderDeps {
  return {
    bridge: () => (typeof window === "undefined" ? undefined : window.personaDesktop),
    upload: (id, body, opts) => api(`/recordings/${id}`, { method: "PUT", json: body, keepalive: opts?.keepalive }),
    postLive: (id, body) => api(`/recordings/${id}/live`, { method: "POST", json: body }),
    now: () => Date.now(),
    uuid: () => crypto.randomUUID(),
    language: () => normalizeMeetingLanguage(typeof navigator !== "undefined" ? navigator.language : "zh-CN"),
    setTimer: (f, ms) => setTimeout(f, ms),
    clearTimer: (t) => clearTimeout(t as ReturnType<typeof setTimeout>),
  };
}

function errorInfo(err: unknown): { status?: number; code?: string; next?: number } {
  if (!err || typeof err !== "object") return {};
  const e = err as { status?: unknown; code?: unknown; body?: unknown };
  const body = e.body && typeof e.body === "object" ? (e.body as Record<string, unknown>) : undefined;
  const status = typeof e.status === "number" ? e.status : undefined;
  const code = typeof e.code === "string" ? e.code : typeof body?.code === "string" ? body.code : undefined;
  const next = typeof body?.next === "number" && Number.isInteger(body.next) && body.next >= 0 ? body.next : undefined;
  return { status, code, next };
}

export class DeviceMeetingController {
  private readonly deps: DeviceRecorderDeps;
  private id = "";
  private title = "";
  private startedAt = "";
  private language = "zh-CN";
  private revision = 0;
  private seconds = 0;
  private bookmarks: number[] = [];
  private segments: LiveSegment[] = [];
  private unsubscribe: (() => void) | undefined;
  private clockTimer: unknown = null;
  private uploadTimer: unknown = null;
  private liveRetryTimer: unknown = null;
  private readyTimer: unknown = null;
  private stopWaitTimer: unknown = null;
  private flushTimer: unknown = null;
  private ending = false;
  private disposed = false;

  // POST /api/v1/recordings/{id}/live state (aligned with iOS MeetingLive.swift)
  private liveNext: number | null = 0;
  private liveSending = false;
  private liveAgain = false;
  private liveStopped = false;
  private liveFailures = 0;
  private liveInFlight: Promise<void> | null = null;
  private helperEndResolve: (() => void) | null = null;

  constructor(
    private readonly cb: DeviceRecorderCallbacks,
    deps?: Partial<DeviceRecorderDeps>,
  ) {
    this.deps = { ...defaultDeps(), ...deps };
  }

  async start(title: string): Promise<void> {
    const bridge = this.deps.bridge();
    this.id = this.deps.uuid();
    this.title = title;
    this.startedAt = new Date(this.deps.now()).toISOString();
    this.language = normalizeMeetingLanguage(this.deps.language());
    this.revision = 0;
    this.seconds = 0;
    this.bookmarks = [];
    this.segments = [];
    this.liveNext = 0;
    this.liveSending = false;
    this.liveAgain = false;
    this.liveStopped = false;
    this.liveFailures = 0;
    this.ending = false;
    this.disposed = false;

    this.cb.setInitial({
      phase: "starting",
      id: this.id,
      title,
      source: "mic",
      transcription: "device",
      shared: false,
      screen: false,
      startedAt: this.deps.now(),
      seconds: 0,
      lines: [],
      interim: null,
      link: "connecting",
      problem: null,
      error: null,
      bookmarks: [],
    });

    if (!desktopMeetingTranscriptionSupported(bridge)) {
      this.cb.patch({ phase: "failed", error: "unavailable", link: "down" });
      return;
    }

    try {
      await this.uploadState(false);
    } catch (e) {
      if (this.disposed || this.ending) return;
      const code = errorInfo(e).code;
      this.cb.patch({ phase: "failed", error: code && /^[a-z_]+$/.test(code) ? code : "upload", link: "down" });
      return;
    }

    if (this.disposed || this.ending) return;
    this.unsubscribe = bridge!.onMeetingTranscriptionEvent!((event) => this.onHelperEvent(event));

    try {
      const res = await bridge!.startMeetingTranscription!({ lang: this.language });
      if (this.disposed || this.ending) {
        this.detachBridge();
        if (res.ok && !this.disposed) bridge!.cancelMeetingTranscription?.();
        return;
      }
      if (!res.ok) {
        this.detachBridge();
        this.cb.patch({ phase: "failed", error: mapHelperError(res.error ?? "unavailable"), link: "down" });
        return;
      }
    } catch {
      this.detachBridge();
      if (this.disposed || this.ending) return;
      this.cb.patch({ phase: "failed", error: "failed", link: "down" });
      return;
    }
    if (this.cb.state()?.phase === "starting") {
      this.readyTimer = this.deps.setTimer(() => this.onReadyTimeout(), READY_TIMEOUT_MS);
    }
  }

  pause(on: boolean): void {
    const rec = this.cb.state();
    if (!rec || (rec.phase !== "recording" && rec.phase !== "paused")) return;
    this.deps.bridge()?.pauseMeetingTranscription?.(on);
    if (on) this.cb.meter(0);
    this.cb.patch({ phase: on ? "paused" : "recording" });
  }

  bookmark(): void {
    const rec = this.cb.state();
    if (!rec || (rec.phase !== "recording" && rec.phase !== "paused")) return;
    this.bookmarks = [...this.bookmarks, this.seconds];
    this.cb.patch({ bookmarks: this.bookmarks });
  }

  async stop(): Promise<void> {
    const rec = this.cb.state();
    if (!rec || (rec.phase !== "recording" && rec.phase !== "paused" && rec.phase !== "starting")) return;
    this.ending = true;
    this.cb.guard(false);
    this.stopTimers();
    this.cb.meter(0);
    this.cb.patch({ phase: "ending" });

    // Wait for the native helper to flush final sentences and emit `ended` (bounded by STOP_WAIT_MS).
    const bridge = this.deps.bridge();
    if (bridge?.stopMeetingTranscription && this.unsubscribe) {
      await new Promise<void>((resolve) => {
        let settled = false;
        const done = () => {
          if (settled) return;
          settled = true;
          this.helperEndResolve = null;
          this.deps.clearTimer(this.stopWaitTimer);
          this.stopWaitTimer = null;
          resolve();
        };
        this.helperEndResolve = done;
        this.stopWaitTimer = this.deps.setTimer(() => {
          this.stopWaitTimer = null;
          if (!this.disposed) bridge.cancelMeetingTranscription?.();
          done();
        }, STOP_WAIT_MS);
        bridge.stopMeetingTranscription?.();
      });
    } else {
      bridge?.cancelMeetingTranscription?.();
    }
    this.detachBridge();
    if (this.disposed) return;

    // Flush remaining finalized lines to POST /live (best effort, bounded).
    if (!this.liveStopped && this.segments.length > (this.liveNext ?? 0)) {
      await Promise.race([
        this.kickLive(),
        new Promise<void>((resolve) => {
          this.flushTimer = this.deps.setTimer(() => {
            this.flushTimer = null;
            resolve();
          }, LIVE_FLUSH_TIMEOUT_MS);
        }),
      ]);
      if (this.flushTimer !== null) {
        this.deps.clearTimer(this.flushTimer);
        this.flushTimer = null;
      }
    }
    if (this.disposed) return;
    this.liveStopped = true;
    this.deps.clearTimer(this.liveRetryTimer);
    this.liveRetryTimer = null;

    // Final complete upload carries all finalized segments + ended_at to trigger hub minutes pipeline.
    try {
      await this.uploadState(true);
    } catch {
      // Leave ended state visible; any already-synced lines remain on the hub.
    }
    if (this.disposed) return;
    this.cb.patch({ phase: "ended", interim: null });
  }

  leave(): void {
    const rec = this.cb.state();
    if (!rec || (rec.phase !== "recording" && rec.phase !== "paused" && rec.phase !== "starting")) return;
    this.ending = true;
    this.liveStopped = true;
    this.cb.guard(false);
    this.stopTimers();
    this.deps.bridge()?.cancelMeetingTranscription?.();
    this.detachBridge();
    // pagehide keepalive bodies are capped (~64 KiB in Chromium), and a device-mode PUT does not persist the
    // segment arrays (the /live lines are the source of truth for minutes): send only the lightweight complete marker.
    void this.uploadState(true, { keepalive: true, lightweight: true }).catch(() => {});
  }

  /** User cancels while the helper is still starting (first-run asset download / engine setup); no meeting exists yet. */
  cancel(): void {
    const rec = this.cb.state();
    if (!rec || rec.phase !== "starting") return;
    this.ending = true;
    this.liveStopped = true;
    this.stopTimers();
    this.cb.meter(0);
    this.deps.bridge()?.cancelMeetingTranscription?.();
    this.detachBridge();
    this.cb.guard(false);
    // Back to the Quick Start without an error banner: the user cancelled the start.
    this.cb.patch({ phase: "failed", error: null, link: "down" });
  }

  dispose(): void {
    this.disposed = true;
    this.liveStopped = true;
    this.stopTimers();
    this.deps.clearTimer(this.liveRetryTimer);
    this.liveRetryTimer = null;
    this.helperEndResolve?.();
    this.helperEndResolve = null;
    this.detachBridge();
  }

  private onHelperEvent(event: DesktopMeetingTranscriptionEvent): void {
    if (this.disposed) return;
    const rec = this.cb.state();
    if (!rec) return;

    switch (event.type) {
      case "ready": {
        this.clearReadyTimer();
        if (rec.phase === "starting" && !this.ending) {
          this.cb.guard(true);
          this.cb.patch({ phase: "recording", link: "live" });
          this.scheduleClock();
          this.scheduleUpload();
        }
        return;
      }
      case "level": {
        if (rec.phase === "recording" && !this.ending) {
          this.cb.meter(event.rms);
        }
        return;
      }
      case "interim": {
        const text = event.text.trim();
        if (!text || rec.phase === "paused") return;
        const start = Math.max(0, Number.isFinite(event.start) ? event.start : this.seconds);
        this.cb.patch({ interim: { start, text } });
        return;
      }
      case "line": {
        const text = event.text.trim();
        if (!text) return;
        const start = Math.max(0, Number.isFinite(event.start) ? event.start : this.seconds);
        const end = Math.max(start, Number.isFinite(event.end) ? event.end : start);
        const seg: LiveSegment = { start, end, text };
        const n = this.segments.length;
        this.segments = [...this.segments, seg];
        if (end > this.seconds) this.seconds = end;
        const caption: Caption = { start, text, n };
        const lines = [...rec.lines, caption].slice(-200);
        this.cb.patch({ lines, interim: null, seconds: this.seconds });
        void this.kickLive();
        return;
      }
      case "error": {
        const mapped = mapHelperError(event.code);
        this.helperEndResolve?.();
        if (rec.phase === "starting" && !this.ending) {
          this.clearReadyTimer();
          this.detachBridge();
          this.cb.guard(false);
          this.cb.patch({ phase: "failed", error: mapped, link: "down" });
        } else if (!this.ending) {
          this.cb.meter(0);
          this.cb.patch({ error: mapped });
        }
        return;
      }
      case "ended": {
        this.helperEndResolve?.();
        if (!this.ending && rec.phase === "starting") {
          this.clearReadyTimer();
          this.detachBridge();
          this.cb.guard(false);
          this.cb.patch({ phase: "failed", error: "failed", link: "down" });
        }
        return;
      }
    }
  }

  private scheduleClock(): void {
    this.clockTimer = this.deps.setTimer(() => {
      if (this.ending || this.disposed) return;
      const rec = this.cb.state();
      if (rec?.phase === "recording") {
        this.seconds += CLOCK_MS / 1000;
        this.cb.patch({ seconds: this.seconds });
      }
      this.scheduleClock();
    }, CLOCK_MS);
  }

  private scheduleUpload(): void {
    this.uploadTimer = this.deps.setTimer(() => {
      if (this.ending || this.disposed) return;
      void this.uploadState(false).then((r) => r?.stop && this.cb.endedElsewhere?.(), () => {});
      this.scheduleUpload();
    }, UPLOAD_MS);
  }

  private stopTimers(): void {
    this.deps.clearTimer(this.clockTimer);
    this.clockTimer = null;
    this.deps.clearTimer(this.uploadTimer);
    this.uploadTimer = null;
    this.deps.clearTimer(this.stopWaitTimer);
    this.stopWaitTimer = null;
    this.deps.clearTimer(this.flushTimer);
    this.flushTimer = null;
    this.clearReadyTimer();
  }

  private clearReadyTimer(): void {
    this.deps.clearTimer(this.readyTimer);
    this.readyTimer = null;
  }

  private onReadyTimeout(): void {
    this.readyTimer = null;
    if (this.disposed || this.ending) return;
    const rec = this.cb.state();
    if (!rec || rec.phase !== "starting") return;
    this.ending = true;
    this.detachBridge();
    this.deps.bridge()?.cancelMeetingTranscription?.();
    this.cb.guard(false);
    this.cb.patch({ phase: "failed", error: "model_unavailable", link: "down" });
  }

  private detachBridge(): void {
    const unsub = this.unsubscribe;
    this.unsubscribe = undefined;
    unsub?.();
  }

  private uploadState(complete: boolean, opts?: { keepalive?: boolean; lightweight?: boolean }) {
    const now = this.deps.now();
    this.revision = Math.max(this.revision + 1, now);
    const lastEnd = this.segments.length ? this.segments[this.segments.length - 1].end : 0;
    const duration = Math.max(this.seconds, lastEnd);
    // Lightweight complete (pagehide keepalive): no segment/bookmark arrays — device lines live in /live.
    const segments = opts?.lightweight ? [] : this.segments;
    const bookmarks = opts?.lightweight ? [] : this.bookmarks;
    const body = deviceUploadBody({
      revision: this.revision,
      startedAt: this.startedAt,
      duration,
      language: this.language,
      title: this.title,
      segments,
      bookmarks,
      complete,
      now,
    });
    return this.deps.upload(this.id, body, { keepalive: opts?.keepalive });
  }

  private kickLive(): Promise<void> {
    if (this.liveStopped || this.disposed) return Promise.resolve();
    if (this.liveSending) {
      this.liveAgain = true;
      return this.liveInFlight ?? Promise.resolve();
    }
    this.liveSending = true;
    const run = (async () => {
      try {
        do {
          this.liveAgain = false;
          await this.sendLiveAll();
        } while (this.liveAgain && !this.liveStopped && !this.disposed);
      } finally {
        this.liveSending = false;
        this.liveInFlight = null;
      }
    })();
    this.liveInFlight = run;
    return run;
  }

  private async sendLiveAll(): Promise<void> {
    let gapRecoveries = 0;
    let attendRecoveries = 0;
    while (!this.liveStopped && !this.disposed) {
      const total = this.segments.length;
      if (this.liveNext !== null && this.liveNext >= total) return;

      // When liveNext is unknown (after a 409 live_gap without `next`), probe with {from:0, segments:[]}.
      const from = this.liveNext === null ? 0 : Math.min(this.liveNext, total);
      const batch = this.liveNext === null ? [] : this.segments.slice(from, Math.min(total, from + MAX_LIVE_BATCH));

      try {
        const res = await this.deps.postLive(this.id, { from, segments: batch });
        this.liveFailures = 0;
        gapRecoveries = 0;
        attendRecoveries = 0;
        if (this.disposed) return;
        if (!this.ending) this.cb.patch({ link: "live" });
        const next = typeof res.next === "number" && Number.isInteger(res.next) && res.next >= 0 ? res.next : from + batch.length;
        this.liveNext = next;
        if (res.problem === "live_full") {
          this.liveStopped = true;
          this.cb.patch({ problem: "live_full" });
          return;
        }
        // If probing (empty batch), loop once more to send from returned `next`.
        if (batch.length === 0) {
          if (next >= total) return;
          continue;
        }
        if (next >= total || next <= from) return;
      } catch (err) {
        if (this.disposed) return;
        const info = errorInfo(err);
        if (info.status === 409 && info.code === "live_gap") {
          this.liveNext = info.next ?? null;
          if (++gapRecoveries > MAX_LIVE_GAP_RECOVERIES) {
            if (!this.ending) this.cb.patch({ link: "down" });
            this.scheduleLiveRetry();
            return;
          }
          continue;
        }
        if (info.status === 409 && info.code === "hub_transcribes") {
          this.liveStopped = true;
          return;
        }
        if ((info.status === 404 && info.code === "recording_not_found") || (info.status === 409 && info.code === "not_attending")) {
          if (++attendRecoveries > MAX_ATTEND_RECOVERIES) {
            if (!this.ending) this.cb.patch({ link: "down" });
            this.scheduleLiveRetry();
            return;
          }
          try {
            const up = await this.uploadState(false);
            if (this.disposed || this.liveStopped) return;
            if (up?.stop) {
              this.liveStopped = true;
              this.cb.endedElsewhere?.();
              return;
            }
            continue;
          } catch {
            if (!this.ending && !this.disposed) this.cb.patch({ link: "down" });
            this.scheduleLiveRetry();
            return;
          }
        }
        if (info.status === 413 && info.code === "live_full") {
          this.liveStopped = true;
          this.cb.patch({ problem: "live_full" });
          return;
        }
        if (info.status === 410 || info.status === 404) {
          this.liveStopped = true;
          return;
        }
        if (info.status === undefined || info.status === 408 || info.status === 429 || info.status >= 500) {
          if (!this.ending) this.cb.patch({ link: "down" });
          this.scheduleLiveRetry();
          return;
        }
        // Other client/read-only refusals wait for the next finalized sentence to retry.
        if (info.code) this.cb.patch({ problem: info.code });
        return;
      }
    }
  }

  private scheduleLiveRetry(): void {
    if (this.liveStopped || this.disposed || this.ending || this.liveRetryTimer) return;
    this.liveFailures += 1;
    const delay = Math.min(RETRY_MAX_MS, RETRY_BASE_MS * Math.pow(2, Math.min(this.liveFailures, 6) - 1));
    this.liveRetryTimer = this.deps.setTimer(() => {
      this.liveRetryTimer = null;
      void this.kickLive();
    }, delay);
  }
}
