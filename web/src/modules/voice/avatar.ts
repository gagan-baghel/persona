// Coordinates the live talking-head avatar for a browser voice call (docs/assistant/voice.md 5.13).
// Manages negotiation state, the display mode kept on the device (Voice only turns the video off), the picture's size
// (said ahead in `video`, then the decoded frame's), visibility-gated `/avatar/ws` socket + `avatar_view`,
// WebCodecs H.264 decoding, audio-clock scheduling, 300 ms clear->idle bound, > 1 s stall fallback, PCM fallback,
// canvas rendering (aspect-fit), prompt VideoFrame/decoder release, and numeric-only telemetry logs.
import { avatarViewFrame } from "./frames";
import { readAvatarMode, writeAvatarMode, type AvatarDisplayMode, type AvatarVideoSize } from "./avatar-layout";
import { AvatarPosterLoader, edgeColor, type AvatarPosterDeps, type AvatarPosterSnapshot } from "./avatar-poster";
import { AvatarSchedule } from "./avatar-schedule";
import { AvatarVideoDecoder, type AvatarPicture, type AvatarVideoDecoding } from "./avatar-video";
import {
  AVATAR_FEATURE, AVATAR_IDLE_GENERATION, parseAvatarVideoFrame,
  type AvatarMediaStamp, type VoiceAvatarState, type VoiceAvatarStatus,
} from "./avatar-wire";
import type { VoiceReady } from "./wire";

export { AVATAR_ENABLED_KEY, AVATAR_MODE_KEY } from "./avatar-layout";
/** Fall back to the orb when no new decoded video frame arrives for more than 1 s. */
export const AVATAR_STALL_MS = 1000;
/** Guarantee return to the idle look within 300 ms after a clear. */
export const AVATAR_CLEAR_IDLE_MS = 300;
/** After a PCM fallback reply with no `reply{end}`, resume video once quiet for 3 s. */
export const AVATAR_PCM_QUIET_MS = 3000;
/** The video fades out over the poster (or the orb) before its canvas is cleared: the stage's opacity transition. */
export const AVATAR_FADE_MS = 240;
/** How often the video's edge colour (the tile's backdrop behind the picture) is read again. */
export const AVATAR_BACKDROP_EVERY_MS = 2000;
/** Reconnect backoff for `/avatar/ws` while the avatar view is wanted. */
export const AVATAR_RETRY_DELAYS_MS = [1000, 2000, 4000] as const;
/** How long a call's first `avatar_view` waits for the page when only the page keeps it `off`: the stage says whether
 *  it shows the video once it is drawn, which comes after `ready`. A shown call so says `on` first, never `off` then
 *  `on`, which would end the avatar's first session and start another (docs/assistant/voice.md 5.13 "Shown or not"). */
export const AVATAR_VIEW_WAIT_MS = 1000;

export type AvatarSurfaceKind = "main" | "pip";

export interface AvatarSocketLike {
  binaryType: string;
  readonly readyState: number;
  onopen: ((ev: unknown) => void) | null;
  onmessage: ((ev: { data: unknown }) => void) | null;
  onclose: ((ev: { code?: number; reason?: string }) => void) | null;
  close(code?: number): void;
}

export interface VoiceAvatarSnapshot extends AvatarPosterSnapshot {
  avatarNegotiated: boolean;
  avatarState: VoiceAvatarState;
  avatarShowing: boolean;
  avatarEnabled: boolean;
  /** The display mode chosen on this device (null: the window's default, docs/design/DESIGN_SYSTEM.md). */
  avatarMode: AvatarDisplayMode | null;
  /** The picture's size as `ready.avatar.video` / `avatar.video` said to expect it; null when none said. */
  avatarVideoSize: AvatarVideoSize | null;
  /** The decoded frame's real size, once one was drawn in this call. */
  avatarFrameSize: AvatarVideoSize | null;
  /** The avatar's flat backdrop colour (`rgb(r, g, b)`): the video's edge, else the poster's; null when unknown. The
   *  tile takes it behind the picture. */
  avatarBackdrop: string | null;
}

