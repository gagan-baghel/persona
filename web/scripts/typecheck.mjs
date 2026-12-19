// node scripts/typecheck.mjs [--src-only] [--jobs N] [tsc options...]: the web type check (also the first step of the builds),
// one process per project of tsconfig.json (#24682; docs/web/web.md "Type-check and build memory"). The source project
// is built first (`tsc -b`, which writes the declarations the test groups read), then each test group is checked on its
// own (`tsc -p`, so an error in the source is reported once, not once per group). A separate process per project gives
// the source project's memory back before the tests start: one `tsc -b` over all five keeps much of its heap while it
// checks the groups (on 2026-12-07, 4,577 MB against 2,618 MB for the source project alone, Node 26 on macOS). Every
// step runs with heap.mjs's cap. Test groups run one at a time to limit peak memory unless --jobs or
// PERSONA_TYPECHECK_JOBS opts into more concurrent processes.
import { spawn } from "node:child_process";
import { once } from "node:events";
import { createRequire } from "node:module";
import path from "node:path";
import { createInterface } from "node:readline";
import { fileURLToPath } from "node:url";
import { nodeOptions } from "./heap.mjs";

const web = fileURLToPath(new URL("..", import.meta.url));
const require = createRequire(import.meta.url);

// plan builds the source project, then checks each test group unless --src-only was requested.
export function plan(extra = []) {
  const ts = require("typescript");
  const read = ts.readConfigFile(path.join(web, "tsconfig.json"), ts.sys.readFile);
  if (read.error) throw new Error(ts.flattenDiagnosticMessageText(read.error.messageText, "\n"));
  const refs = (read.config.references ?? []).map((r) => r.path.replace(/^\.\//, ""));
  const [source, ...groups] = refs;
  if (source !== "tsconfig.src.json" || groups.length === 0) {
    throw new Error(`tsconfig.json must list tsconfig.src.json first, then the test groups (it lists ${refs.join(", ") || "nothing"})`);
  }
  if (extra.includes("--src-only")) {
    return [["-b", source, ...extra.filter((arg) => arg !== "--src-only")]];
  }
  return [["-b", source, ...extra], ...groups.map((g) => ["-p", g, ...extra])];
}

function parseJobs(argv, env) {
  const extra = [];
  let value;
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === "--jobs") value = argv[++i] ?? "";
    else if (arg.startsWith("--jobs=")) value = arg.slice("--jobs=".length);
    else extra.push(arg);
  }
  const raw = value ?? env.PERSONA_TYPECHECK_JOBS ?? "1";
  const jobs = Number(raw);
  if (!/^\d+$/.test(raw) || !Number.isSafeInteger(jobs) || jobs < 1) {
    throw new Error(`${value === undefined ? "PERSONA_TYPECHECK_JOBS" : "--jobs"} must be a positive integer`);
  }
  return { jobs, extra };
}

export async function run(argv, environment = process.env, spawnProcess = spawn) {
  const { jobs, extra } = parseJobs(argv, environment);
  const steps = plan(extra);
  const tsc = require.resolve("typescript/bin/tsc");
  const env = { ...environment, NODE_OPTIONS: nodeOptions(environment.NODE_OPTIONS) };
  const workers = Math.min(jobs, steps.length - 1);

  async function check(args) {
    const parallel = workers > 1 && args[0] === "-p";
    const label = `[${args[1]}]`;
    if (parallel) console.error(`${label} starting`);
    try {
      const stdio = parallel ? ["ignore", "pipe", "pipe"] : "inherit";
      const child = spawnProcess(process.execPath, [tsc, ...args], { stdio, env, cwd: web });
      if (parallel) {
        createInterface({ input: child.stdout }).on("line", (line) => console.log(label, line));
        createInterface({ input: child.stderr }).on("line", (line) => console.error(label, line));
      }
      const [status, signal] = await once(child, "close");
      const code = signal ? 128 : (status ?? 1);
      if (parallel || code !== 0) console.error(label, signal ?? `exit ${code}`);
      return code;
    } catch (error) {
      console.error(`typecheck.mjs: tsc ${args.join(" ")}: ${error.message}`);
      return 127;
    }
  }

  // Always check every group. Keep the first failure in project order even when groups finish out of order.
  const codes = [await check(steps[0])];
  let next = 1;
  async function worker() {
    while (next < steps.length) {
      const index = next++;
      codes[index] = await check(steps[index]);
    }
  }
  await Promise.all(Array.from({ length: workers }, worker));
  return codes.find((code) => code !== 0) ?? 0;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  try {
    process.exitCode = await run(process.argv.slice(2));
  } catch (error) {
    console.error(`typecheck.mjs: ${error.message}`);
    process.exitCode = 1;
  }
}
