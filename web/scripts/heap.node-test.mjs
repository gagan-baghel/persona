import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { HEAP_MB, cmdLine, nodeOptions } from "./heap.mjs";

const launcher = fileURLToPath(new URL("./heap.mjs", import.meta.url));
const probe = ["-e", "console.log(require('v8').getHeapStatistics().heap_size_limit / 1048576)"];

function heapLimitMB(nodeOptionsValue) {
  const env = { ...process.env };
  if (nodeOptionsValue === undefined) delete env.NODE_OPTIONS;
  else env.NODE_OPTIONS = nodeOptionsValue;
  const r = spawnSync(process.execPath, [launcher, process.execPath, ...probe], { env, encoding: "utf8" });
  assert.equal(r.status, 0, r.stderr);
  return Number(r.stdout.trim());
}

test("the cap is added to NODE_OPTIONS, keeping the options already there", () => {
  assert.equal(nodeOptions(""), `--max-old-space-size=${HEAP_MB}`);
  assert.equal(nodeOptions("  --enable-source-maps "), `--enable-source-maps --max-old-space-size=${HEAP_MB}`);
});

test("a cap already in NODE_OPTIONS wins", () => {
  for (const value of ["--max-old-space-size=2048", "--enable-source-maps --max-old-space-size 12288"]) {
    assert.equal(nodeOptions(value), value);
  }
  assert.equal(nodeOptions("--max-old-space-size-x=1"), `--max-old-space-size-x=1 --max-old-space-size=${HEAP_MB}`);
});

test("the command runs with the cap and its exit status passes through", () => {
  // V8 reports the old-space cap plus the young generation, so compare from below.
  assert.ok(heapLimitMB(undefined) >= HEAP_MB, "the default cap reaches the child");
  const own = heapLimitMB("--max-old-space-size=3072");
  assert.ok(own >= 3072 && own < HEAP_MB, `NODE_OPTIONS's own cap wins (${own} MB)`);
  const r = spawnSync(process.execPath, [launcher, process.execPath, "-e", "process.exit(3)"], { encoding: "utf8" });
  assert.equal(r.status, 3);
  assert.equal(spawnSync(process.execPath, [launcher], { encoding: "utf8" }).status, 2);
});

// Arguments that cmd.exe or the C runtime would split, unquote or expand unless each is quoted and escaped (#32435).
const awkward = ["a b", "", '"quoted"', 'a"b', 'a\\"b', "trail\\", "C:\\Program Files\\x\\", 'a"&b', '\\"&echo injected',
  "a|b", "<in>", "^", "%PATH%", "!PATH!", "(x86)", ";,=", "*?", "--flag=a b", "\u4e2d\u6587 \u00fc"];

test("arguments with spaces, quotes and metacharacters pass through unchanged", () => {
  const echo = "process.stdout.write(JSON.stringify(process.argv.slice(1)))";
  const r = spawnSync(process.execPath, [launcher, process.execPath, "-e", echo, "--", ...awkward], { encoding: "utf8" });
  assert.equal(r.status, 0, r.stderr);
  assert.deepEqual(JSON.parse(r.stdout), awkward);
  assert.doesNotMatch(r.stderr, /DEP0190/);
  assert.equal(spawnSync(process.execPath, [launcher, "heap-test-no-such-command"], { encoding: "utf8" }).status, 127);
});

test("a batch file's command line quotes its path and escapes every metacharacter of the arguments twice", () => {
  assert.equal(cmdLine("C:\\a=b %OS%\\x.cmd", ["a b", 'q"&']), '"C:\\a=b "^%"OS"^%"\\x.cmd" ^^^"a^^^ b^^^" ^^^"q\\^^^"^^^&^^^"');
});

// npm's cmd-shim: what node_modules/.bin/vite.cmd and tsc.cmd hold, pointing at echo.js instead.
const shim = [
  "@ECHO off", "GOTO start", ":find_dp0", "SET dp0=%~dp0", "EXIT /b", ":start", "SETLOCAL", "CALL :find_dp0", "",
  'IF EXIST "%dp0%\\node.exe" (', '  SET "_prog=%dp0%\\node.exe"', ") ELSE (", '  SET "_prog=node"',
  "  SET PATHEXT=%PATHEXT:;.JS;=;%", ")", "",
  'endLocal & goto #_undefined_# 2>NUL || title %COMSPEC% & "%_prog%"  "%dp0%\\..\\..\\echo.js" %*', "",
].join("\r\n");

test("an npm .cmd shim on PATH runs with every argument unchanged", { skip: process.platform !== "win32" && "Windows only" }, () => {
  // A project under a directory whose name has a space, parentheses, an = and a defined %variable%. (Not an & or a ^:
  // npm's shim itself cannot run from there, its `SET dp0=%~dp0` is not quoted.)
  const root = mkdtempSync(path.join(tmpdir(), "heap (x86) a=b %OS% "));
  try {
    const bin = path.join(root, "node_modules", ".bin");
    mkdirSync(bin, { recursive: true });
    writeFileSync(path.join(root, "echo.js"), "process.stdout.write(JSON.stringify(process.argv.slice(2)));\nprocess.exitCode = 3;\n");
    writeFileSync(path.join(bin, "echoargs.cmd"), shim);
    const env = { ...process.env };
    const key = Object.keys(env).find((k) => k.toUpperCase() === "PATH") ?? "PATH";
    env[key] = `${bin};${env[key] ?? ""}`;
    const r = spawnSync(process.execPath, [launcher, "echoargs", ...awkward], { env, encoding: "utf8" });
    assert.equal(r.status, 3, r.stderr);
    assert.deepEqual(JSON.parse(r.stdout), awkward);
    assert.doesNotMatch(r.stderr, /DEP0190/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("typecheck and every tsc and vite step of the builds go through the launcher", () => {
  const scripts = JSON.parse(readFileSync(new URL("../package.json", import.meta.url), "utf8")).scripts;
  // typecheck.mjs runs each project of the type check with the launcher's cap (typecheck.node-test.mjs)
  assert.equal(scripts.typecheck, "node scripts/typecheck.mjs");
  for (const name of ["build", "build:development"]) {
    const steps = scripts[name].split("&&").map((s) => s.trim());
    for (const step of steps.filter((s) => /^(tsc|vite)\b/.test(s) || s.includes("heap.mjs"))) {
      assert.match(step, /^node scripts\/heap\.mjs (tsc|vite) /, `${name}: ${step}`);
    }
    const typecheck = name === "build:development" ? `${scripts.typecheck} --src-only` : scripts.typecheck;
    assert.equal(steps[0], typecheck, `${name} type-checks first`);
    assert.doesNotMatch(scripts[name], /NODE_OPTIONS|max-old-space-size/, `${name} sets no cap of its own`);
  }
});