export interface VoiceAvatarDeps {
  avatarSocketURL(token: string): string | null;
  openAvatarSocket(url: string): AvatarSocketLike;
  sendControl(text: string): void;
  playhead(): AvatarMediaStamp | null;
  /** Current audio output latency in seconds (0 when unavailable). */
  outputLatency?(): number;
  makeVideoDecoder?(onFrame: (stamp: AvatarMediaStamp, picture: AvatarPicture) => void): AvatarVideoDecoding;
  now(): number;
  setTimer(fn: () => void, ms: number): unknown;
  clearTimer(id: unknown): void;
  reducedMotion?(): boolean;
  /** The display mode kept on the device (default: localStorage, avatar-layout.ts). */
  readMode?(): AvatarDisplayMode | null;
  writeMode?(mode: AvatarDisplayMode): void;
  log?(line: string): void;
  onChange(): void;
  /** The avatar's poster (docs/assistant/voice.md 5.13 "Poster"); without it there is no poster. */
  fetchPoster?: AvatarPosterDeps["fetchPoster"];
  posterCacheKey?: string;
  decodePoster?: AvatarPosterDeps["decode"];
}

interface SurfaceEntry {
  visible: boolean;
  canvas: HTMLCanvasElement | null;
  win: Window | null;
}

function sameSize(a: AvatarVideoSize | null, b: AvatarVideoSize | null): boolean {
  return a === b || (a !== null && b !== null && a.width === b.width && a.height === b.height);
}

function browserReducedMotion(): boolean {
  try {
    return typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
  } catch {
    return false;
  }
}

/** Draws `picture` aspect-fit into `canvas`, updating backing dimensions for crisp HiDPI rendering. Where the picture
 *  does not fill the square, `backdrop` (its own edge colour) fills the rest, or, unknown, the tile's background: the
 *  canvas is never left see-through there, so nothing under it (the poster) shows between bars. */
export function drawPictureAspectFit(canvas: HTMLCanvasElement, picture: AvatarPicture, win?: Window | null, backdrop?: string | null): void {
  const ctx = canvas.getContext("2d");
  if (!ctx) return;
  const fw = picture.displayWidth || 512;
  const fh = picture.displayHeight || 512;
  const rect = typeof canvas.getBoundingClientRect === "function" ? canvas.getBoundingClientRect() : { width: 0, height: 0 };
  const dpr = Math.min(Math.max(win?.devicePixelRatio ?? (typeof devicePixelRatio === "number" ? devicePixelRatio : 1), 1), 2);
  const targetW = rect.width > 0 ? Math.round(rect.width * dpr) : fw;
  const targetH = rect.height > 0 ? Math.round(rect.height * dpr) : fh;
  if (canvas.width !== targetW || canvas.height !== targetH) {
    canvas.width = targetW;
    canvas.height = targetH;
  }
  ctx.clearRect(0, 0, canvas.width, canvas.height);
  const scale = Math.min(canvas.width / fw, canvas.height / fh);
  const dw = fw * scale;
  const dh = fh * scale;
  const dx = (canvas.width - dw) / 2;
  const dy = (canvas.height - dh) / 2;
  if (dw < canvas.width - 0.5 || dh < canvas.height - 0.5) {
    const fill = backdrop ?? tileBackground(canvas, win);
    if (fill) {
      ctx.fillStyle = fill;
      ctx.fillRect(0, 0, canvas.width, canvas.height);
    }
  }
  ctx.drawImage(picture as unknown as CanvasImageSource, dx, dy, dw, dh);
}

/** The first opaque background around `canvas` (its tile's), read only when a picture leaves bars and its colour is
 *  unknown; null when there is none to read. */
function tileBackground(canvas: HTMLCanvasElement, win?: Window | null): string | null {
  const view = win ?? (typeof window !== "undefined" ? window : null);
  let el = canvas.parentElement;
  for (let i = 0; el && view && i < 4; i++, el = el.parentElement) {
    const bg = view.getComputedStyle(el).backgroundColor;
    if (bg && bg !== "transparent" && !/^rgba\(.*,\s*0\)$/.test(bg)) return bg;
  }
  return null;
}

