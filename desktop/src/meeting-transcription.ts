import { accessSync, constants } from "node:fs";
import { spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import { join } from "node:path";
import { createInterface } from "node:readline";
import type { DesktopMeetingTranscriptionErrorCode, DesktopMeetingTranscriptionEvent } from "../../spec/desktop-bridge.js";

const EXIT_DRAIN_MS = 200;
const STOP_TIMEOUT_MS = 3000;
const VALID_ERRORS = new Set<DesktopMeetingTranscriptionErrorCode>([
  "not-allowed",
  "speech-denied",
  "audio-capture",
  "model-unavailable",
  "unavailable",
  "failed",
]);

function sanitizeLang(lang?: string): string {
  const cleaned = (lang ?? "").replace(/[\r\n\t]+/g, " ").trim().slice(0, 80);
  return cleaned || "zh-CN";
}

function parseEvent(raw: string): DesktopMeetingTranscriptionEvent | null {
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return null;
  }
  if (!parsed || typeof parsed !== "object") return null;
  const e = parsed as Record<string, unknown>;
  switch (e.type) {
    case "ready":
      return { type: "ready" };
    case "ended":
      return { type: "ended" };
    case "level":
      if (typeof e.rms !== "number" || !Number.isFinite(e.rms)) return null;
      return { type: "level", rms: Math.max(0, Math.min(1, e.rms)) };
    case "interim":
    case "line":
      if (typeof e.text !== "string") return null;
      if (typeof e.start !== "number" || !Number.isFinite(e.start) || e.start < 0) return null;
      if (typeof e.end !== "number" || !Number.isFinite(e.end) || e.end < e.start) return null;
      return { type: e.type, start: e.start, end: e.end, text: e.text };
    case "error": {
      if (typeof e.code !== "string" || !VALID_ERRORS.has(e.code as DesktopMeetingTranscriptionErrorCode)) return null;
      const message = typeof e.message === "string" && e.message.length > 0 ? e.message.slice(0, 500) : undefined;
      return message
        ? { type: "error", code: e.code as DesktopMeetingTranscriptionErrorCode, message }
        : { type: "error", code: e.code as DesktopMeetingTranscriptionErrorCode };
    }
    default:
      return null;
  }
}

/** Manages the macOS on-device meeting transcription helper child process and its stdio JSON-lines protocol. */
export class DesktopMeetingTranscription {
  private child: ChildProcessWithoutNullStreams | undefined;
  private stopTimer: ReturnType<typeof setTimeout> | undefined;
  private disposeChild: (() => void) | undefined;
  private stopping = false;

  constructor(
    private readonly send: (event: DesktopMeetingTranscriptionEvent) => void,
    private readonly helper: string,
    private readonly launch: (path: string, args: string[]) => ChildProcessWithoutNullStreams = (path, args) =>
      spawn(path, args, { stdio: "pipe" }),
    private readonly canRun: () => boolean = () => {
      if (process.platform !== "darwin") return false;
      try {
        accessSync(helper, constants.X_OK);
        return true;
      } catch {
        return false;
      }
    },
  ) {}

  supported(): boolean {
    return this.canRun();
  }

  start(lang?: string): boolean {
    if (this.child || !this.supported()) return false;
    this.stopping = false;
    let child: ChildProcessWithoutNullStreams;
    try {
      child = this.launch(this.helper, []);
    } catch {
      return false;
    }
    this.child = child;
    child.stdin.on("error", () => {});
    child.stdout.on("error", () => {});
    child.stderr.on("error", () => {});
    child.stderr.resume();

    let exited = false;
    let exitCode: number | null = null;
    let stdoutClosed = false;
    let drainTimer: ReturnType<typeof setTimeout> | undefined;
    const rl = createInterface({ input: child.stdout });

    this.disposeChild = () => {
      if (drainTimer) {
        clearTimeout(drainTimer);
        drainTimer = undefined;
      }
      rl.close();
    };

    const finishOnExit = () => {
      if (this.child !== child) return;
      const wasStopping = this.stopping;
      this.clear(child);
      if (wasStopping || exitCode === 0) {
        this.send({ type: "ended" });
      } else {
        this.send({ type: "error", code: "failed" });
      }
    };

    rl.on("line", line => {
      if (this.child !== child || line.length > 200_000) return;
      const event = parseEvent(line);
      if (!event) return;
      if (event.type === "ended" || event.type === "error") {
        this.clear(child);
        child.kill();
        this.send(event);
        return;
      }
      this.send(event);
    });

    rl.on("close", () => {
      stdoutClosed = true;
      if (exited) finishOnExit();
    });

    child.on("error", () => {
      if (this.child !== child) return;
      this.clear(child);
      this.send({ type: "error", code: "failed" });
    });

    child.on("close", code => {
      if (this.child !== child) return;
      exited = true;
      if (exitCode === null) exitCode = code;
      finishOnExit();
    });

    child.on("exit", code => {
      if (this.child !== child) return;
      exited = true;
      exitCode = code;
      if (stdoutClosed) {
        finishOnExit();
        return;
      }
      if (!drainTimer) {
        drainTimer = setTimeout(() => {
          drainTimer = undefined;
          finishOnExit();
        }, EXIT_DRAIN_MS);
        drainTimer.unref?.();
      }
    });

    this.writeLine(child, `begin ${sanitizeLang(lang)}`);
    return true;
  }

  pause(paused: boolean): void {
    const child = this.child;
    if (!child || this.stopping) return;
    this.writeLine(child, paused ? "pause" : "resume");
  }

  stop(): void {
    const child = this.child;
    if (!child || this.stopTimer) return;
    this.stopping = true;
    this.writeLine(child, "stop");
    this.stopTimer = setTimeout(() => {
      if (this.child !== child) return;
      this.clear(child);
      child.kill("SIGKILL");
      this.send({ type: "ended" });
    }, STOP_TIMEOUT_MS);
  }

  cancel(): void {
    const child = this.child;
    if (!child) return;
    this.writeLine(child, "cancel");
    this.clear(child);
    child.kill("SIGKILL");
  }

  private writeLine(child: ChildProcessWithoutNullStreams, command: string): void {
    if (!child.stdin.destroyed && !child.stdin.writableEnded) {
      try {
        child.stdin.write(`${command}\n`, () => {});
      } catch {
        // Ignore broken pipe; exit handler cleans up.
      }
    }
  }

  private clear(child: ChildProcessWithoutNullStreams): void {
    if (this.child !== child) return;
    this.child = undefined;
    this.stopping = false;
    if (this.stopTimer) clearTimeout(this.stopTimer);
    this.stopTimer = undefined;
    const dispose = this.disposeChild;
    this.disposeChild = undefined;
    dispose?.();
  }
}

export function meetingTranscriptionHelperPath(appPath: string): string {
  return join(appPath.replace(/app\.asar$/, "app.asar.unpacked"), "dist", "native", "macos-meeting-transcribe");
}
