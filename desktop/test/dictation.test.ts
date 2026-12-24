import { spawnSync } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import assert from "node:assert/strict";
import { PassThrough, Writable } from "node:stream";
import { EventEmitter } from "node:events";
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { DesktopDictation, dictationHelperPath } from "../src/dictation.js";

class FakeChild extends EventEmitter {
  stdin = new PassThrough(); stdout = new PassThrough(); stderr = new PassThrough(); killed = false;
  kill() { this.killed = true; return true; }
  emitEvent(event: object) { this.stdout.write(JSON.stringify(event) + "\n"); }
}
test("helper events, exclusivity, stop and cleanup", () => {
  const child = new FakeChild(), events: object[] = [];
  const controller = new DesktopDictation(e => events.push(e), "helper", () => child as unknown as ChildProcessWithoutNullStreams, () => true);
  assert.equal(controller.start("en-US"), true);
  assert.equal(controller.start(), false);
  child.emitEvent({ type: "ready" }); child.emitEvent({ type: "level", rms: 0.4 });
  child.emitEvent({ type: "transcript", text: "hello", final: false });
  controller.stop(); assert.equal(child.stdin.read()?.toString(), "stop\n");
  child.emitEvent({ type: "done", text: "hello" });
  assert.deepEqual(events.map(e => (e as { type: string }).type), ["ready", "level", "transcript", "done"]);
  assert.equal(child.killed, true);
});
test("cancellation silences later events and unavailable helpers stay hidden", () => {
  const child = new FakeChild(), events: object[] = [];
  const controller = new DesktopDictation(e => events.push(e), "helper", () => child as unknown as ChildProcessWithoutNullStreams, () => true);
  controller.start(); controller.cancel(); child.emitEvent({ type: "done", text: "late" });
  assert.equal(child.killed, true); assert.deepEqual(events, []);
  assert.equal(new DesktopDictation(() => {}, "missing", undefined, () => false).start(), false);
});
test("packaged helpers live outside asar", () => {
  assert.equal(dictationHelperPath("/app/app.asar"), join("/app", "app.asar.unpacked", "dist", "native", "macos-dictation"));
});
test("timeout retains the latest interim text and kills the helper", async () => {
  const child = new FakeChild(), events: object[] = [];
  const controller = new DesktopDictation(e => events.push(e), "helper", () => child as unknown as ChildProcessWithoutNullStreams, () => true);
  controller.start(); child.emitEvent({ type: "transcript", text: "unfinished", final: false }); controller.stop();
  await new Promise(resolve => setTimeout(resolve, 1900));
  assert.deepEqual(events.at(-1), { type: "done", text: "unfinished" }); assert.equal(child.killed, true);
});
test("helper errors are forwarded once", () => {
  const child = new FakeChild(), events: object[] = [];
  const controller = new DesktopDictation(e => events.push(e), "helper", () => child as unknown as ChildProcessWithoutNullStreams, () => true);
  controller.start(); child.emitEvent({ type: "error", code: "speech-denied" }); child.emit("exit");
  assert.deepEqual(events, [{ type: "error", code: "speech-denied" }]);
});
test("exit waits for buffered final stdout done and error lines before synthesizing done", async () => {
  const doneChild = new FakeChild(), doneEvents: object[] = [];
  const doneController = new DesktopDictation(e => doneEvents.push(e), "helper", () => doneChild as unknown as ChildProcessWithoutNullStreams, () => true);
  doneController.start();
  doneChild.emitEvent({ type: "transcript", text: "draft", final: false });
  doneChild.emit("exit", 0, null);
  doneChild.emitEvent({ type: "done", text: "final words" });
  doneChild.stdout.end();
  await new Promise(resolve => setTimeout(resolve, 20));
  assert.deepEqual(doneEvents, [
    { type: "transcript", text: "draft", final: false },
    { type: "done", text: "final words" },
  ]);

  const errChild = new FakeChild(), errEvents: object[] = [];
  const errController = new DesktopDictation(e => errEvents.push(e), "helper", () => errChild as unknown as ChildProcessWithoutNullStreams, () => true);
  errController.start();
  errChild.emit("exit", 1, null);
  errChild.emitEvent({ type: "error", code: "not-allowed" });
  errChild.stdout.end();
  await new Promise(resolve => setTimeout(resolve, 20));
  assert.deepEqual(errEvents, [{ type: "error", code: "not-allowed" }]);

  const silentChild = new FakeChild(), silentEvents: object[] = [];
  const silentController = new DesktopDictation(e => silentEvents.push(e), "helper", () => silentChild as unknown as ChildProcessWithoutNullStreams, () => true);
  silentController.start();
  silentChild.emitEvent({ type: "transcript", text: "kept", final: false });
  silentChild.emit("exit", 0, null);
  await new Promise(resolve => setTimeout(resolve, 260));
  assert.deepEqual(silentEvents, [
    { type: "transcript", text: "kept", final: false },
    { type: "done", text: "kept" },
  ]);
});
test("stop absorbs broken or destroyed child stdin without unhandled stream errors", () => {
  const brokenChild = new FakeChild(), events: object[] = [];
  brokenChild.stdin = new Writable({
    write(_chunk, _encoding, callback) {
      callback(Object.assign(new Error("write EPIPE"), { code: "EPIPE" }));
    },
  }) as unknown as PassThrough;
  const controller = new DesktopDictation(e => events.push(e), "helper", () => brokenChild as unknown as ChildProcessWithoutNullStreams, () => true);
  controller.start();
  assert.doesNotThrow(() => controller.stop());
  controller.cancel();

  const closedChild = new FakeChild();
  const second = new DesktopDictation(() => {}, "helper", () => closedChild as unknown as ChildProcessWithoutNullStreams, () => true);
  second.start();
  closedChild.stdin.destroy();
  assert.doesNotThrow(() => second.stop());
  second.cancel();
});
test("terminal events clear the active child before invoking send so restarts and throwing listeners cannot wedge dictation", () => {
  const children: FakeChild[] = [];
  let restarted = false;
  const controller = new DesktopDictation(
    event => {
      if (event.type === "done" && children.length === 1) {
        restarted = controller.start();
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
  assert.equal(controller.start(), true);
  children[0]!.emitEvent({ type: "done", text: "first" });
  assert.equal(restarted, true, "done listener must be able to synchronously restart dictation");
  assert.equal(children[0]!.killed, true);
  assert.equal(children.length, 2);
  controller.cancel();

  let failSend = true;
  const throwingChildren: FakeChild[] = [];
  const resilient = new DesktopDictation(
    () => { if (failSend) throw new Error("renderer gone"); },
    "helper",
    () => {
      const child = new FakeChild();
      throwingChildren.push(child);
      return child as unknown as ChildProcessWithoutNullStreams;
    },
    () => true,
  );
  assert.equal(resilient.start(), true);
  assert.throws(() => throwingChildren[0]!.emitEvent({ type: "error", code: "failed" }), /renderer gone/);
  assert.equal(throwingChildren[0]!.killed, true);
  failSend = false;
  assert.equal(resilient.start(), true, "a throwing terminal listener must not wedge dictation");
  resilient.cancel();
});

const hasSwift = process.platform === "darwin" && spawnSync("xcrun", ["--find", "swiftc"], { stdio: "ignore" }).status === 0;

// Stands in for a Mac without a microphone: CoreAudio answers that there is no default input device.
const NO_INPUT_DEVICE = `
#include <CoreAudio/CoreAudio.h>
static OSStatus get(AudioObjectID object, const AudioObjectPropertyAddress *address, UInt32 qualifierSize,
                    const void *qualifier, UInt32 *size, void *data) {
  if (address->mSelector == kAudioHardwarePropertyDefaultInputDevice) {
    *(AudioDeviceID *)data = kAudioObjectUnknown;
    return noErr;
  }
  return AudioObjectGetPropertyData(object, address, qualifierSize, qualifier, size, data);
}
__attribute__((used, section("__DATA,__interpose"))) static const void *interpose[] = { get, AudioObjectGetPropertyData };
`;

test("the native helper reports audio-capture on a Mac without a microphone", { skip: !hasSwift }, () => {
  const dir = mkdtempSync(join(tmpdir(), "persona-dictation-helper-"));
  try {
    const helper = join(dir, "helper"), stub = join(dir, "no-input.c"), library = join(dir, "no-input.dylib");
    writeFileSync(stub, NO_INPUT_DEVICE);
    for (const args of [
      ["swiftc", "-Onone", join(import.meta.dirname, "..", "..", "native", "macos-dictation.swift"), "-o", helper],
      ["clang", "-dynamiclib", "-framework", "CoreAudio", stub, "-o", library],
    ]) {
      const build = spawnSync("xcrun", args, { encoding: "utf8" });
      assert.equal(build.status, 0, build.stderr);
    }
    const result = spawnSync(helper, [], { encoding: "utf8", timeout: 20_000, stdio: ["pipe", "pipe", "pipe"], env: { ...process.env, DYLD_INSERT_LIBRARIES: library } });
    const events = result.stdout.trim().split("\n").filter(Boolean).map(line => JSON.parse(line) as object);
    assert.deepEqual({ status: result.status, signal: result.signal, events },
      { status: 0, signal: null, events: [{ type: "error", code: "audio-capture" }] });
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
