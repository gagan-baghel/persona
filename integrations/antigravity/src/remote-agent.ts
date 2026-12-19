// Antigravity remote agents (`agy --remote-agent`): conversations that run in a hosted remote project instead of on this
// computer. A remote agent runs as its own companion instance (its own runtime id, launcher and session prefix) that
// declares caps.remote_agent, so the node gives it the remote posture (no local environment, memory_read/memory_write,
// writes always confirmed, no "always allow" keys). caps.remote_agent is per connection and the node latches it on every
// session the connection lists, so it must never be declared on the shared `agy` runtime id.
//
// The companion drives agy over ACP. Up to at least agy 1.5.22, `--remote-agent` exists only on the interactive top-level
// command: `agy acp` rejects it and `agy --remote-agent -p` says "does not support --print yet". The instance therefore
// starts only when probeRemoteAgent proves the installed agy's ACP server lists the flag, and fails closed otherwise.
// docs/integrations/runtimes.md "Antigravity remote agents".
import { spawn, type ChildProcessByStdio } from "node:child_process";
import { homedir } from "node:os";
import { join, resolve } from "node:path";
import type { Readable } from "node:stream";

export const REMOTE_RUNTIME = "agy-remote";
export const REMOTE_LAUNCHER = "agy-remote";
export const REMOTE_DISPLAY_NAME = "Antigravity Remote";
export const REMOTE_PREFIX = "agyr-";
export const REMOTE_FLAG = "--remote-agent";

// What the local companion owns: its runtime id, launcher and session prefix, and the agy config directory it lists.
const LOCAL_RUNTIME = "agy";
const LOCAL_LAUNCHER = "agy";
const LOCAL_PREFIX = "agy-";
const LOCAL_AGY_DIR = [".gemini", "antigravity-cli"] as const;
const REMOTE_AGY_DIR = [".gemini", "antigravity-cli-remote"] as const;
const PROJECT_FLAG = "--project";
// A project id or name: letters, digits and the separators Google Cloud project ids and display names use; never a flag.
const PROJECT_RE = /^[A-Za-z0-9][A-Za-z0-9 _.:-]{0,127}$/;
const PROBE_TIMEOUT_MS = 10_000;
const HELP_LIMIT = 256 * 1024;

export interface RunHelpResult {
  code: number | null;
  stdout: string;
  stderr: string;
}

export interface ProbeRemoteAgentOptions {
  agyBin?: string;
  run?: (bin: string, args: string[]) => Promise<RunHelpResult>;
}

export interface ProbeRemoteAgentResult {
  state: "supported" | "unsupported" | "unverified";
  detail: string;
  project: boolean;
}

export interface RemoteInstanceExplicitOptions {
  runtime?: string;
  launcher?: string;
  displayName?: string;
  prefix?: string;
  agyDir?: string;
}

export interface RemoteInstanceEnvOptions {
  home?: string;
  env?: NodeJS.ProcessEnv | Record<string, string | undefined>;
}

export interface RemoteInstanceOptions {
  remoteAgent: true;
  runtime: string;
  launcher: string;
  displayName: string;
  prefix: string;
  agyDir: string;
}

/** The flags a `--help` text lists: every `--name` that starts a line's first column of flags. */
export function helpFlags(text: unknown): Set<string> {
  const flags = new Set<string>();
  for (const line of String(text ?? "").split(/\r?\n/)) {
    const m = /^\s*(?:-[A-Za-z],\s*)?(--[A-Za-z0-9][A-Za-z0-9_-]*)(?:[\s=]|$)/.exec(line);
    if (m?.[1]) flags.add(m[1]);
  }
  return flags;
}

/**
 * Whether the installed agy's ACP server accepts --remote-agent (and --project).
 */
export async function probeRemoteAgent(opts: ProbeRemoteAgentOptions = {}): Promise<ProbeRemoteAgentResult> {
  const bin = opts.agyBin || "agy";
  const run = opts.run ?? runHelp;
function errorMessage(err: unknown): string {
  if (err instanceof Error) return err.message;
  if (
    typeof err === "object" &&
    err !== null &&
    "message" in err &&
    typeof err.message === "string"
  ) {
    return err.message;
  }
  return String(err);
}

  let out: RunHelpResult;
  try {
    out = await run(bin, ["acp", "--help"]);
  } catch (err) {
    return { state: "unverified", detail: `could not run ${bin} acp --help: ${errorMessage(err)}`, project: false };
  }
  const flags = helpFlags(`${out?.stdout ?? ""}\n${out?.stderr ?? ""}`);
  if (flags.size === 0) {
    return { state: "unverified", detail: `${bin} acp --help listed no flags (exit ${out?.code})`, project: false };
  }
  if (!flags.has(REMOTE_FLAG)) {
    return {
      state: "unsupported",
      detail: `this agy's ACP server has no ${REMOTE_FLAG}; remote agents only open in agy's own terminal view for now`,
      project: false,
    };
  }
  return { state: "supported", detail: `${bin} acp accepts ${REMOTE_FLAG}`, project: flags.has(PROJECT_FLAG) };
}

