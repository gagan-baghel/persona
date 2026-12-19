import assert from "node:assert/strict";
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { EventEmitter } from "node:events";
import { join } from "node:path";
import { PassThrough, Writable } from "node:stream";
import { test } from "node:test";
import { DesktopMeetingTranscription, meetingTranscriptionHelperPath } from "../src/meeting-transcription.js";

class FakeChild extends EventEmitter {
  stdin = new PassThrough();
  stdout = new PassThrough();
  stderr = new PassThrough();
  killed = false;
  killedSignal: NodeJS.Signals | number | undefined;
  kill(signal?: NodeJS.Signals | number) {
    this.killed = true;
    this.killedSignal = signal;
    return true;
  }
  emitEvent(event: object) {
    this.stdout.write(JSON.stringify(event) + "\n");
  }
}

test("meeting helper streams ready, level, interim, line, pause/resume, stop and ended", () => {
  const child = new FakeChild();
  const events: object[] = [];
  const controller = new DesktopMeetingTranscription(
    e => events.push(e),
    "helper",
    () => child as unknown as ChildProcessWithoutNullStreams,
    () => true,
  );
  assert.equal(controller.start("zh-CN"), true);
  assert.equal(controller.start("zh-CN"), false);
  assert.equal(child.stdin.read()?.toString(), "begin zh-CN\n");

  child.emitEvent({ type: "ready" });
  child.emitEvent({ type: "level", rms: 0.45 });
  child.emitEvent({ type: "interim", start: 0.5, end: 1.8, text: "大家好" });
  child.emitEvent({ type: "line", start: 0.5, end: 2.4, text: "大家好，开始开会。" });

  controller.pause(true);
  assert.equal(child.stdin.read()?.toString(), "pause\n");
  controller.pause(false);
  assert.equal(child.stdin.read()?.toString(), "resume\n");

  controller.stop();
  assert.equal(child.stdin.read()?.toString(), "stop\n");
  child.emitEvent({ type: "line", start: 2.5, end: 4.1, text: "第一项议题。" });
  child.emitEvent({ type: "ended" });

  assert.deepEqual(events, [
    { type: "ready" },
    { type: "level", rms: 0.45 },
    { type: "interim", start: 0.5, end: 1.8, text: "大家好" },
    { type: "line", start: 0.5, end: 2.4, text: "大家好，开始开会。" },
    { type: "line", start: 2.5, end: 4.1, text: "第一项议题。" },
    { type: "ended" },
  ]);
  assert.equal(child.killed, true);
});

test("defaults locale to zh-CN and sanitizes newlines in begin command", () => {
  const child = new FakeChild();
  const controller = new DesktopMeetingTranscription(
    () => {},
    "helper",
    () => child as unknown as ChildProcessWithoutNullStreams,
    () => true,
  );
  assert.equal(controller.start(), true);
  assert.equal(child.stdin.read()?.toString(), "begin zh-CN\n");
  controller.cancel();

  const child2 = new FakeChild();
  const c2 = new DesktopMeetingTranscription(
    () => {},
    "helper",
    () => child2 as unknown as ChildProcessWithoutNullStreams,
    () => true,
  );
  assert.equal(c2.start("en-US\ncancel"), true);
  assert.equal(child2.stdin.read()?.toString(), "begin en-US cancel\n");
  c2.cancel();
});

test("cancel sends cancel, kills child, and silences later events; unsupported returns false", () => {
  const child = new FakeChild();
  const events: object[] = [];
  const controller = new DesktopMeetingTranscription(
    e => events.push(e),
    "helper",
    () => child as unknown as ChildProcessWithoutNullStreams,
    () => true,
  );
  controller.start("zh-CN");
  child.stdin.read();
  controller.cancel();
  assert.equal(child.stdin.read()?.toString(), "cancel\n");
  assert.equal(child.killed, true);
  assert.equal(child.killedSignal, "SIGKILL");
  child.emitEvent({ type: "line", start: 0, end: 1, text: "late" });
  child.emitEvent({ type: "ended" });
  assert.deepEqual(events, []);

  const missing = new DesktopMeetingTranscription(() => {}, "missing", undefined, () => false);
  assert.equal(missing.supported(), false);
  assert.equal(missing.start("zh-CN"), false);
});