function clearCanvas(canvas: HTMLCanvasElement | null): void {
  if (!canvas || canvas.width === 0 || canvas.height === 0) return;
  const ctx = canvas.getContext("2d");
  ctx?.clearRect(0, 0, canvas.width, canvas.height);
}

export class VoiceAvatarController {
  private negotiated = false;
  private connected = false;
  private state: VoiceAvatarState = "starting";
  private showing = false;
  private mode: AvatarDisplayMode | null;
  /** The size said ahead (`video`), and the decoded frame's. */
  private announced: AvatarVideoSize | null = null;
  private decoded: AvatarVideoSize | null = null;
  private token: string | null = null;
  /** What the last `avatar_view` said (null: none on this connection yet). */
  private viewSent: boolean | null = null;
  /** The first `avatar_view` waits for the page (AVATAR_VIEW_WAIT_MS); `viewWaited`: that wait is over on this
   *  connection. */
  private viewWait: unknown = undefined;
  private viewWaited = false;
  private socket: AvatarSocketLike | null = null;
  private socketEpoch = 0;
  private socketOpened = false;
  private decoder: AvatarVideoDecoding | null = null;
  private readonly schedule = new AvatarSchedule<AvatarPicture>();
  private surfaces: Record<AvatarSurfaceKind, SurfaceEntry> = {
    main: { visible: false, canvas: null, win: null },
    pip: { visible: false, canvas: null, win: null },
  };
  private attempt = 0;
  private retryTimer: unknown = undefined;
  private stallTimer: unknown = undefined;
  private clearTimer: unknown = undefined;
  private rafId: number | null = null;
  private rafWin: Window | null = null;
  private tickTimer: unknown = undefined;
  private pictureAt: number | null = null;
  private clearedAt: number | null = null;
  private loggedReplyGen: number | null = null;
  private shownCount = 0;
  private lateDrops = 0;
  private voiceAsPCM = false;
  private pcmReplyEnded = false;
  private pcmAt = 0;
  private playing = false;
  private readonly poster: AvatarPosterLoader;
  /** The video's edge colour and when it was last read (null: not yet in this session). */
  private videoBackdrop: string | null = null;
  private reason: string | undefined = undefined;
  private backdropAt: number | null = null;
  private fadeTimer: unknown = undefined;

  constructor(private readonly deps: VoiceAvatarDeps) {
    this.mode = deps.readMode ? deps.readMode() : readAvatarMode();
    this.poster = new AvatarPosterLoader({
      fetchPoster: deps.fetchPoster,
      cacheKey: deps.posterCacheKey,
      decode: deps.decodePoster,
      onChange: () => this.deps.onChange(),
    });
  }

  getSnapshot(): VoiceAvatarSnapshot {
    const poster = this.poster.getSnapshot();
    return {
      avatarNegotiated: this.negotiated,
      avatarState: this.state,
      avatarShowing: this.showing,
      avatarEnabled: this.enabled,
      avatarMode: this.mode,
      avatarVideoSize: this.announced,
      avatarFrameSize: this.decoded,
      ...poster,
      avatarBackdrop: this.videoBackdrop ?? poster.avatarPosterBackdrop,
    };
  }

  /** Highest generation cut by `clear`; Opus packets with `0 < gen <= cut` are dropped. */
  get cut(): number {
    return this.schedule.cut;
  }

  /** Exposed for unit tests to verify zero frames remain buffered after clear/reset. */
  get pendingFrames(): number {
    return this.schedule.pendingCount;
  }

  get socketOpen(): boolean {
    return this.socket !== null;
  }

  /** Voice only turns the video off; Full screen and Side by side show it. */
  private get enabled(): boolean {
    return this.mode !== "voice";
  }

  private get reducedMotion(): boolean {
    return this.deps.reducedMotion ? this.deps.reducedMotion() : browserReducedMotion();
  }

  private get seen(): boolean {
    if (this.reducedMotion) return false;
    return this.surfaces.main.visible || this.surfaces.pip.visible;
  }

