import { spawn } from "node:child_process";
import { posix, win32 } from "node:path";
import { homedir } from "node:os";
import { existsSync, readFileSync } from "node:fs";
import { StringDecoder } from "node:string_decoder";
import { linkArguments, publicLinkStatus } from "./link-contract.cjs";
import type { LinkCommand } from "./link-contract.cjs";

export const MAC_BUNDLED_PERSONA_LINK = "/Applications/Persona Link.app/Contents/Helpers/persona-link";

export interface PersonaLinkOptions {
  readonly env?: NodeJS.ProcessEnv | undefined;
  readonly platform?: NodeJS.Platform | undefined;
  readonly exists?: ((path: string) => boolean) | undefined;
  readonly readFile?: ((path: string) => string) | undefined;
  readonly bundledExecutable?: string | undefined;
}

function pathModule(platform: NodeJS.Platform): typeof posix | typeof win32 {
  return platform === "win32" ? win32 : posix;
}

function hasControlChar(value: string): boolean {
  for (let i = 0; i < value.length; i += 1) {
    const code = value.charCodeAt(i);
    if (code < 0x20 || code === 0x7f) return true;
  }
  return false;
}

function hasDotDotSegment(value: string): boolean {
  return value.split("/").includes("..");
}

function validAbsolutePosixPath(value: unknown): string | undefined {
  if (typeof value !== "string" || value.trim() === "") return undefined;
  if (hasControlChar(value) || !value.startsWith("/") || hasDotDotSegment(value)) return undefined;
  const cleaned = posix.normalize(value).replace(/\/+$/, "") || "/";
  return cleaned === "/" ? undefined : cleaned;
}

export function macServiceProfilePath(home = homedir(), env: NodeJS.ProcessEnv = process.env): string {
  const xdg = env.XDG_CONFIG_HOME;
  if (xdg && xdg.startsWith("/") && !hasControlChar(xdg) && !hasDotDotSegment(xdg)) {
    const cleaned = posix.normalize(xdg).replace(/\/+$/, "") || "/";
    return posix.join(cleaned, "persona", "mac-service.json");
  }
  return posix.join(home, ".config", "persona", "mac-service.json");
}

function readMacServicePersonaHome(home: string, options: PersonaLinkOptions): string | undefined {
  const env = options.env ?? process.env;
  const readFile = options.readFile ?? ((path: string) => readFileSync(path, "utf8"));
  try {
    const raw = readFile(macServiceProfilePath(home, env));
    const parsed = JSON.parse(raw) as { persona_home?: unknown };
    return validAbsolutePosixPath(parsed?.persona_home);
  } catch {
    return undefined;
  }
}

export function personaLinkDataDir(home = homedir(), options: PersonaLinkOptions = {}): string {
  const env = options.env ?? process.env;
  const platform = options.platform ?? process.platform;
  const pathMod = pathModule(platform);
  const explicit = env.PERSONA_HOME?.trim();
  if (explicit) {
    if (explicit === "~") return home;
    if (explicit.startsWith("~/") || (platform === "win32" && explicit.startsWith("~\\"))) {
      return pathMod.join(home, explicit.slice(2));
    }
    if (pathMod.isAbsolute(explicit)) return pathMod.normalize(explicit);
    return pathMod.join(home, explicit);
  }
  if (platform === "darwin") {
    const configured = readMacServicePersonaHome(home, options);
    if (configured) return configured;
  }
  return pathMod.join(home, ".persona");
}

export function personaLinkEnvironment(home = homedir(), options: PersonaLinkOptions = {}): NodeJS.ProcessEnv {
  const env = options.env ?? process.env;
  const platform = options.platform ?? process.platform;
  const explicit = env.PERSONA_HOME?.trim();
  if (!explicit && platform === "darwin") {
    const configured = readMacServicePersonaHome(home, options);
    if (configured) return { ...env, PERSONA_HOME: configured };
  }
  if (env.PERSONA_HOME !== undefined && !explicit) {
    const { PERSONA_HOME: _blank, ...rest } = env;
    return rest;
  }
  return explicit && explicit !== env.PERSONA_HOME ? { ...env, PERSONA_HOME: explicit } : { ...env };
}

/** Only the separately installed connector is accepted, never a renderer-provided executable or arbitrary PATH program. */
export function personaLinkExecutable(home = homedir(), options: PersonaLinkOptions = {}): string {
  const platform = options.platform ?? process.platform;
  const pathMod = pathModule(platform);
  const exists = options.exists ?? existsSync;
  const name = platform === "win32" ? "persona-link.exe" : "persona-link";
  const primary = pathMod.join(personaLinkDataDir(home, options), "bin", name);
  if (exists(primary)) return primary;
  const bundled = options.bundledExecutable ?? MAC_BUNDLED_PERSONA_LINK;
  if (platform === "darwin" && exists(bundled)) return bundled;
  return primary;
}