test("packaged meeting helper resolves outside app.asar", () => {
  assert.equal(
    meetingTranscriptionHelperPath("/app/app.asar"),
    join("/app", "app.asar.unpacked", "dist", "native", "macos-meeting-transcribe"),
  );
});

test("forwards all supported error codes including model-unavailable and ignores malformed lines", () => {
  const child = new FakeChild();
  const events: object[] = [];
  const controller = new DesktopMeetingTranscription(
    e => events.push(e),
    "helper",
    () => child as unknown as ChildProcessWithoutNullStreams,
    () => true,
  );
  controller.start("zh-CN");
  child.stdout.write("not json\n");
  child.emitEvent({ type: "line", start: -1, end: 2, text: "bad start" });
  child.emitEvent({ type: "line", start: 5, end: 2, text: "bad end" });
  child.emitEvent({ type: "error", code: "unknown-code" });
  child.emitEvent({ type: "error", code: "model-unavailable", message: "zh-CN asset missing" });
  child.emit("exit", 0, null);
  assert.deepEqual(events, [{ type: "error", code: "model-unavailable", message: "zh-CN asset missing" }]);
});

test("exit drains buffered stdout final line and ended before synthesizing terminal event", async () => {
  const child = new FakeChild();
  const events: object[] = [];
  const controller = new DesktopMeetingTranscription(
    e => events.push(e),
    "helper",
    () => child as unknown as ChildProcessWithoutNullStreams,
    () => true,
  );
  controller.start("zh-CN");
  child.emit("exit", 0, null);
  child.emitEvent({ type: "line", start: 1, end: 3, text: "最后一句。" });
  child.emitEvent({ type: "ended" });
  child.stdout.end();
  await new Promise(resolve => setTimeout(resolve, 20));
  assert.deepEqual(events, [
    { type: "line", start: 1, end: 3, text: "最后一句。" },
    { type: "ended" },
  ]);

  const crashChild = new FakeChild();
  const crashEvents: object[] = [];
  const crashController = new DesktopMeetingTranscription(
    e => crashEvents.push(e),
    "helper",
    () => crashChild as unknown as ChildProcessWithoutNullStreams,
    () => true,
  );
  crashController.start("zh-CN");
  crashChild.emit("exit", 1, null);
  crashChild.stdout.end();
  await new Promise(resolve => setTimeout(resolve, 20));
  assert.deepEqual(crashEvents, [{ type: "error", code: "failed" }]);
});

test("stop absorbs broken stdin and enforces timeout fallback", async () => {
  const brokenChild = new FakeChild();
  brokenChild.stdin = new Writable({
    write(_chunk, _encoding, callback) {
      callback(Object.assign(new Error("write EPIPE"), { code: "EPIPE" }));
    },
  }) as unknown as PassThrough;
  const controller = new DesktopMeetingTranscription(
    () => {},
    "helper",
    () => brokenChild as unknown as ChildProcessWithoutNullStreams,
    () => true,
  );
  controller.start("zh-CN");
  assert.doesNotThrow(() => controller.stop());
  controller.cancel();

  const slowChild = new FakeChild();
  const events: object[] = [];
  const slowController = new DesktopMeetingTranscription(
    e => events.push(e),
    "helper",
    () => slowChild as unknown as ChildProcessWithoutNullStreams,
    () => true,
  );
  slowController.start("zh-CN");
  slowController.stop();
  await new Promise(resolve => setTimeout(resolve, 3100));
  assert.deepEqual(events.at(-1), { type: "ended" });
  assert.equal(slowChild.killed, true);
  assert.equal(slowChild.killedSignal, "SIGKILL");
});

test("terminal events clear active child before invoking send so restarts and throwing listeners do not wedge", () => {
  const children: FakeChild[] = [];
  let restarted = false;
  const controller = new DesktopMeetingTranscription(
    event => {
      if (event.type === "ended" && children.length === 1) {
        restarted = controller.start("zh-CN");
      }
    },
    "helper",
    () => {
      const child = new FakeChild();
      children.push(child);
      return child as unknown as ChildProcessWithoutNullStreams;
    },
    () => true,
  );
  assert.equal(controller.start("zh-CN"), true);
  children[0]!.emitEvent({ type: "ended" });
  assert.equal(restarted, true);
  assert.equal(children.length, 2);
  controller.cancel();
});
