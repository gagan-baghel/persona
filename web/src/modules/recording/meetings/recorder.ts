// A meeting recorded in this browser (docs/web/web.md "Meetings"; the wire is the phone's in hub mode,
// docs/assistant/meeting-minutes.md "Phase 5: hub transcription"). One at a time, the page's: it goes on while the page
// moves around (the shell's live panel shows it), and closing the tab asks first and then ends it.
//
// The recording is created with a full-state upload (`PUT /api/v1/recordings/{id}`, `device: computer`, `kind: meeting`,
// `transcription: hub`), uploaded again every 30 seconds and once complete at the end. Its sound goes to the hub over
// `…/audio` (start → ready → 100 ms PCM16 frames from `ready.from` → end); the hub's captions (`interim`) and sentences
// (`line`) come back. The last 60 seconds stay in memory and are sent again after a reconnect (1, 4, 10, 30 s). A web
// recording has no text of its own: the hub's transcription is all it has, so a hub that would not take it in hub mode
// fails the start.
//
// Every second is also kept on this computer until the hub has it (kept-sound.ts): dropped as the hub's `ack` passes it
// with no hole before; a hole (the hub's `ready.gaps`, or what a reconnect after a long outage skips) goes up over
// `PUT …/audio`; at the end what is kept goes up before the complete upload. A meeting this browser did not finish (a
// tab closed, a crash, the hub out of reach at the end) is finished the next time this code loads (`finishKeptMeetings`).
//
// Any of the owner's devices or tabs can end it through the hub (#22551, POST …/stop; #22594): the socket's `stop`, its
// fatal `recording_stopped` (the hub ended it) and an upload's `"stop": true` end it here as the page's End does, and the
// ended card says it was ended elsewhere. While it records, a new web build does not reload the page by itself
// (lib/new-version.ts holdReload): the reload would cut the meeting short.
//
// The hub reminds while it records (#22603): the socket's `reminder` (nobody has spoken for a while, or it has run
// long) shows on the page and the shell's panel with End and Keep Recording; Keep Recording tells the hub (POST
// …/keep), which silences that reminder for an hour.
import { t } from "../../../i18n";
import { api } from "../../../lib/api";
import { BASE } from "../../../lib/base";
import { openSignedSocket } from "../../../lib/url-sign";
import { setDesktopRecording } from "../../../lib/desktop-live";
import { holdReload } from "../../../lib/new-version";
import { browserKeptSound, finalRefusal, finishKept, RATE, sendKept, uploadBody, type FinishOutcome, type KeptMeeting, type KeptSound } from "./kept-sound";
import { MEETINGS_CHANNEL, meetingLockName } from "./meeting-parts";
import { openMeetingAudio, type MeetingAudio, type MeetingSource } from "./recorder-audio";
import {
  DeviceMeetingController,
  type DeviceLiveResponse, type LiveSegment, type MeetingTranscriptionMode,
} from "./device-recorder";

export type { MeetingSource } from "./recorder-audio";
export { desktopMeetingTranscriptionSupported, type MeetingTranscriptionMode } from "./device-recorder";

export type RecorderPhase = "starting" | "recording" | "paused" | "ending" | "ended" | "failed";

export interface Caption {
  start: number;
  text: string;
  /** The hub's position in the live log (`line`); none for a caption kept from `interim`. */
  n?: number;
}

export interface Recording {
  phase: RecorderPhase;
  id: string;
  title: string;
  source: MeetingSource;
  /** Which side transcribes this meeting ("hub" by default, "device" for macOS on-device transcription). */
  transcription?: MeetingTranscriptionMode;
  /** The shared tab's or screen's sound is recorded too. */
  shared: boolean;
  /** A tab or the screen is shared: its picture can be taken as a meeting photo. */
  screen: boolean;
  /** When it started (ms), for the clock. */
  startedAt: number;
  /** Seconds recorded (paused time left out): the recording's own clock. */
  seconds: number;
  /** What was said: the hub's sentences, else its captions as they settled. */
  lines: Caption[];
  /** The caption being said now. */
  interim: Caption | null;
  /** The audio socket: connecting, live, or down (the sound is kept meanwhile). */
  link: "connecting" | "live" | "down";
  /** The hub's standing transcription problem (`upstream_busy`…), none while it transcribes. */
  problem: string | null;
  /** Why it failed or why transcription stopped for this meeting (a fatal `error` code, or the start's refusal). */
  error: string | null;
  bookmarks: number[];
  /** Ended from another device or tab through the hub (#22551), not by this page's End. */
  endedElsewhere?: boolean;
  /** The hub's reminder standing now (#22603): nobody has spoken for `minutes` (quiet), or it has recorded `minutes`
   *  (long). */
  reminder?: MeetingReminder | null;
}