export function linkInstalled(home = homedir(), options: PersonaLinkOptions = {}): boolean {
  const exists = options.exists ?? existsSync;
  return exists(personaLinkExecutable(home, options));
}
export interface CommandResult {
  readonly ok: boolean;
  readonly stdout: string;
  readonly stderr: string;
}

const LINK_TIMEOUT_MS = 120_000;
const LINK_KILL_GRACE_MS = 2_000;
const MAX_STDOUT = 64 * 1024;
const MAX_STDERR = 16 * 1024;

/** Fixed executable and argv: no shell, no arbitrary executable, no token on a command line. */
export function runPersonaLink(
  command: LinkCommand,
  executable = personaLinkExecutable(),
  env: NodeJS.ProcessEnv = personaLinkEnvironment(),
): Promise<CommandResult> {
  const parsed = linkArguments(command);
  if (!parsed) return Promise.resolve({ ok: false, stdout: "", stderr: "Unsupported Link command." });
  return new Promise(resolve => {
    const child = spawn(executable, parsed.args, { shell: false, env: { ...env }, stdio: ["pipe", "pipe", "pipe"] });
    const stdoutDecoder = new StringDecoder("utf8");
    const stderrDecoder = new StringDecoder("utf8");
    let stdout = "", stderr = "", settled = false, timedOut = false;
    let stdoutFlushed = false, stderrFlushed = false;
    let killTimer: ReturnType<typeof setTimeout> | undefined;
    const append = (current: string, data: Buffer | string, decoder: StringDecoder, limit: number): string => {
      if (current.length >= limit) return current;
      const text = decoder.write(Buffer.isBuffer(data) ? data : Buffer.from(data));
      return text ? current + text.slice(0, limit - current.length) : current;
    };
    const flushStdout = (): string => {
      if (!stdoutFlushed) {
        stdoutFlushed = true;
        if (stdout.length < MAX_STDOUT) {
          const tail = stdoutDecoder.end();
          if (tail) stdout += tail.slice(0, MAX_STDOUT - stdout.length);
        }
      }
      return stdout;
    };
    const flushStderr = (): string => {
      if (!stderrFlushed) {
        stderrFlushed = true;
        if (stderr.length < MAX_STDERR) {
          const tail = stderrDecoder.end();
          if (tail) stderr += tail.slice(0, MAX_STDERR - stderr.length);
        }
      }
      return stderr;
    };
    const timeoutStderr = (): string => {
      const text = flushStderr();
      return text.trim() ? text : "Persona Link command timed out.";
    };
    const finish = (result: CommandResult) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      if (killTimer) clearTimeout(killTimer);
      resolve(result);
    };
    const timer = setTimeout(() => {
      timedOut = true;
      try { child.kill("SIGTERM"); } catch { /* process already exited */ }
      killTimer = setTimeout(() => {
        try { child.kill("SIGKILL"); } catch { /* process already exited */ }
        child.stdin.destroy();
        child.stdout.destroy();
        child.stderr.destroy();
        finish({ ok: false, stdout: flushStdout(), stderr: timeoutStderr() });
      }, LINK_KILL_GRACE_MS);
      killTimer.unref();
    }, LINK_TIMEOUT_MS);
    timer.unref();
    child.stdin.on("error", () => {});
    child.stdout.on("error", () => {});
    child.stderr.on("error", () => {});
    child.stdout.on("data", data => { stdout = append(stdout, data, stdoutDecoder, MAX_STDOUT); });
    child.stderr.on("data", data => { stderr = append(stderr, data, stderrDecoder, MAX_STDERR); });
    child.on("error", error => { finish({ ok: false, stdout: flushStdout(), stderr: error.message }); });
    child.on("close", code => {
      finish({
        ok: !timedOut && code === 0,
        stdout: flushStdout(),
        stderr: timedOut ? timeoutStderr() : flushStderr(),
      });
    });
    if (parsed.stdin) child.stdin.write(parsed.stdin);
    child.stdin.end();
  });
}

export async function linkStatus(home = homedir(), options: PersonaLinkOptions = {}): Promise<Record<string, unknown>> {
  if (!linkInstalled(home, options)) return { available: false, healthy: false, detail: "Install Persona Link separately to run Agents on this computer." };
  const executable = personaLinkExecutable(home, options);
  const env = personaLinkEnvironment(home, options);
  const result = await runPersonaLink({ action: "status" }, executable, env);
  try {
    const parsed = publicLinkStatus(JSON.parse(result.stdout));
    if (!parsed) return { available: false, healthy: false, detail: result.stderr || "Install Persona Link to run Agents on this computer." };
    return { ...parsed, available: true, healthy: result.ok, detail: result.ok ? undefined : result.stderr };
  } catch {
    return { available: false, healthy: false, detail: result.stderr || "Install Persona Link to run Agents on this computer." };
  }
}