  private get wanted(): boolean {
    return this.negotiated && this.connected && this.seen && this.enabled && this.state !== "off";
  }

  // ── call lifecycle ──

  onReady(ready: VoiceReady): void {
    this.connected = true;
    this.viewSent = null;
    this.stopViewWait();
    const has = ready.features.includes(AVATAR_FEATURE);
    const prevNegotiated = this.negotiated;
    this.negotiated = has;
    this.token = has ? (ready.avatar?.token ?? null) : null;
    this.announced = has ? (ready.avatar?.video ?? null) : null;
    this.decoded = null;
    this.voiceAsPCM = false;
    this.pcmReplyEnded = false;
    this.loggedReplyGen = null;
    if (has) this.poster.want(ready.avatar?.poster); // none named: the extension has no poster (any more)
    else this.poster.end();
    this.reason = ready.avatar?.reason;
    if (has) {
      this.state = ready.avatar?.state ?? "starting";
      this.schedule.resetAll();
      this.log(`[voice] avatar negotiated state=${this.state}${ready.avatar?.reason ? ` reason=${ready.avatar.reason}` : ""}`);
    } else {
      this.state = "off";
      this.schedule.resetAll();
      this.setShowing(false);
    }
    this.syncSocket();
    if (prevNegotiated !== this.negotiated || has) this.deps.onChange();
  }

  onStatus(status: VoiceAvatarStatus): void {
    if (!this.negotiated) return;
    this.poster.want(status.poster); // every avatar frame names the poster as it is now (absent: none)
    if (status.video && !sameSize(status.video, this.announced)) {
      // a size said ahead: kept until another is said (a frame without one changes nothing)
      this.announced = status.video;
      this.deps.onChange();
    }
    if (status.state === this.state && status.reason === this.reason) return; // only the poster (or the size) changed
    this.reason = status.reason;
    this.log(`[voice] avatar state=${status.state}${status.reason ? ` reason=${status.reason}` : ""}`);
    if (status.state === "starting" && this.state !== "starting") {
      // New avatar session starts a fresh timeline.
      this.schedule.reset();
      this.pictureAt = null;
      this.loggedReplyGen = null;
      this.videoBackdrop = this.backdropAt = null;
    }
    const changed = this.state !== status.state;
    this.state = status.state;
    if (status.state !== "live") this.setShowing(false);
    this.syncSocket();
    if (changed) this.deps.onChange();
  }

  onVoiceArrived(stamp: AvatarMediaStamp): void {
    if (!this.negotiated) return;
    if (this.voiceAsPCM) this.pcmReplyEnded = true;
    this.schedule.voiceArrived(stamp, this.deps.now());
  }

  onVoiceAsPCM(): void {
    if (!this.negotiated) return;
    if (!this.voiceAsPCM && this.state === "live") {
      this.log("[voice] avatar pcm fallback active");
    }
    this.voiceAsPCM = true;
    this.pcmReplyEnded = false;
    this.pcmAt = this.deps.now();
    this.setShowing(false);
  }

  onReplyEnded(playing: boolean): void {
    if (!this.voiceAsPCM) return;
    if (playing) this.pcmReplyEnded = true;
    else this.voiceAsPCM = false;
  }

  onAudioPlaying(on: boolean): void {
    this.playing = on;
    if (!on && this.voiceAsPCM && this.pcmReplyEnded) {
      this.voiceAsPCM = false;
      this.pcmReplyEnded = false;
    }
  }

  onClear(gen?: number): void {
    if (!this.negotiated) return;
    this.voiceAsPCM = false;
    this.pcmReplyEnded = false;
    this.schedule.clear(gen);
    if ((this.showing || (this.socket !== null && this.shownCount > 0)) && this.clearedAt === null) {
      const started = this.deps.now();
      this.clearedAt = started;
      this.cancelClearTimer();
      this.clearTimer = this.deps.setTimer(() => {
        this.clearTimer = undefined;
        if (this.clearedAt !== started) return;
        const ms = Math.round(this.deps.now() - started);
        this.clearedAt = null;
        this.setShowing(false);
        this.log(`[voice] avatar clear->idle ${ms}ms`);
      }, AVATAR_CLEAR_IDLE_MS);
    }
  }