/** A reminder of the hub's while the meeting records (#22603). */
export interface MeetingReminder {
  reason: "quiet" | "long";
  minutes: number;
}

interface Socket {
  binaryType: string;
  readyState: number;
  /** Bytes sent but not yet out (absent: none). */
  bufferedAmount?: number;
  onopen: ((e: unknown) => void) | null;
  onmessage: ((e: { data: unknown }) => void) | null;
  onclose: ((e: unknown) => void) | null;
  send(data: string | ArrayBuffer): void;
  close(): void;
}

export interface RecorderDeps {
  openAudio: (source: MeetingSource) => Promise<MeetingAudio>;
  socketURL: (id: string) => string;
  openSocket: (url: string) => Socket;
  /** `stop`: the hub ended this meeting (#22551): it ends here too. */
  upload: (id: string, body: Record<string, unknown>, opts?: { keepalive?: boolean }) => Promise<{ transcription?: string; transcription_problem?: string; stop?: boolean }>;
  /** `POST /api/v1/recordings/{id}/keep`: Keep Recording after a reminder (#22603). */
  keep: (id: string, reason: string) => Promise<unknown>;
  /** `POST /api/v1/recordings/{id}/live`: device-mode finalized sentences. */
  postLive: (id: string, body: { from: number; segments: LiveSegment[] }) => Promise<DeviceLiveResponse>;
  now: () => number;
  uuid: () => string;
  setTimer: (f: () => void, ms: number) => unknown;
  clearTimer: (t: unknown) => void;
  /** Where the sound is kept until the hub has it. */
  kept: KeptSound;
  /** `PUT …/audio?at=`: sound for a gap → the gaps the hub still has. */
  uploadAudio: (id: string, at: number, pcm: Int16Array) => Promise<{ gaps?: [number, number][] }>;
  /** The browser's locks: the tab recording a meeting holds its name, so another tab never finishes it. */
  locks: Pick<LockManager, "request"> | null;
}

/** 100 ms frames, as the phone sends. */
const FRAME = RATE / 10;
/** What stays in memory for a reconnect: the last 60 seconds. */
const KEEP = 600;
const UPLOAD_MS = 30_000;
const RETRY_MS = [1_000, 4_000, 10_000, 30_000];
/** Frames to a kept chunk: one second. */
const CHUNK = 10;
/** Without the browser's locks, a meeting not ended and kept this recently may still be recording in another tab. */
const RECENT_MS = 10 * 60_000;

const browserDeps: RecorderDeps = {
  openAudio: openMeetingAudio,
  socketURL: (id) => socketURL(id),
  openSocket: (url) => openSignedSocket(url) as unknown as Socket,
  upload: (id, body, opts) => api(`/recordings/${id}`, { method: "PUT", json: body, keepalive: opts?.keepalive }),
  postLive: (id, body) => api(`/recordings/${id}/live`, { method: "POST", json: body }),
  keep: (id, reason) => api(`/recordings/${id}/keep`, { method: "POST", json: { reason } }),
  now: () => Date.now(),
  uuid: () => crypto.randomUUID(),
  setTimer: (f, ms) => setTimeout(f, ms),
  clearTimer: (t) => clearTimeout(t as ReturnType<typeof setTimeout>),
  kept: browserKeptSound(),
  uploadAudio: (id, at, pcm) =>
    api(`/recordings/${id}/audio`, { method: "PUT", query: { at: at.toFixed(3) }, body: pcm.buffer as ArrayBuffer, headers: { "Content-Type": "application/octet-stream" } }),
  locks: typeof navigator !== "undefined" && navigator.locks ? navigator.locks : null,
};


function socketURL(id: string): string {
  return `${location.protocol === "https:" ? "wss:" : "ws:"}//${location.host}${BASE}/api/v1/recordings/${id}/audio`;
}

let current: Recording | null = null;
/** The sound's level now (0–1), outside the recording's state: the meeting's wave reads it every frame, no render. */
export const meterLevel = { current: 0 };
let deps: RecorderDeps = browserDeps;
const listeners = new Set<() => void>();
const set = (patch: Partial<Recording>) => {
  if (!current) return;
  current = { ...current, ...patch };
  listeners.forEach((l) => l());
};

