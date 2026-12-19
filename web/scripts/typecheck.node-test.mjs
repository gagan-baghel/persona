import assert from "node:assert/strict";
import { EventEmitter } from "node:events";
import { readFileSync } from "node:fs";
import { PassThrough } from "node:stream";
import { test } from "node:test";
import { setImmediate } from "node:timers/promises";
import { HEAP_MB } from "./heap.mjs";
import { plan, run } from "./typecheck.mjs";

test("the source project is built first, then every test group is checked in a process of its own", () => {
  const steps = plan();
  assert.deepEqual(steps[0], ["-b", "tsconfig.src.json"]);
  const groups = steps.slice(1);
  assert.ok(groups.length > 1);
  for (const step of groups) assert.match(step.join(" "), /^-p tsconfig\.tests-[a-z]+\.json$/);
  const refs = JSON.parse(readFileSync(new URL("../tsconfig.json", import.meta.url), "utf8").replace(/^\s*\/\/.*$/gm, "")).references;
  assert.deepEqual(steps.map((s) => s[1]), refs.map((r) => r.path.replace(/^\.\//, "")));
});

test("options given to the check reach every step", () => {
  for (const step of plan(["--extendedDiagnostics"])) assert.equal(step.at(-1), "--extendedDiagnostics");
});

test("--src-only builds just the source project and forwards only tsc options", () => {
  assert.deepEqual(plan(["--src-only"]), [["-b", "tsconfig.src.json"]]);
  assert.deepEqual(plan(["--extendedDiagnostics", "--src-only"]), [["-b", "tsconfig.src.json", "--extendedDiagnostics"]]);
});

// Control when each child finishes so the checks never depend on a compiler run or a timing threshold.
function start(t, argv, env = {}) {
  const calls = [];
  const stdout = [];
  const stderr = [];
  t.mock.method(console, "log", (...args) => stdout.push(args.join(" ")));
  t.mock.method(console, "error", (...args) => stderr.push(args.join(" ")));
  const status = run(argv, env, (file, [tsc, ...args], options) => {
    const child = new EventEmitter();
    child.stdout = new PassThrough();
    child.stderr = new PassThrough();
    calls.push({ file, tsc, args, options, child });
    return child;
  });
  async function finish(index, code = 0, signal = null) {
    const { child } = calls[index];
    child.stdout.end();
    child.stderr.end();
    child.emit("close", code, signal);
    await setImmediate();
  }
  return { calls, status, finish, stdout, stderr };
}

test("the default runs one project at a time with the heap cap and checks every group after a source failure", async (t) => {
  const steps = plan();
  const { calls, status, finish } = start(t, []);
  for (const [index, step] of steps.entries()) {
    assert.equal(calls.length, index + 1);
    assert.equal(calls[index].file, process.execPath);
    assert.match(calls[index].tsc, /typescript[\\/]bin[\\/]tsc$/);
    assert.equal(calls[index].options.stdio, "inherit");
    assert.deepEqual(calls[index].args, step);
    assert.equal(calls[index].options.env.NODE_OPTIONS, `--max-old-space-size=${HEAP_MB}`);
    await finish(index, index === 0 ? 2 : 3);
  }
  assert.equal(await status, 2);
});

test("--jobs overrides the environment, waits for source and fills each free slot up to the limit", async (t) => {
  const steps = plan(["--pretty", "false"]);
  const cap = "--max-old-space-size=2048";
  const { calls, status, finish, stdout, stderr } = start(t, ["--pretty", "false", "--jobs", "2"], {
    PERSONA_TYPECHECK_JOBS: "1",
    NODE_OPTIONS: cap,
  });
  await setImmediate();
  assert.equal(calls.length, 1);
  await finish(0);
  assert.equal(calls.length, 3);
  calls[1].child.stdout.write("one\ntwo\n");
  calls[2].child.stderr.write("diagnostic\n");
  assert.deepEqual(stdout, [`[${steps[1][1]}] one`, `[${steps[1][1]}] two`]);
  assert.ok(stderr.includes(`[${steps[2][1]}] diagnostic`));
  // The first group fails last. Its exit code must still win.
  for (let i = 2; i < steps.length; i++) {
    assert.equal(calls.length, i + 1);
    await finish(i, i === 2 ? 9 : 0);
  }
  await finish(1, 4);
  assert.equal(await status, 4);
  assert.deepEqual(calls.map((call) => call.args), steps);
  for (const call of calls) assert.equal(call.options.env.NODE_OPTIONS, cap);
});

test("the environment can run all groups together after the source finishes", async (t) => {
  const steps = plan();
  const { calls, status, finish } = start(t, [], { PERSONA_TYPECHECK_JOBS: "100" });
  assert.equal(calls.length, 1);
  await finish(0);
  assert.equal(calls.length, steps.length);
  for (let i = 1; i < steps.length; i++) await finish(i);
  assert.equal(await status, 0);
});

test("--jobs=N with --src-only forwards only the compiler options and preserves signal failures", async (t) => {
  const { calls, status, finish } = start(t, ["--jobs=3", "--src-only", "--extendedDiagnostics"]);
  await finish(0, null, "SIGTERM");
  assert.equal(await status, 128);
  assert.deepEqual(calls.map((call) => call.args), [["-b", "tsconfig.src.json", "--extendedDiagnostics"]]);
});

test("a failed launch identifies the project and still runs the remaining groups", async (t) => {
  const steps = plan();
  const { calls, status, finish, stderr } = start(t, ["--jobs=2"]);
  await finish(0);
  assert.equal(calls.length, 3);
  calls[1].child.emit("error", new Error("launch failed"));
  await setImmediate();
  for (let i = 2; i < steps.length; i++) await finish(i);
  assert.equal(await status, 127);
  assert.ok(stderr.some((line) => line.includes(steps[1][1]) && line.includes("launch failed")));
});

test("missing and invalid job counts fail before starting tsc", async () => {
  const unexpected = () => assert.fail("unexpected tsc launch");
  for (const argv of [["--jobs"], ["--jobs", "--src-only"], ["--jobs="], ["--jobs=0"], ["--jobs", "-1"], ["--jobs=1.5"], ["--jobs=2x"]]) {
    await assert.rejects(run(argv, { PERSONA_TYPECHECK_JOBS: "2" }, unexpected), /--jobs must be a positive integer/);
  }
  await assert.rejects(run([], { PERSONA_TYPECHECK_JOBS: "0" }, unexpected), /PERSONA_TYPECHECK_JOBS must be a positive integer/);
});