  onDisconnected(): void {
    this.connected = false;
    this.viewSent = null;
    this.stopViewWait();
    this.voiceAsPCM = false;
    this.pcmReplyEnded = false;
    this.closeSocket("call disconnected");
    this.setShowing(false);
  }

  onEnded(): void {
    this.onDisconnected();
    this.poster.end(); // the kept poster stays for the next call
    const changed = this.negotiated;
    this.negotiated = false;
    this.token = null;
    this.schedule.resetAll();
    if (changed) this.deps.onChange();
  }

  // ── UI controls & surfaces ──

  /** Chooses the display mode on this device: Voice only turns the video off (`avatar_view{on:false}`), the others
   *  show it. */
  setMode(mode: AvatarDisplayMode): void {
    if (this.mode === mode) return;
    const was = this.enabled;
    this.mode = mode;
    if (this.deps.writeMode) this.deps.writeMode(mode);
    else writeAvatarMode(mode);
    this.log(`[voice] avatar mode=${mode}`);
    if (was !== this.enabled) {
      if (!this.enabled) this.setShowing(false);
      this.syncSocket();
    }
    this.deps.onChange();
  }

  setSurface(kind: AvatarSurfaceKind, visible: boolean, canvas: HTMLCanvasElement | null, win: Window | null = null): void {
    const prev = this.surfaces[kind];
    const changed = prev.visible !== visible || prev.canvas !== canvas || prev.win !== win;
    if (!changed) return;
    const otherKind: AvatarSurfaceKind = kind === "main" ? "pip" : "main";
    this.surfaces[kind] = { visible, canvas, win };
    // Copy the last painted frame to a newly attached visible canvas (e.g. opening or resizing PiP mid-call) without holding a VideoFrame.
    if (visible && canvas && this.showing) {
      const prevCanvas = prev.canvas && prev.canvas !== canvas && prev.canvas.width > 0 && prev.canvas.height > 0 ? prev.canvas : null;
      const otherCanvas = this.surfaces[otherKind].canvas;
      const srcCanvas = prevCanvas ?? (otherCanvas && otherCanvas.width > 0 && otherCanvas.height > 0 ? otherCanvas : null);
      if (srcCanvas) {
        const ctx = canvas.getContext("2d");
        if (ctx) {
          canvas.width = srcCanvas.width;
          canvas.height = srcCanvas.height;
          ctx.drawImage(srcCanvas, 0, 0);
        }
      }
    }
    if (!visible && canvas) clearCanvas(canvas);
    this.syncSocket();
    if (this.wanted && this.socket) this.ensureTickLoop();
  }

  /** The page could not show the poster at `url`: the call's own fallback instead (docs/assistant/voice.md 5.13). */
  posterBroken(url: string): void {
    this.poster.broken(url);
  }

  /** Re-evaluates reduced-motion / visibility state (called when prefers-reduced-motion media query changes). */
  refreshVisibility(): void {
    this.syncSocket();
  }

  // ── display tick (also callable directly from tests) ──