/** The recording, live or just over (null: none here). */
export function recording(): Recording | null {
  return current;
}

export function subscribeRecording(l: () => void): () => void {
  listeners.add(l);
  return () => void listeners.delete(l);
}

// A new web build waits while a meeting records here (lib/new-version.ts): reloading would end it. Held from the start to
// the end, the update toast says why.
let releaseReload: (() => void) | null = null;
listeners.add(() => {
  const r = current;
  const live = Boolean(r && (r.phase === "starting" || r.phase === "recording" || r.phase === "paused" || r.phase === "ending"));
  if (live && !releaseReload) releaseReload = holdReload(() => t("recording.meet_update_waits"));
  else if (!live && releaseReload) {
    releaseReload();
    releaseReload = null;
  }
});

// The desktop app's tray (#21379, lib/desktop-live.ts): the meeting being recorded, named as the meeting page names it,
// and Stop Recording, once it records (stopRecording, like the page's Stop, does nothing while it is still starting);
// nothing once it is ending, over or failed. Sent only on a change.
listeners.add(() => {
  const r = current;
  const live = r && (r.phase === "recording" || r.phase === "paused");
  setDesktopRecording(live ? { name: r.title || t("recording.meet_meeting_now"), paused: r.phase === "paused" } : null, {
    "stop-recording": () => void stopRecording(),
    "pause-recording": () => pauseRecording(true), // the island's Pause and Resume (#21418)
    "resume-recording": () => pauseRecording(false),
  });
});

/** Tests: other ways to hear, talk to the hub, and tell time. */
export function setRecorderDeps(d: Partial<RecorderDeps> | null): void {
  deps = d ? { ...browserDeps, ...d } : browserDeps;
}

// ── the engine ──────────────────────────────────────────

let audio: MeetingAudio | null = null;
let socket: Socket | null = null;
let deviceController: DeviceMeetingController | null = null;
let ready = false;
let started = "";
let revision = 0;
let language = "";
let pending: Int16Array = new Int16Array(0);
/** The last KEEP frames, each with its second. */
let held: { at: number; pcm: Int16Array }[] = [];
let samples = 0;
let uploadTimer: unknown = null;
let retryTimer: unknown = null;
let retries = 0;
let ending = false;
/** The frames of the second being kept, from `chunkAt`. */
let chunk: Int16Array[] = [];
let chunkAt = 0;
/** Stretches the hub lacks (seconds): sent from what is kept, and nothing after their start is dropped meanwhile. */
let holes: [number, number][] = [];
/** The hub's `ack`, and what was dropped up to. */
let acked = 0;
let dropped = 0;
let filling = false;
let recordingGen = 0;
/** Kept writes in order: a read waits for the writes before it. */
let keeping: Promise<unknown> = Promise.resolve();
/** Lets go of the meeting's lock. */
let unlock: () => void = () => {};

function closeSocket() {
  const prev = socket;
  socket = null;
  ready = false;
  prev?.close();
}

function leaving(e: BeforeUnloadEvent) {
  e.preventDefault();
  e.returnValue = "";
}

function guard(on: boolean) {
  if (typeof window === "undefined") return;
  if (on) window.addEventListener("beforeunload", leaving);
  else window.removeEventListener("beforeunload", leaving);
}

function snapshot(ended = false): KeptMeeting {
  const r = current!;
  return { id: r.id, title: r.title, source: r.source, startedAt: started, seconds: r.seconds, bookmarks: r.bookmarks, language, ended, savedAt: deps.now() };
}

function body(complete: boolean, from?: KeptMeeting): Record<string, unknown> {
  revision = Math.max(revision + 1, deps.now());
  return uploadBody(from ?? snapshot(), revision, complete, deps.now());
}

function audioErrorCode(e: unknown, fallback: "no_audio" | "audio_capture"): string {
  const name = (e as { name?: string })?.name;
  if (name === "NotAllowedError" || name === "SecurityError") return "not_allowed";
  if (name === "NotFoundError" || name === "OverconstrainedError") return "no_audio";
  return fallback;
}

/** Runs `work` on the kept sound after the kept writes before it; a failure leaves the sound in memory only. */
function keep<T>(work: () => Promise<T>): Promise<T | undefined> {
  const next = keeping.then(work).catch(() => undefined);
  keeping = next;
  return next;
}