/** Normalizes a remote project id or name; "" means the account's default remote project. Throws on anything else. */
export function remoteProject(value?: unknown): string {
  if (value !== undefined && typeof value !== "string") throw new Error("--remote-project needs a value");
  const project = typeof value === "string" ? value.trim() : "";
  if (project && !PROJECT_RE.test(project)) throw new Error("Unsupported Antigravity remote project");
  return project;
}

/** The ACP arguments a remote-agent instance starts agy with. */
export function remoteAcpArgs({
  project = "",
  projectFlag = true,
}: { project?: string; projectFlag?: boolean } = {}): string[] {
  const p = remoteProject(project);
  if (p && !projectFlag) throw new Error(`this agy's ACP server has no ${PROJECT_FLAG}; leave the remote project unset`);
  return ["acp", REMOTE_FLAG, ...(p ? [PROJECT_FLAG, p] : [])];
}

/** The agy binary the runtime starts when none is given (createAgyRuntime's default), so the probe checks that one. */
export function defaultAgyBin(home: string = homedir()): string {
  return join(home, ".local", "bin", "agy");
}

/**
 * createAgyRuntime options for a remote-agent instance; explicit values (from the command line) win. The node latches
 * the remote posture by session id on everything the instance lists, so the instance must never share anything the
 * local companion lists: not its runtime id or launcher, not a session prefix that overlaps `agy-`, and not its agy
 * config directory (both would list the same conversations, one under each posture). A remote instance therefore keeps
 * its own config directory, signed in on its own.
 */
export function remoteInstanceOptions(
  explicit: RemoteInstanceExplicitOptions = {},
  { home = homedir(), env = process.env }: RemoteInstanceEnvOptions = {},
): RemoteInstanceOptions {
  const pick = (v: string | undefined, d: string): string => (typeof v === "string" && v.trim() ? v.trim() : d);
  const runtime = pick(explicit.runtime, REMOTE_RUNTIME);
  if (runtime === LOCAL_RUNTIME) {
    throw new Error("An Antigravity remote agent needs its own runtime id, never the shared agy one");
  }
  const launcher = pick(explicit.launcher, REMOTE_LAUNCHER);
  if (launcher === LOCAL_LAUNCHER) {
    throw new Error("An Antigravity remote agent needs its own launcher, never the shared agy one");
  }
  const prefix = pick(explicit.prefix, REMOTE_PREFIX);
  if (prefix.startsWith(LOCAL_PREFIX) || LOCAL_PREFIX.startsWith(prefix)) {
    throw new Error("An Antigravity remote agent needs its own session prefix, never one overlapping agy-");
  }
  const agyDir = resolve(pick(explicit.agyDir, join(home, ...REMOTE_AGY_DIR)));
  const localDirs = [join(home, ...LOCAL_AGY_DIR), env.ANTIGRAVITY_CLI_CONFIG_DIR]
    .filter((d): d is string => Boolean(d))
    .map((d) => resolve(d));
  if (localDirs.includes(agyDir)) {
    throw new Error("An Antigravity remote agent needs its own agy config directory, never the local companion's");
  }
  return {
    remoteAgent: true,
    runtime,
    launcher,
    displayName: pick(explicit.displayName, REMOTE_DISPLAY_NAME),
    prefix,
    agyDir,
  };
}

function runHelp(bin: string, args: string[]): Promise<RunHelpResult> {
  return new Promise((resolvePromise, reject) => {
    let child: ChildProcessByStdio<null, Readable, Readable>;
    try {
      child = spawn(bin, args, { stdio: ["ignore", "pipe", "pipe"], windowsHide: true });
    } catch (err) {
      reject(err);
      return;
    }
    let stdout = "";
    let stderr = "";
    const take = (cur: string, chunk: Buffer | string): string =>
      cur.length < HELP_LIMIT ? cur + chunk.toString("utf8") : cur;
    child.stdout.on("data", (c: Buffer | string) => {
      stdout = take(stdout, c);
    });
    child.stderr.on("data", (c: Buffer | string) => {
      stderr = take(stderr, c);
    });
    const timer = setTimeout(() => {
      child.kill("SIGKILL");
      reject(new Error(`timed out after ${PROBE_TIMEOUT_MS} ms`));
    }, PROBE_TIMEOUT_MS);
    child.on("error", (err) => {
      clearTimeout(timer);
      reject(err);
    });
    child.on("close", (code) => {
      clearTimeout(timer);
      resolvePromise({ code, stdout, stderr });
    });
  });
}