  tick(): void {
    const now = this.deps.now();
    if (this.state !== "live") {
      this.setShowing(false);
      return;
    }

    const voice = this.deps.playhead();
    const decision = this.schedule.next(voice, now, this.deps.outputLatency?.() ?? 0);
    this.lateDrops += decision.dropped;

    const avatarHeard = voice !== null && voice.gen > this.schedule.cut;
    if (this.voiceAsPCM && ((this.pcmReplyEnded && avatarHeard) || (!this.playing && now - this.pcmAt > AVATAR_PCM_QUIET_MS))) {
      this.voiceAsPCM = false;
      this.pcmReplyEnded = false;
    }

    if (decision.show) {
      const { stamp, picture } = decision.show;
      try {
        if (this.voiceAsPCM) {
          this.setShowing(false);
        } else {
          this.shownCount++;
          if (decision.clock.kind === "voice" && stamp.gen !== AVATAR_IDLE_GENERATION && this.loggedReplyGen !== stamp.gen) {
            this.loggedReplyGen = stamp.gen;
            const audioMs = Math.round(decision.clock.stamp.ptsUs / 1000);
            const offsetMs = Math.round((stamp.ptsUs - decision.clock.stamp.ptsUs) / 1000);
            this.log(`[voice] avatar reply gen=${stamp.gen} first frame audio=${audioMs}ms offset=${offsetMs}ms`);
          }
          if (this.clearedAt !== null) {
            const ms = Math.round(now - this.clearedAt);
            this.clearedAt = null;
            this.cancelClearTimer();
            this.log(`[voice] avatar clear->idle ${ms}ms`);
          }
          this.readBackdrop(picture, now);
          this.noteFrameSize(picture);
          this.paintVisibleCanvases(picture);
          this.setShowing(true);
        }
      } finally {
        try {
          picture.close();
        } catch {
          // already closed
        }
      }
    }

    if (this.clearedAt !== null && now - this.clearedAt >= AVATAR_CLEAR_IDLE_MS) {
      const ms = Math.round(now - this.clearedAt);
      this.clearedAt = null;
      this.cancelClearTimer();
      this.setShowing(false);
      this.log(`[voice] avatar clear->idle ${ms}ms`);
    }

    if (this.showing && (this.pictureAt === null || now - this.pictureAt > AVATAR_STALL_MS)) {
      this.log(`[voice] avatar stall >${AVATAR_STALL_MS}ms`);
      this.setShowing(false);
    }
  }

  // ── internal socket, decoder & timers ──

  private syncSocket(): void {
    const want = this.wanted;
    // Said as soon as it is known after `ready`, `off` too: the extension routes the replies by it (5.13 "Shown or
    // not"). The display mode, reduced motion and the avatar's state are known now; whether the page shows the video
    // is not until the stage first reports, so a first `off` that only the page explains waits for it a moment.
    if (this.connected && this.negotiated && this.viewSent !== want) {
      if (this.viewSent === null && !want && this.enabled && !this.reducedMotion && this.state !== "off" && !this.viewWaited) {
        this.waitForView();
      } else {
        this.stopViewWait();
        this.deps.sendControl(avatarViewFrame(want));
        this.viewSent = want;
      }
    }
    if (want) {
      if (!this.socket && this.retryTimer === undefined) this.openSocket();
    } else {
      this.closeSocket(this.seen ? "not wanted" : "not seen");
      this.setShowing(false);
    }
  }

  private openSocket(): void {
    if (!this.token) return;
    const url = this.deps.avatarSocketURL(this.token);
    if (!url) return;
    const epoch = ++this.socketEpoch;
    this.socketOpened = false;
    this.schedule.reset();
    this.pictureAt = null;
    this.shownCount = 0;
    this.lateDrops = 0;

    const decoder = this.deps.makeVideoDecoder
      ? this.deps.makeVideoDecoder((stamp, pic) => this.onDecodedFrame(epoch, stamp, pic))
      : new AvatarVideoDecoder((stamp, pic) => this.onDecodedFrame(epoch, stamp, pic), undefined, (line) => this.log(line));
    this.decoder = decoder;

    const sock = this.deps.openAvatarSocket(url);
    sock.binaryType = "arraybuffer";
    this.socket = sock;
    sock.onopen = () => {
      if (epoch !== this.socketEpoch) return;
      this.socketOpened = true;
      this.attempt = 0;
    };
    sock.onmessage = (ev) => {
      if (epoch !== this.socketEpoch) return;
      if (!(ev.data instanceof ArrayBuffer)) return;
      const unit = parseAvatarVideoFrame(ev.data);
      if (!unit) return;
      // Decode every unit in the run in order (even hidden generations) so delta prediction stays intact.
      this.decoder?.decode(unit);
    };
    sock.onclose = (ev) => {
      if (epoch !== this.socketEpoch) return;
      this.socket = null;
      this.closeDecoder();
      this.stopTickLoop();
      this.cancelStallTimer();
      this.setShowing(false);
      const replaced = ev?.code === 1000 && ev?.reason === "replaced";
      this.log(`[voice] avatar video closed shown=${this.shownCount} late=${this.lateDrops}`);
      if (!replaced && this.wanted) this.scheduleRetry();
    };

    this.ensureTickLoop();
  }