function keepChunk() {
  if (!current || !chunk.length) return;
  const pcm = new Int16Array(chunk.reduce((n, f) => n + f.length, 0));
  let o = 0;
  for (const f of chunk) {
    pcm.set(f, o);
    o += f.length;
  }
  const id = current.id;
  const at = chunkAt;
  chunk = [];
  void keep(() => deps.kept.add(id, { at, pcm }));
}

/** Drops what the hub has: up to its `ack`, but not past a hole's start. */
function dropKept() {
  if (!current) return;
  const upTo = Math.min(acked, ...holes.map((h) => h[0]));
  if (upTo < dropped + 1) return;
  dropped = upTo;
  const id = current.id;
  void keep(() => deps.kept.drop(id, upTo));
}

/** Sends the holes from what is kept; what is still missing after that cannot come from this computer. */
async function fillHoles() {
  if (filling || !current || ending || !holes.length) return;
  filling = true;
  const gen = recordingGen;
  const id = current.id;
  const want = holes;
  let again = false;
  try {
    await keep(() => Promise.resolve());
    if (gen !== recordingGen || ending) return;
    await sendKept(deps, id, want);
    if (gen !== recordingGen || ending) return;
    holes = holes.filter((h) => !want.some((w) => w[0] === h[0] && w[1] === h[1]));
    again = holes.length > 0; // new ones came meanwhile
    dropKept();
  } catch {
    // tried again at the next ready, and at the end with the rest of what is kept
  } finally {
    if (gen === recordingGen) filling = false;
  }
  if (again && gen === recordingGen && !ending) void fillHoles();
}

function scheduleUpload() {
  const gen = recordingGen;
  uploadTimer = deps.setTimer(() => {
    if (!current || ending || gen !== recordingGen) return;
    const id = current.id;
    void deps.upload(id, body(false)).then(
      (r) => {
        if (r?.stop && gen === recordingGen && current?.id === id) endedElsewhere();
      },
      () => {},
    );
    const m = snapshot();
    void keep(() => deps.kept.save(m));
    scheduleUpload();
  }, UPLOAD_MS);
}

function onFrame(pcm: Int16Array, level: number) {
  if (!current || ending || current.phase !== "recording") return;
  const next = new Int16Array(pending.length + pcm.length);
  next.set(pending);
  next.set(pcm, pending.length);
  pending = next;
  meterLevel.current = level;
  const before = samples;
  while (pending.length >= FRAME) {
    const frame = pending.slice(0, FRAME);
    pending = pending.slice(FRAME);
    const at = samples / RATE;
    samples += FRAME;
    held.push({ at, pcm: frame });
    if (held.length > KEEP) held.shift();
    if (!chunk.length) chunkAt = at;
    chunk.push(frame);
    if (chunk.length === CHUNK) keepChunk();
    if (ready && socket?.readyState === 1) socket.send(frame.buffer as ArrayBuffer);
  }
  // the page and the shell's panel follow the clock frame by frame (10 a second), not every block the browser hands on
  if (samples !== before) set({ seconds: samples / RATE });
}

function connect() {
  if (!current || ending) return;
  const gen = recordingGen;
  ready = false;
  set({ link: "connecting" });
  const ws = deps.openSocket(deps.socketURL(current.id));
  socket = ws;
  ws.binaryType = "arraybuffer";
  ws.onopen = () => {
    if (socket !== ws || ending || gen !== recordingGen) {
      ws.close();
      return;
    }
    ws.send(JSON.stringify({ type: "start", at: held[0]?.at ?? samples / RATE, timeline: { roles: [{ at: 0, attendance: "off" }], speaking: [] } }));
  };
  ws.onmessage = (e) => {
    if (socket !== ws || gen !== recordingGen || typeof e.data !== "string") return;
    let m: Record<string, unknown>;
    try {
      m = JSON.parse(e.data) as Record<string, unknown>;
    } catch {
      return;
    }
    onMessage(ws, m);
  };
  ws.onclose = () => {
    if (socket !== ws || gen !== recordingGen) return;
    socket = null;
    ready = false;
    if (!current || ending || current.error) return;
    set({ link: "down" });
    retryTimer = deps.setTimer(() => {
      if (gen !== recordingGen) return;
      connect();
    }, RETRY_MS[Math.min(retries++, RETRY_MS.length - 1)]);
  };
}

