// node scripts/heap.mjs <command> [args...]: runs one step of an npm script (tsc, vite) with Node's old-space heap
// cap at HEAP_MB, unless NODE_OPTIONS already sets a cap, which then wins (a machine with less memory, or a CI job that
// needs more, sets its own). The whole web type graph no longer fits Node's default cap of about 4 GB (docs/web/web.md,
// "Type-check and build memory"). A launcher rather than `export NODE_OPTIONS=…` in package.json: npm runs scripts
// through cmd.exe on Windows, where the desktop release builds the web bundle.
import { spawnSync } from "node:child_process";
import { statSync } from "node:fs";
import { constants } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

export const HEAP_MB = 8192;

// nodeOptions returns NODE_OPTIONS with the cap added, or as it is when it already names one.
export function nodeOptions(current = "") {
  const options = current.trim();
  if (/(^|\s)--max-old-space-size(=|\s)/.test(options)) return options;
  return `${options} --max-old-space-size=${HEAP_MB}`.trim();
}

// cmd.exe's metacharacters; a caret in front makes each one literal.
const CMD_META = /[()[\]%!^"`<>&|;, *?]/g;

function caret(text) {
  return text.replace(CMD_META, "^$&");
}

// argvQuote quotes arg the way the C runtime (node.exe and most Windows programs) splits a command line: in double quotes,
// with the backslashes before a quote or before the closing quote doubled.
function argvQuote(arg) {
  let quoted = '"';
  let slashes = 0;
  for (const ch of arg) {
    if (ch === "\\") {
      slashes++;
      continue;
    }
    quoted += ch === '"' ? "\\".repeat(2 * slashes + 1) + ch : "\\".repeat(slashes) + ch;
    slashes = 0;
  }
  return quoted + "\\".repeat(2 * slashes) + '"';
}

// cmdLine is the line cmd.exe runs to start batch file `file` with args, each passed through unchanged. The path is in
// double quotes, which keep it one word (a caret does not stop cmd.exe splitting it at an =); a % is the one character
// quotes do not protect from expansion, so each steps out of them escaped ("^%"). In each argument every metacharacter is
// escaped with a caret instead, so its own quotes stay literal, and twice, because a batch file's %* expands into a
// second line that cmd.exe parses again: npm's shims end in `"%_prog%" "%dp0%\..\vite\bin\vite.js" %*`, and
// once-escaped quotes there let a `&` in an argument start another command.
export function cmdLine(file, args) {
  return [`"${file.replaceAll("%", '"^%"')}"`, ...args.map((arg) => caret(caret(argvQuote(arg))))].join(" ");
}

function envValue(env, name) {
  const key = Object.keys(env).find((k) => k.toUpperCase() === name);
  return key === undefined ? undefined : env[key];
}

// whereWindows finds command as cmd.exe does: a name with a directory part from cwd, a bare name in cwd and then in each
// PATH entry; as given when it ends in a PATHEXT extension, otherwise with each PATHEXT extension in turn. null: not found.
export function whereWindows(command, env, cwd) {
  const exts = (envValue(env, "PATHEXT") ?? ".COM;.EXE;.BAT;.CMD").split(";").filter(Boolean);
  const upper = command.toUpperCase();
  const names = exts.some((ext) => upper.endsWith(ext.toUpperCase())) ? [command] : exts.map((ext) => command + ext);
  // PATH entries are split at ; outside double quotes (a quoted entry may hold one); the quotes are not part of the name.
  const pathDirs = ((envValue(env, "PATH") ?? "").match(/(?:"[^"]*"?|[^;"])+/g) ?? []).map((dir) => dir.replaceAll('"', ""));
  const dirs = /[\\/:]/.test(command) ? [cwd] : [cwd, ...pathDirs];
  for (const dir of dirs) {
    for (const name of names) {
      const file = path.resolve(dir, name);
      try {
        if (statSync(file).isFile()) return file;
      } catch {
        // not there; try the next one
      }
    }
  }
  return null;
}

// windowsSpawn is [file, args, options] for spawnSync to start command with args on Windows, every argument unchanged.
// npm's bin shims are .cmd files, which only cmd.exe runs (Node refuses to spawn a batch file without a shell), but
// `shell: true` joins the command and the arguments without quoting them (DEP0190), so cmd.exe split any of them with a
// space, such as C:\Program Files\nodejs\node.exe (#32435). So an executable is started directly, Node quoting its
// arguments, and a batch file through cmd.exe with cmdLine; /v:off keeps a ! literal whatever the registry enables.
export function windowsSpawn(command, args, env = process.env, cwd = process.cwd()) {
  const file = whereWindows(command, env, cwd);
  if (file === null || !/\.(bat|cmd)$/i.test(file)) return [file ?? command, args, {}];
  const comspec = envValue(env, "COMSPEC") ?? "cmd.exe";
  return [comspec, ["/d", "/v:off", "/s", "/c", `"${cmdLine(file, args)}"`], { windowsVerbatimArguments: true }];
}

function main(argv) {
  if (argv.length === 0) {
    console.error("usage: node scripts/heap.mjs <command> [args...]");
    return 2;
  }
  const [command, ...args] = argv;
  const env = { ...process.env, NODE_OPTIONS: nodeOptions(process.env.NODE_OPTIONS ?? "") };
  const [file, fileArgs, options] = process.platform === "win32" ? windowsSpawn(command, args, env) : [command, args, {}];
  const result = spawnSync(file, fileArgs, { stdio: "inherit", env, ...options });
  if (result.error) {
    console.error(`heap.mjs: ${command}: ${result.error.message}`);
    return 127;
  }
  if (result.signal) return 128 + (constants.signals[result.signal] ?? 1);
  return result.status ?? 1;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) process.exit(main(process.argv.slice(2)));