  private closeSocket(reason: string): void {
    this.cancelRetryTimer();
    this.cancelStallTimer();
    this.cancelClearTimer();
    this.stopTickLoop();
    this.attempt = 0;
    const sock = this.socket;
    this.socket = null;
    this.socketEpoch++;
    this.closeDecoder();
    this.schedule.reset();
    this.pictureAt = null;
    this.clearedAt = null;
    if (sock) {
      sock.onopen = sock.onmessage = sock.onclose = null;
      try {
        sock.close(1000);
      } catch {
        // already closed
      }
      this.log(`[voice] avatar video closed (${reason}) shown=${this.shownCount} late=${this.lateDrops}`);
    }
  }

  private closeDecoder(): void {
    const dec = this.decoder;
    this.decoder = null;
    if (!dec) return;
    try {
      dec.close();
    } catch {
      // already closed
    }
  }

  private onDecodedFrame(epoch: number, stamp: AvatarMediaStamp, picture: AvatarPicture): void {
    if (epoch !== this.socketEpoch || !this.wanted) {
      try {
        picture.close();
      } catch {
        // already closed
      }
      return;
    }
    if (!this.schedule.add(stamp, picture, this.deps.outputLatency?.() ?? 0)) return;
    this.pictureAt = this.deps.now();
    this.attempt = 0;
    this.armStallTimer();
  }

  private paintVisibleCanvases(picture: AvatarPicture): void {
    for (const kind of ["main", "pip"] as const) {
      const s = this.surfaces[kind];
      if (s.visible && s.canvas) {
        // Bars of a picture that is not square: the video's edge colour, else the poster's (the same portrait), else the
        // tile's own background (drawPictureAspectFit): the poster under the canvas never shows through them.
        drawPictureAspectFit(s.canvas, picture, s.win, this.videoBackdrop ?? this.poster.backdrop());
      }
    }
  }

  /** The decoded frame's real size: the page lays the picture out by it once known (a keyframe may change it). */
  private noteFrameSize(picture: AvatarPicture): void {
    const size = { width: picture.displayWidth, height: picture.displayHeight };
    if (!(size.width > 0 && size.height > 0) || sameSize(size, this.decoded)) return;
    this.decoded = size;
    this.deps.onChange();
  }

  /** Reads the video's edge colour at a run's first picture and then every AVATAR_BACKDROP_EVERY_MS (a tiny readback). */
  private readBackdrop(picture: AvatarPicture, now: number): void {
    if (this.backdropAt !== null && now - this.backdropAt < AVATAR_BACKDROP_EVERY_MS) return;
    this.backdropAt = now;
    const color = edgeColor(picture as unknown as CanvasImageSource);
    if (color && color !== this.videoBackdrop) {
      this.videoBackdrop = color;
      this.deps.onChange();
    }
  }

  private setShowing(on: boolean): void {
    if (this.showing === on) return;
    this.showing = on;
    if (this.fadeTimer !== undefined) {
      this.deps.clearTimer(this.fadeTimer);
      this.fadeTimer = undefined;
    }
    if (!on) {
      // The last picture fades out over the poster (or the orb) with the stage's opacity transition, then goes.
      this.fadeTimer = this.deps.setTimer(() => {
        this.fadeTimer = undefined;
        if (this.showing) return;
        clearCanvas(this.surfaces.main.canvas);
        clearCanvas(this.surfaces.pip.canvas);
      }, AVATAR_FADE_MS);
      this.cancelStallTimer();
    }
    this.deps.onChange();
  }