function onMessage(ws: Socket, m: Record<string, unknown>) {
  if (!current || socket !== ws) return;
  switch (m.type) {
    case "ready": {
      if (ending) return;
      ready = true;
      retries = 0;
      const from = typeof m.from === "number" ? m.from : 0;
      holes = Array.isArray(m.gaps) ? (m.gaps as unknown[]).filter((g): g is [number, number] => Array.isArray(g) && g.length === 2 && g.every((n) => typeof n === "number")) : [];
      resend(ws, from);
      set({ link: "live" });
      void fillHoles();
      return;
    }
    case "ack":
      if (ending) return;
      if (typeof m.at === "number") {
        acked = Math.max(acked, m.at);
        dropKept();
      }
      return;
    case "interim": {
      if (ending) return;
      const caption = { start: Number(m.start) || 0, text: String(m.text ?? "") };
      const was = current.interim;
      // a caption that moved on to a later start settled: it stays until a sentence of the hub's covers it
      const lines = was && was.text && caption.start > was.start ? withCaption(current.lines, was) : current.lines;
      set({ interim: caption.text ? caption : null, lines });
      return;
    }
    case "line": {
      const line: Caption = { start: Number(m.start) || 0, text: String(m.text ?? ""), n: Number(m.n) };
      if (current.lines.some((l) => l.n === line.n)) return;
      // a sentence of the hub's takes the place of the captions it covers
      const end = Number(m.end) || line.start;
      const lines = current.lines.filter((l) => l.n !== undefined || l.start < line.start || l.start > end);
      set({ lines: [...lines, line].sort((a, b) => a.start - b.start).slice(-200) });
      return;
    }
    case "problem":
      set({ problem: typeof m.code === "string" ? m.code : null });
      return;
    case "stop": // the owner ended it from another device or tab (#22551)
      endedElsewhere();
      return;
    case "reminder": // nobody has spoken for a while, or it has run long (#22603)
      if (ending) return;
      if (m.reason === "quiet" || m.reason === "long") set({ reminder: { reason: m.reason, minutes: Number(m.minutes) || 0 } });
      return;
    case "error":
      if (ending) return;
      if (m.fatal) {
        closeSocket();
        // the hub ended it (its recorder was away or did not end when told): it ends here too
        if (m.code === "recording_stopped") return endedElsewhere();
        set({ error: String(m.code ?? "failed"), link: "down" });
      }
      return;
  }
}

/** What the hub lacks after `ready {from}`, as the phone sends it (MeetingAudioRing.ready): the hub writes each frame
 *  where the last one ended, starting at `from`, and only a `seek` moves it. Its end older than the oldest sound held
 *  (a link down past the 60 seconds kept): a `seek` there first, the stretch between stays a gap. Else from `from` to the
 *  sample, a frame the hub already has part of sent from there on. */
function resend(ws: Socket, from: number) {
  const oldest = held[0]?.at;
  if (oldest !== undefined && from < oldest) {
    // the stretch skipped is a hole: it goes up from what is kept
    holes = [...holes, [from, oldest]];
    ws.send(JSON.stringify({ type: "seek", at: oldest }));
    for (const f of held) ws.send(f.pcm.buffer as ArrayBuffer);
    return;
  }
  for (const f of held) {
    if (f.at + FRAME / RATE <= from) continue;
    const skip = Math.max(0, Math.round((from - f.at) * RATE));
    ws.send((skip ? f.pcm.slice(skip) : f.pcm).buffer as ArrayBuffer);
  }
}

function withCaption(lines: Caption[], c: Caption): Caption[] {
  return [...lines, c].slice(-200);
}

/** Starts a meeting from `source`, named `title` ("" for the hub's own name), transcribed on the hub (default) or on
 *  this Mac (`mode === "device"`). Call it inside the click: the share is asked for before anything is awaited. */
