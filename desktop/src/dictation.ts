import { accessSync, constants } from "node:fs";
import { spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import { join } from "node:path";
import { createInterface } from "node:readline";
import type { DesktopDictationEvent } from "../../spec/desktop-bridge.js";

const EXIT_DRAIN_MS = 200;

export class DesktopDictation {
  private child: ChildProcessWithoutNullStreams | undefined;
  private timer: ReturnType<typeof setTimeout> | undefined;
  private disposeChild: (() => void) | undefined;
  private latest = "";
  constructor(private readonly send: (event: DesktopDictationEvent) => void, private readonly helper: string,
    private readonly launch: (path: string, args: string[]) => ChildProcessWithoutNullStreams = (path, args) => spawn(path, args, { stdio: "pipe" }),
    private readonly canRun: () => boolean = () => {
      if (process.platform !== "darwin") return false;
      try { accessSync(helper, constants.X_OK); return true; } catch { return false; }
    }) {}
  supported(): boolean { return this.canRun(); }
  start(lang?: string): boolean {
    if (this.child || !this.supported()) return false;
    this.latest = "";
    let child: ChildProcessWithoutNullStreams;
    try { child = this.launch(this.helper, lang ? ["--lang", lang.slice(0, 80)] : []); }
    catch { return false; }
    this.child = child;
    child.stdin.on("error", () => {});
    child.stdout.on("error", () => {});
    child.stderr.on("error", () => {});
    child.stderr.resume();
    let exited = false;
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
      const text = this.latest;
      this.clear(child);
      this.send({ type: "done", text });
    };
    rl.on("line", line => {
      if (this.child !== child || line.length > 100_000) return;
      let event: DesktopDictationEvent;
      try { event = JSON.parse(line) as DesktopDictationEvent; } catch { return; }
      if (!event || typeof event !== "object") return;
      if (event.type === "transcript" && typeof event.text === "string" && typeof event.final === "boolean") this.latest = event.text;
      else if (event.type === "done" && typeof event.text === "string") this.latest = event.text;
      else if (event.type === "level" && (typeof event.rms !== "number" || !Number.isFinite(event.rms))) return;
      else if (event.type === "error" && !["not-allowed", "speech-denied", "audio-capture", "unavailable", "failed"].includes(event.code)) return;
      else if (!["ready", "level", "transcript", "done", "error"].includes(event.type)) return;
      if (event.type === "transcript" && (typeof event.text !== "string" || typeof event.final !== "boolean")) return;
      if (event.type === "done" && typeof event.text !== "string") return;
      if (event.type === "done" || event.type === "error") {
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
    child.on("close", () => {
      if (this.child !== child) return;
      exited = true;
      finishOnExit();
    });
    child.on("exit", () => {
      if (this.child !== child) return;
      exited = true;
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
    return true;
  }
  stop(): void {
    const child = this.child;
    if (!child || this.timer) return;
    if (!child.stdin.destroyed && !child.stdin.writableEnded) {
      try { child.stdin.write("stop\n", () => {}); } catch {}
    }
    this.timer = setTimeout(() => {
      if (this.child !== child) return;
      const text = this.latest;
      this.clear(child);
      child.kill("SIGKILL");
      this.send({ type: "done", text });
    }, 1800);
  }
  cancel(): void {
    const child = this.child;
    if (!child) return;
    this.clear(child);
    child.kill("SIGKILL");
  }
  private clear(child: ChildProcessWithoutNullStreams): void {
    if (this.child !== child) return;
    this.child = undefined;
    if (this.timer) clearTimeout(this.timer);
    this.timer = undefined;
    const dispose = this.disposeChild;
    this.disposeChild = undefined;
    dispose?.();
  }
}
export function dictationHelperPath(appPath: string): string {
  return join(appPath.replace(/app\.asar$/, "app.asar.unpacked"), "dist", "native", "macos-dictation");
}