  private waitForView(): void {
    if (this.viewWait !== undefined) return;
    this.viewWait = this.deps.setTimer(() => {
      this.viewWait = undefined;
      this.viewWaited = true;
      this.syncSocket();
    }, AVATAR_VIEW_WAIT_MS);
  }

  /** Something was said, or a connection came or went: its wait for the page goes with it. */
  private stopViewWait(): void {
    if (this.viewWait !== undefined) {
      this.deps.clearTimer(this.viewWait);
      this.viewWait = undefined;
    }
    this.viewWaited = false;
  }

  private scheduleRetry(): void {
    if (!this.wanted || this.retryTimer !== undefined) return;
    // Stop retrying if the video socket repeatedly failed before opening (e.g. 404 avatar_not_found).
    if (!this.socketOpened && this.attempt >= AVATAR_RETRY_DELAYS_MS.length) return;
    const delay = AVATAR_RETRY_DELAYS_MS[Math.min(this.attempt, AVATAR_RETRY_DELAYS_MS.length - 1)]!;
    this.attempt++;
    this.retryTimer = this.deps.setTimer(() => {
      this.retryTimer = undefined;
      if (this.wanted && !this.socket) this.openSocket();
    }, delay);
  }

  private armStallTimer(): void {
    this.cancelStallTimer();
    this.stallTimer = this.deps.setTimer(() => {
      this.stallTimer = undefined;
      if (!this.showing) return;
      const now = this.deps.now();
      if (this.pictureAt === null || now - this.pictureAt > AVATAR_STALL_MS) {
        this.log(`[voice] avatar stall >${AVATAR_STALL_MS}ms`);
        this.setShowing(false);
      }
    }, AVATAR_STALL_MS + 40);
  }

  private activeWindow(): Window | null {
    if (this.surfaces.main.visible && this.surfaces.main.win) return this.surfaces.main.win;
    if (this.surfaces.pip.visible && this.surfaces.pip.win) return this.surfaces.pip.win;
    return null;
  }

  private ensureTickLoop(): void {
    const win = this.activeWindow();
    if (this.rafId !== null && this.rafWin === win) return;
    this.stopTickLoop();
    if (win && typeof win.requestAnimationFrame === "function") {
      this.rafWin = win;
      const step = () => {
        this.rafId = null;
        if (!this.wanted || !this.socket) return;
        this.tick();
        if (this.wanted && this.socket) {
          const nextWin = this.activeWindow();
          if (nextWin && typeof nextWin.requestAnimationFrame === "function") {
            this.rafWin = nextWin;
            this.rafId = nextWin.requestAnimationFrame(step);
          }
        }
      };
      this.rafId = win.requestAnimationFrame(step);
    } else {
      // Fallback for non-rAF environments (e.g. headless unit tests with fake timers).
      const step = () => {
        this.tickTimer = undefined;
        if (!this.wanted || !this.socket) return;
        this.tick();
        if (this.wanted && this.socket) {
          this.tickTimer = this.deps.setTimer(step, 33);
        }
      };
      this.tickTimer = this.deps.setTimer(step, 33);
    }
  }

  private stopTickLoop(): void {
    if (this.rafId !== null) {
      try {
        this.rafWin?.cancelAnimationFrame(this.rafId);
      } catch {
        // window already closed
      }
      this.rafId = null;
      this.rafWin = null;
    }
    if (this.tickTimer !== undefined) {
      this.deps.clearTimer(this.tickTimer);
      this.tickTimer = undefined;
    }
  }

  private cancelRetryTimer(): void {
    if (this.retryTimer !== undefined) {
      this.deps.clearTimer(this.retryTimer);
      this.retryTimer = undefined;
    }
  }

  private cancelStallTimer(): void {
    if (this.stallTimer !== undefined) {
      this.deps.clearTimer(this.stallTimer);
      this.stallTimer = undefined;
    }
  }

  private cancelClearTimer(): void {
    if (this.clearTimer !== undefined) {
      this.deps.clearTimer(this.clearTimer);
      this.clearTimer = undefined;
    }
  }

  private log(line: string): void {
    if (this.deps.log) this.deps.log(line);
    else console.info(line);
  }
}