export async function startRecording(source: MeetingSource, title: string, mode: MeetingTranscriptionMode = "hub"): Promise<void> {
  if (current && (current.phase === "recording" || current.phase === "paused" || current.phase === "starting" || current.phase === "ending")) return;
  const gen = ++recordingGen;
  closeSocket();
  deps.clearTimer(uploadTimer);
  deps.clearTimer(retryTimer);
  deviceController?.dispose();
  deviceController = null;
  if (mode === "device") {
    const controller = new DeviceMeetingController(
      {
        setInitial: (rec) => {
          current = rec;
          listeners.forEach((l) => l());
        },
        patch: (p) => set(p),
        meter: (rms) => {
          meterLevel.current = rms;
        },
        state: () => current,
        guard,
        endedElsewhere: () => endedElsewhere(),
      },
      {
        upload: deps.upload,
        postLive: deps.postLive,
        now: deps.now,
        uuid: deps.uuid,
        setTimer: deps.setTimer,
        clearTimer: deps.clearTimer,
      },
    );
    deviceController = controller;
    await controller.start(title);
    return;
  }
  let opening: Promise<MeetingAudio>;
  try {
    opening = deps.openAudio(source);
  } catch (e) {
    opening = Promise.reject(e);
  }
  const id = deps.uuid();
  current = {
    phase: "starting", id, title, source, shared: false, screen: false, startedAt: deps.now(), seconds: 0, lines: [], interim: null,
    link: "connecting", problem: null, error: null, bookmarks: [],
  };
  listeners.forEach((l) => l());
  ready = false;
  pending = new Int16Array(0);
  held = [];
  samples = 0;
  retries = 0;
  ending = false;
  revision = 0;
  chunk = [];
  holes = [];
  acked = 0;
  dropped = 0;
  filling = false;
  started = new Date(deps.now()).toISOString();
  language = typeof navigator !== "undefined" ? navigator.language || "" : "";
  let opened: MeetingAudio;
  try {
    opened = await opening;
  } catch (e) {
    if (gen !== recordingGen || ending) return;
    set({ phase: "failed", error: audioErrorCode(e, "no_audio"), link: "down" });
    return;
  }
  if (gen !== recordingGen || ending) {
    opened.close();
    return;
  }
  audio = opened;
  set({ shared: opened.shared, screen: source !== "mic" && Boolean(opened.grab) });
  opened.onShareEnded(() => {
    if (gen === recordingGen && current?.id === id && current.phase !== "failed" && current.phase !== "ended") {
      set({ shared: false, screen: false });
    }
  });
  // Start audio capture before registering the meeting on the hub or entering "recording", so any sync/async capture
  // failure rolls back cleanly without leaving a fake recording state, open tracks, or an orphan hub meeting.
  try {
    await opened.start((pcm, level) => {
      if (gen !== recordingGen) return;
      onFrame(pcm, level);
    });
  } catch (e) {
    opened.close();
    if (audio === opened) audio = null;
    if (gen !== recordingGen || ending) return;
    meterLevel.current = 0;
    set({ phase: "failed", error: audioErrorCode(e, "audio_capture"), link: "down" });
    return;
  }
  if (gen !== recordingGen || ending) {
    opened.close();
    if (audio === opened) audio = null;
    return;
  }
  try {
    const res = await deps.upload(id, body(false));
    if (res.transcription !== "hub") throw new Error(res.transcription_problem || "not_hub");
  } catch (e) {
    opened.close();
    if (audio === opened) audio = null;
    if (gen !== recordingGen || ending) return;
    meterLevel.current = 0;
    set({ phase: "failed", error: e instanceof Error && /^[a-z_]+$/.test(e.message) ? e.message : "upload", link: "down" });
    return;
  }
  if (gen !== recordingGen || ending) {
    opened.close();
    if (audio === opened) audio = null;
    return;
  }
  set({ phase: "recording" });
  guard(true);
  hold(id);
  const m = snapshot();
  void keep(() => deps.kept.save(m));
  connect();
  scheduleUpload();
}

export function pauseRecording(on: boolean): void {
  if (deviceController) {
    deviceController.pause(on);
    return;
  }
  if (!current || (current.phase !== "recording" && current.phase !== "paused")) return;
  audio?.pause(on);
  if (on) meterLevel.current = 0;
  set({ phase: on ? "paused" : "recording" });
}

/** One frame of the shared tab or screen now (a meeting photo); null when none is shared. */
export function grabShared(): Promise<ImageBitmap | null> {
  return audio?.grab?.() ?? Promise.resolve(null);
}

/** A bookmark at the recording's current second. */
export function bookmark(): void {
  if (deviceController) {
    deviceController.bookmark();
    return;
  }
  if (current && (current.phase === "recording" || current.phase === "paused")) {
    set({ bookmarks: [...current.bookmarks, current.seconds] });
    const m = snapshot();
    void keep(() => deps.kept.save(m));
  }
}

/** Holds the meeting's lock while this tab records it: another tab's finishKeptMeetings leaves it alone. */
function hold(id: string) {
  let released = false;
  let releaseLock: (() => void) | null = null;
  unlock = () => {
    released = true;
    const fn = releaseLock;
    releaseLock = null;
    fn?.();
  };
  deps.locks
    ?.request(meetingLockName(id), () => {
      if (released) return Promise.resolve();
      return new Promise<void>((resolve) => {
        releaseLock = resolve;
      });
    })
    .catch(() => {});
}

/** Claims the current meeting lock release handle so an older teardown can never unlock a newer recording. */
function takeLock(): () => void {
  const release = unlock;
  unlock = () => {};
  return release;
}

/** Ends the meeting: the socket's end, the complete upload, and the hub writes the minutes. */
export async function stopRecording(): Promise<void> {
  if (deviceController) {
    await deviceController.stop();
    return;
  }
  if (!current || ending || (current.phase !== "recording" && current.phase !== "paused")) return;
  ending = true;
  const gen = recordingGen;
  const release = takeLock();
  guard(false);
  audio?.close();
  audio = null;
  deps.clearTimer(uploadTimer);
  deps.clearTimer(retryTimer);
  meterLevel.current = 0;
  set({ phase: "ending", reminder: null });
  keepChunk();
  const m = snapshot(true);
  const saved = keep(() => deps.kept.save(m));
  if (socket?.readyState === 1) {
    try {
      socket.send(JSON.stringify({ type: "end", at: samples / RATE }));
    } catch {
      closeSocket();
    }
  } else if (socket) {
    closeSocket();
  }
  // what is kept goes up before the complete upload: once complete with no gap left, the hub's final pass starts
  let sent = false;
  try {
    await saved;
    await sendKept(deps, m.id);
    sent = true;
  } catch (e) {
    // kept for later: finishKeptMeetings sends it and the complete upload again; a refusal no try changes (the hub
    // ended it, or it is gone) leaves nothing to send
    sent = finalRefusal(e);
  }
  if (sent) {
    try {
      await deps.upload(m.id, body(true, m));
    } catch (e) {
      if (!finalRefusal(e)) sent = false;
    }
  }
  if (sent) await keep(() => deps.kept.forget(m.id));
  else noteFinishing(m, "waiting");
  release();
  if (gen === recordingGen) {
    closeSocket();
    set({ phase: "ended", interim: null });
  }
}

/** The hub says the owner ended this meeting elsewhere (the socket's `stop` or `recording_stopped`, an upload's `stop`):
 *  it ends as after the page's End, and the ended card says so. */
function endedElsewhere(): void {
  if (!current || (current.phase !== "recording" && current.phase !== "paused")) return;
  set({ endedElsewhere: true });
  void stopRecording();
}

/** Keep Recording after the hub's reminder (#22603): the reminder goes at once, and the hub silences it for an hour. */
export function keepRecording(): void {
  const r = current;
  if (!r?.reminder || (r.phase !== "recording" && r.phase !== "paused")) return;
  const reason = r.reminder.reason;
  set({ reminder: null });
  void deps.keep(r.id, reason).catch(() => {});
}

/** Cancels a device meeting still in its starting phase (first-run asset download / engine setup). */
export function cancelStartingRecording(): void {
  deviceController?.cancel();
}

/** Forgets an ended or failed recording (the page's "Start another"). */
export function clearRecording(): void {
  if (current && (current.phase === "ended" || current.phase === "failed")) {
    recordingGen++;
    deviceController?.dispose();
    deviceController = null;
    closeSocket();
    current = null;
    listeners.forEach((l) => l());
  }
}

// ── meetings this browser did not finish ────────────────

/** A kept meeting being finished, or how that went. */
export interface Finishing {
  id: string;
  title: string;
  state: "sending" | FinishOutcome["kind"];
  /** too_late: the seconds kept that the hub could not take any more. */
  seconds: number;
}

let finishing: Finishing[] = [];
let finishRun: Promise<void> | null = null;

/** The kept meetings being finished in this tab, and how it went (the Meetings page shows them). */
export function finishingMeetings(): Finishing[] {
  return finishing;
}

function noteFinishing(m: KeptMeeting, state: Finishing["state"], seconds = 0) {
  finishing = [...finishing.filter((f) => f.id !== m.id), { id: m.id, title: m.title, state, seconds }];
  listeners.forEach((l) => l());
}

/** The page's ×: no more word of it. */
export function dismissFinishing(id: string): void {
  finishing = finishing.filter((f) => f.id !== id);
  listeners.forEach((l) => l());
}

/** Runs `work` unless another tab records `m`: its lock is held, or without the browser's locks, it is not ended and
 *  was written lately. */
async function unlessRecording(m: KeptMeeting, work: () => Promise<void>): Promise<void> {
  if (deps.locks) {
    await deps.locks.request(meetingLockName(m.id), { ifAvailable: true }, async (lock) => {
      if (lock) await work();
    });
    return;
  }
  if (!m.ended && deps.now() - m.savedAt < RECENT_MS) return;
  await work();
}

/** Finishes what this browser kept of meetings it did not finish (a tab closed, a crash, the hub out of reach at the
 *  end): their sound, then the complete upload. The one this tab records is left alone; one run at a time. */
export function finishKeptMeetings(): Promise<void> {
  const run = async () => {
    const kept = await deps.kept.meetings().catch((): KeptMeeting[] => []);
    for (const m of kept) {
      if (m.id === current?.id && current.phase !== "ended" && current.phase !== "failed") continue;
      await unlessRecording(m, async () => {
        noteFinishing(m, "sending");
        const out = await finishKept(deps, m);
        noteFinishing(m, out.kind, out.kind === "too_late" ? out.seconds : 0);
      }).catch(() => {});
    }
  };
  return (finishRun ??= run().finally(() => (finishRun = null)));
}

/** The tab goes while recording (after asking). A meeting whose sound the hub has (the link up, nothing still going
 *  out, no hole) ends now: `end`, and the complete upload as the page unloads, forgetting the local copy only after
 *  the hub accepts (or permanently refuses) that upload so a failed or interrupted unload never drops the meeting. Else
 *  it is not completed: what is kept waits for finishKeptMeetings, and the hub waits for it too (12 hours for a meeting
 *  that never completes, against 30 minutes once complete, or none when it knows of no gap: a tail it never got is
 *  none). */
export function leaveRecording(): void {
  if (deviceController) {
    deviceController.leave();
    return;
  }
  if (!current || ending) return;
  if (current.phase === "starting") {
    ending = true;
    recordingGen++;
    guard(false);
    audio?.close();
    audio = null;
    deps.clearTimer(uploadTimer);
    deps.clearTimer(retryTimer);
    closeSocket();
    meterLevel.current = 0;
    takeLock()();
    set({ phase: "failed", error: null, link: "down" });
    return;
  }
  if (current.phase !== "recording" && current.phase !== "paused") return;
  ending = true;
  const gen = recordingGen;
  const release = takeLock();
  guard(false);
  audio?.close();
  audio = null;
  deps.clearTimer(uploadTimer);
  deps.clearTimer(retryTimer);
  meterLevel.current = 0;
  const id = current.id;
  let whole = socket?.readyState === 1 && ready && !holes.length && !(socket.bufferedAmount ?? 0);
  set({ phase: "ending", reminder: null });
  keepChunk();
  const m = snapshot(true);
  const saved = keep(() => deps.kept.save(m));
  if (socket?.readyState === 1) {
    try {
      socket.send(JSON.stringify({ type: "end", at: samples / RATE }));
    } catch {
      whole = false;
      closeSocket();
    }
  } else if (socket) {
    closeSocket();
  }
  if (whole) {
    let completing: Promise<unknown>;
    try {
      completing = deps.upload(id, body(true, m), { keepalive: true });
    } catch (e) {
      completing = Promise.reject(e);
    }
    void completing
      .then(
        () => true,
        (e) => finalRefusal(e),
      )
      .then(async (canForget) => {
        if (canForget) await keep(() => deps.kept.forget(id));
        else await saved;
        release();
        if (gen === recordingGen) {
          closeSocket();
          if (!canForget) noteFinishing(m, "waiting");
          set({ phase: "ended", interim: null });
        }
      })
      .finally(() => {
        release();
      });
  } else {
    void saved.finally(() => {
      release();
      if (gen === recordingGen) {
        closeSocket();
        noteFinishing(m, "waiting");
        set({ phase: "ended", interim: null });
      }
    });
  }
}

// Another tab of this browser asks to end the meeting this tab records (Elsewhere.tsx, askTabToEnd): it ends as when the
// hub says so. Unref'd where the runtime has it (tests in Node), so the channel never keeps the process alive.
if (typeof BroadcastChannel !== "undefined") {
  const channel = new BroadcastChannel(MEETINGS_CHANNEL);
  (channel as { unref?: () => void }).unref?.();
  channel.onmessage = (e: MessageEvent) => {
    const m = e.data as { type?: unknown; id?: unknown } | null;
    if (m?.type === "end" && typeof m.id === "string" && m.id === current?.id) endedElsewhere();
  };
}

if (typeof window !== "undefined") {
  window.addEventListener("pagehide", leaveRecording);
  window.addEventListener("online", () => {
    if (finishing.some((f) => f.state === "waiting")) void finishKeptMeetings();
  });
}
