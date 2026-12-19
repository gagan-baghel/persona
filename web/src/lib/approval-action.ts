// Presentation and proportional confirmation. Policy risk classification stays in approvalImpact (unloosened).
import { approvalImpact, type ApprovalImpact } from "./approval-impact";
import { PERSONA_SERVERS } from "./compatibility";
import type { Interaction } from "./types";

type Impact = ApprovalImpact | "local_read" | "local_change";
type Action = { verb: string; impact: Impact };
const effect = (verb: string, impact: Impact): Action => ({ verb, impact });
const localRead = effect("read_files", "local_read");
const localChange = effect("edit_files", "local_change");
const remoteRead = effect("remote_read", "remote_read");
const unknown = effect("unknown", "unknown");

const shellTools = ["Bash", "exec_command", "shell"];
const localFileTools = new Set(["Read", "Write", "Edit", "MultiEdit", "NotebookEdit", "apply_patch", "Grep", "Glob"]);
const shells = ["sh", "bash", "zsh"];
const rank: Impact[] = ["irreversible", "money", "in_person", "deploy", "publish", "push", "send", "external", "remote_read", "unknown", "local_change", "local_read"];
const DANGEROUS_CONFIRM_IMPACTS: ReadonlySet<ApprovalImpact> = new Set([
  "irreversible", "money", "in_person", "deploy", "publish", "push", "send", "external",
]);
const READ_ONLY_COMMANDS = new Set([
  "ls", "cat", "head", "tail", "wc", "rg", "grep", "egrep", "fgrep", "pwd",
  "stat", "file", "du", "df", "tree", "diff", "cmp", "comm", "uniq", "cut", "tr",
  "nl", "column", "fold", "rev", "paste", "expand", "unexpand", "od", "hexdump",
  "xxd", "strings", "shasum", "sha256sum", "sha512sum", "md5", "md5sum", "cksum",
  "readlink", "realpath", "basename", "dirname", "which", "whereis", "type",
  "id", "whoami", "uname", "uptime", "date", "hostname", "printenv", "jq",
]);
const DESTRUCTIVE_DISK_COMMANDS = new Set(["dd", "mkfs", "fdisk", "diskutil", "parted", "wipefs"]);
const basename = (program: string) => program.split(/[\\/]/).at(-1)?.replace(/\.exe$/i, "") ?? "";

/** A redirection that only discards output or duplicates a descriptor (`2>/dev/null`, `&>/dev/null`, `2>&1`). It adds
 *  no file effect of its own, so it is transparent to action classification. Every other redirection (to a real file,
 *  including suffixed tricks such as `>&1.pwned`, `< file`, heredocs and process substitution) makes the source fail
 *  closed to the conservative "needs review" path. */

/** Remove shell quote/escape framing from one redirect target word (the scanner already split on quotes). */
function unquoteRedirectTarget(raw: string): string {
  let out = "";
  for (let i = 0; i < raw.length; i++) {
    const c = raw[i];
    if (c === "'" || c === '"') {
      const quote = c;
      const end = raw.indexOf(quote, i + 1);
      if (end === -1) return raw; // unterminated quote: fail closed via a non-exact target
      out += raw.slice(i + 1, end);
      i = end;
    } else if (c === "\\" && i + 1 < raw.length) {
      out += raw[i + 1];
      i++;
    } else {
      out += c;
    }
  }
  return out;
}

/** Quote-aware scan of output redirections. Returns true when any unquoted redirect's COMPLETE target word, after
 *  quote/escape removal, is not exactly `/dev/null` or an fd descriptor (`&1`/`&2`). A suffix after the descriptor or
 *  path (`.pwned`, `"x"`, a glob) is a real file target and must not be treated as benign. Input redirects (`<`),
 *  heredocs and process substitution are always rejected. */
function hasUnsafeRedirect(source: string): boolean {
  let quote: "'" | '"' | null = null;
  for (let i = 0; i < source.length; ) {
    const c = source[i];
    if (quote) {
      if (c === "\\") { i += 2; continue; }
      if (c === quote) quote = null;
      i++;
      continue;
    }
    if (c === "'" || c === '"') { quote = c; i++; continue; }
    if (c === "\\") { i += 2; continue; }
    if (c === "<") return true;
    if (c !== ">") { i++; continue; }
    let j = i + 1;
    if (source[j] === ">") j++; // >> append
    if (source[j] === "|") j++; // >| force-clobber: always a real file
    while (j < source.length && (source[j] === " " || source[j] === "\t")) j++;
    // Consume the whole target word, honouring adjacent quoted/escaped/glob segments. Stop at an unquoted separator.
    let raw = "";
    let targetQuote: "'" | '"' | null = null;
    while (j < source.length) {
      const ch = source[j];
      if (targetQuote) {
        if (ch === "\\") { raw += ch + (source[j + 1] ?? ""); j += 2; continue; }
        if (ch === targetQuote) { targetQuote = null; j++; continue; }
        raw += ch; j++; continue;
      }
      if (ch === "'" || ch === '"') { targetQuote = ch; j++; continue; }
      if (ch === "\\") { raw += ch + (source[j + 1] ?? ""); j += 2; continue; }
      if (ch === " " || ch === "\t" || ch === "\n" || ch === ";" || ch === "|" || ch === "<" || ch === ">") break;
      raw += ch; j++;
    }
    const target = unquoteRedirectTarget(raw);
    const benign = target === "/dev/null" || target === "&1" || target === "&2";
    if (!benign) return true;
    i = j;
  }
  return false;
}

/** Tokenizes literal shell commands for presentation and proportional confirmation, allowing home-relative `~` paths
 *  and output-to-null/descriptor redirections while rejecting substitution, real-file redirection, and shell evaluation. */
function literalActionCommands(source: string): string[][] | null {
  if (hasUnsafeRedirect(source)) return null;
  // The benign-redirection alternative consumes the whole construct (operator plus exact target) as one token so it can
  // be skipped without treating /dev/null or &1 as a command word. The strict lookahead rejects any adjacent suffix.
  const tokens = /[ \t]+|&&|\|\||[;|\n]|(?:\d+&?|&)?>{1,2}\s*(?:\/dev\/null|&[12])(?=$|[\s;|&<>])|(?:[\w~./:@%,+=*-]+|'[^']*'|"[^"\\$`]*"|\\[\w-])+/gy;
  const commands: string[][] = [];
  let words: string[] = [];
  let offset = 0;
  for (const [token] of source.matchAll(tokens)) {
    offset += token.length;
    if (/^[ \t]/.test(token)) continue;
    if (/^(?:\d+&?|&)?>{1,2}\s*(?:\/dev\/null|&[12])$/.test(token)) continue;
    if (/^[;&|\n]/.test(token)) {
      if (!words.length) return null;
      commands.push(words);
      words = [];
    } else {
      words.push(token.replace(/'([^']*)'|"([^"]*)"|\\([\w-])/g, (_, single, double, escaped) => single ?? double ?? escaped));
    }
  }
  if (offset !== source.length || (!words.length && !source.endsWith(";"))) return null;
  if (words.length) commands.push(words);
  return commands;
}

/** Sentence-case a joined list of translated action phrases: only the first phrase keeps its leading capital; every
 *  later ordinary phrase loses it ("Inspect local files and display text."). CJK scripts have no case, so lowercasing
 *  the first letter is a no-op for them. Acronyms and CamelCase brands ("MCP", "GitHub") keep their first letter. */
export function sentenceCaseActions(labels: string[]): string[] {
  return labels.map((label, index) => {
    if (index === 0) return label;
    const firstWord = label.split(/\s+/)[0] ?? label;
    if (/^[A-Z0-9]+$/.test(firstWord) || /[a-z][A-Z]/.test(firstWord)) return label;
    return label.charAt(0).toLowerCase() + label.slice(1);
  });
}

export function approvalCommand(ix: Interaction): string | string[] | undefined {
  if (!ix.gated_command && !shellTools.includes(ix.tool_name ?? "")) return;
  const input = ix.tool_input;
  if (input?.command !== undefined && input.cmd !== undefined) return;
  const value = input?.command ?? input?.cmd;
  if (typeof value === "string") return value;
  if (Array.isArray(value) && value.length && value.every(v => typeof v === "string")) return value;
}

function gitAction(args: string[]): Action {
  let index = 0;
  while (args[index] === "-C" && args[index + 1]) index += 2;
  const [verb, ...flags] = args.slice(index);
  switch (verb) {
    case "push": return effect("push", "push");
    case "send-email": return effect("send", "send");
    case "fetch": case "ls-remote": return remoteRead;
    case "pull": return effect("git_pull", "external");
    case "reset": return effect("git_reset", flags.includes("--hard") ? "irreversible" : "local_change");
    case "rebase": return effect("git_rebase", "local_change");
    case "checkout": case "switch": return effect("git_checkout", flags.includes("--force") || flags.includes("-f") || flags.includes("--") ? "irreversible" : "local_change");
    case "clean": return flags.some(f => f === "--force" || /^-[a-zA-Z]*f/.test(f)) ? effect("delete_files", "irreversible") : effect("git_read", "local_read");
    // `git diff/log/show/blame/shortlog --output <file>` (or --output=<file>) writes the result to a file, so it is a
    // local write even though the subcommand normally only reads. The separated value is taken as the filename verbatim
    // (Git accepts dash-prefixed names such as `-` or `--stat`), so it must not be skipped as another flag.
    case "diff": case "log": case "show": case "blame": case "shortlog":
      return gitWritesOutput(flags) ? effect("write_files", "local_change") : effect("git_read", "local_read");
    case "status": case "rev-parse": case "describe": case "ls-files":
      return effect("git_read", "local_read");
    case "branch":
      return flags.length === 0 || flags.every(f => /^(?:-[arvl]|--all|--remotes|--list|--show-current|--contains|--no-contains|--merged|--no-merged|--sort=.*|--format=.*|-v+)$/.test(f))
        ? effect("git_read", "local_read")
        : flags.some(f => f === "-D" || f === "-d" || f === "--delete") ? effect("delete_files", "irreversible") : effect("git_edit", "local_change");
    case "tag":
      return flags.every(f => /^(?:-l|--list|-n\d*|--contains|--no-contains|--merged|--no-merged|--sort=.*|--format=.*)$/.test(f))
        ? effect("git_read", "local_read")
        : flags.some(f => f === "-d" || f === "--delete") ? effect("delete_files", "irreversible") : effect("git_edit", "local_change");
    case "add": case "commit": case "merge": return effect("git_edit", "local_change");
    default: return unknown;
  }
}

function findAction(args: string[]): Action {
  for (const a of args) {
    if (a === "-exec" || a === "-execdir" || a === "-ok" || a === "-okdir") return unknown;
    if (a === "-delete") return effect("delete_files", "irreversible");
    if (a === "-fprint" || a === "-fprint0" || a === "-fprintf" || a === "-fls") return effect("write_files", "local_change");
  }
  return localRead;
}

function sortAction(args: string[]): Action {
  for (const a of args) {
    if (/^--compress-program(?:=|$)/.test(a)) return unknown;
    if (/^(?:-o|--output(?:=|$))/.test(a)) return effect("write_files", "local_change");
  }
  return localRead;
}

/** `git diff/log/show/blame/shortlog --output=<file>` or `--output <file>` redirects output into a real file. The
 *  separated token is the filename even when it starts with `-` (Git treats `--output -` / `--output --stat` as names). */
function gitWritesOutput(flags: string[]): boolean {
  return flags.some((f, i) => /^--output=.+/.test(f) || (f === "--output" && i + 1 < flags.length));
}

function shellAction([program, ...args]: string[]): Action {
  const name = basename(program);
  const [verb, action] = args;
  if (name === "git") return gitAction(args);
  if (["rm", "rmdir", "unlink", "shred", "srm"].includes(name)) return effect("delete_files", "irreversible");
  if (DESTRUCTIVE_DISK_COMMANDS.has(name) || name.startsWith("mkfs.")) return effect("irreversible", "irreversible");
  if (["sudo", "su", "doas"].includes(name)) return effect("elevated_command", "irreversible");
  if (name === "mv") return effect("move_files", "local_change");
  if (["chmod", "chown", "chgrp"].includes(name)) return effect("file_access", "local_change");
  if (["ssh", "scp", "sftp", "rsync"].includes(name)) return effect("remote_command", "external");
  if (name === "curl" || name === "wget") {
    if (args.some(a => /^(?:-K|--config|-i$|--input-file|-e$|--execute)/.test(a)) && name === "wget" ||
        name === "curl" && args.some(a => /^(?:-K|--config)/.test(a))) return unknown;
    if (args.some(a => /^(?:--(?:data|form|upload-file|json|post-|body-)|-[dFT]|-X(?!GET)|--method(?:=|$)|--request(?:=|$))/.test(a))) {
      return effect("remote_request", "external");
    }
    if (name === "wget" || args.some(a => /^(?:-[oO]|--output|--remote-name)/.test(a))) return effect("download", "remote_read");
    return remoteRead;
  }
  if ((name === "docker" && verb === "push") || (["npm", "pnpm", "yarn", "cargo", "gem", "bun"].includes(name) && verb === "publish") ||
      (name === "twine" && verb === "upload") || (name === "gh" && verb === "release" && ["create", "upload"].includes(action))) return effect("publish", "publish");
  if ((["vercel", "netlify", "firebase", "wrangler"].includes(name) && verb === "deploy") ||
      (name === "kubectl" && (["apply", "delete", "replace", "set", "patch", "scale"].includes(verb) ||
        (verb === "rollout" && ["restart", "undo", "pause", "resume"].includes(action)))) ||
      (name === "terraform" && ["apply", "destroy"].includes(verb)) ||
      (name === "helm" && ["install", "upgrade", "uninstall"].includes(verb))) return effect("deploy", "deploy");
  if (name === "kubectl" && (["get", "describe", "logs"].includes(verb) || (verb === "rollout" && ["status", "history"].includes(action)))) return remoteRead;
  if (name === "gh" || name === "glab") {
    if (verb === "api") {
      return args.slice(1).some(a => /^(?:-[fFX]|--(?:field|raw-field|input|method))/.test(a)) ? effect("remote_request", "external") : remoteRead;
    }
    if (["issue", "pr", "mr"].includes(verb) && ["comment", "review", "create", "note"].includes(action)) return effect("send", "send");
    if (["issue", "pr", "mr", "repo", "release", "run"].includes(verb) && ["view", "list", "status", "checks", "diff"].includes(action)) return remoteRead;
    if (["merge", "close", "reopen", "edit", "delete", "update"].includes(action)) return effect("remote_change", "external");
    return unknown;
  }
  if (name === "lark-cli") {
    if (verb === "im" && /^(?:\+(?:send|reply)|\+messages-(?:send|reply)|messages\.(?:create|reply))$/.test(action)) return effect("send", "send");
    if (["+search", "+fetch", "+list", "+get", "status"].includes(action) || /(?:\.|-)(?:list|get|search)$/.test(action)) return remoteRead;
    if (/^(?:\+(?:update|create|delete)|[\w.-]+[.-](?:update|create|delete))$/.test(action)) return effect("remote_change", "external");
    return unknown;
  }
  if (["mail", "mailx", "sendmail"].includes(name)) return effect("send", "send");
  if (name === "find") return findAction(args);
  if (name === "sort") return sortAction(args);
  if (READ_ONLY_COMMANDS.has(name)) return localRead;
  if (name === "env" && args.length === 0) return localRead;
  if (name === "command" && (verb === "-v" || verb === "-V")) return localRead;
  if ((["npm", "pnpm", "yarn", "bun"].includes(name) && ["test", "lint", "typecheck", "check"].includes(verb)) ||
      (name === "go" && ["test", "vet"].includes(verb)) ||
      (name === "cargo" && ["test", "check", "clippy"].includes(verb)) ||
      (name === "swift" && verb === "test") ||
      ["pytest", "vitest", "jest"].includes(name)) return effect("run_tests", "local_change");
  if (["mkdir", "touch", "cp"].includes(name)) return effect("write_files", "local_change");
  if (name === "echo" || name === "printf") return effect("display_text", "local_read");
  if (name === "cd") return effect("change_directory", "local_read");
  return unknown;
}

function commandActions(ix: Interaction): Action[] {
  const command = approvalCommand(ix);
  if (!command || ix.tool_input?.env || ix.tool_input?.shell) return [unknown];
  const wrapped = Array.isArray(command) && command.length === 3 && shells.includes(basename(command[0])) && /^-l?c$/.test(command[1]);
  const source = typeof command === "string" ? command : wrapped ? command[2] : undefined;
  const commands = source === undefined ? [command as string[]] : literalActionCommands(source.trim());
  if (!commands?.length) return [unknown];
  const hasRemoteFetch = commands.some(([prog]) => ["curl", "wget"].includes(basename(prog)));
  const hasShellExec = commands.some(([prog]) => shells.includes(basename(prog)));
  if (hasRemoteFetch && hasShellExec) return [effect("remote_command", "irreversible")];
  const actions = commands.map(shellAction);
  // A directory change just sets the context for the action that follows.
  return actions.length > 1 ? actions.filter(a => a.verb !== "change_directory") : actions;
}

const toolActions: Record<string, Action> = {
  Read: localRead, Grep: localRead, Glob: localRead,
  Write: effect("write_files", "local_change"), Edit: localChange, MultiEdit: localChange, NotebookEdit: localChange,
  WebFetch: remoteRead, WebSearch: remoteRead,
  kb_get: localRead, kb_search: localRead, kb_update: localChange,
  todo_create: effect("create_todo", "local_change"), todo_update: effect("edit_todo", "local_change"),
  todo_complete: effect("edit_todo", "local_change"), todo_delete: effect("delete_todo", "irreversible"),
  persona_settings: effect("settings", "local_change"),
  phone_calendar_create_event: effect("calendar", "external"), phone_calendar_update_event: effect("calendar", "external"),
  phone_calendar_delete_event: effect("calendar_delete", "irreversible"),
  phone_reminders_create: effect("reminder", "local_change"), phone_reminders_update: effect("reminder", "local_change"),
  mail_move: effect("move_mail", "external"), mail_read: remoteRead, mail_search: remoteRead,
  conversation_send: effect("send", "send"), file_transfer: effect("transfer", "external"),
};

function patchActions(raw: unknown): Action[] {
  if (typeof raw !== "string" || !raw.trim().startsWith("*** Begin Patch\n") || !raw.trim().endsWith("\n*** End Patch")) return [unknown];
  const actions: Action[] = [];
  if (/^\*\*\* Add File: /m.test(raw)) actions.push(effect("write_files", "local_change"));
  if (/^\*\*\* Update File: /m.test(raw)) actions.push(localChange);
  if (/^\*\*\* Delete File: /m.test(raw)) actions.push(effect("delete_files", "irreversible"));
  if (/^\*\*\* Move to: /m.test(raw)) actions.push(effect("move_files", "local_change"));
  return actions.length ? actions : [unknown];
}

/** A tool's name without its `mcp__<server>__` prefix when the server is Persona, under its current or an older name. */
function personaToolName(tool: string): string {
  const prefix = /^mcp__(.+?)__/.exec(tool);
  return prefix && PERSONA_SERVERS.has(prefix[1]) ? tool.slice(prefix[0].length) : tool;
}

/** A shell card's actions under the manager's proof that its command only reads (`docs/protocol/protocol.md`,
 *  "Read-only commands"): this page's names where it reads them all as reads, else one inspection. The proof settles
 *  only what this page cannot read: without it, or where this page reads an effect, the card keeps its own actions. */
function provenReadActions(ix: Interaction): Action[] | undefined {
  if (ix.read_only_command !== true || ix.kind !== "permission" || ix.gated_command || !shellTools.includes(ix.tool_name ?? "")) return;
  const own = commandActions(ix);
  if (own.some(a => a.impact !== "local_read" && a.impact !== "unknown")) return;
  return own.every(a => a.impact === "local_read") ? own : [localRead];
}

export function approvalAction(ix: Interaction): { verbs: string[]; impact: Impact; complex: boolean } {
  const tool = ix.tool_name ?? "";
  const policyImpact = approvalImpact(ix);
  const proven = provenReadActions(ix);
  let actions: Action[];
  if (ix.editable_text !== undefined || ix.sender_options?.length) actions = [effect("send", "send")];
  else if (proven) actions = proven;
  else if (ix.gated_command || shellTools.includes(tool)) actions = commandActions(ix);
  else if (tool === "apply_patch") actions = patchActions(ix.tool_input?.input);
  else {
    const name = personaToolName(tool);
    actions = [Object.hasOwn(toolActions, name)
      ? toolActions[name]
      : policyImpact === null && ix.kind === "permission"
        ? effect("unknown", "local_change")
        : policyImpact && policyImpact !== "unknown"
          ? effect(policyImpact, policyImpact)
          : unknown];
  }
  const verbs = [...new Set(actions.map(({ verb }) => verb))];
  if (verbs.length === 0) verbs.push("change_directory");
  const impacts = new Set(actions.map(({ impact }) => impact));
  if (policyImpact && policyImpact !== "unknown") impacts.add(policyImpact);
  if (ix.outward_write) impacts.add("external");
  const impact = rank.find(risk => impacts.has(risk)) ?? "local_read";
  const complex = !proven && (impacts.has("unknown") || verbs.length > 2 || ix.gated_command?.risk === "unknown" ||
    (policyImpact === "unknown" && localFileTools.has(tool)));
  return { verbs, impact, complex };
}

/** True when the impact denotes a dangerous or outward action that should stay gated from "Always allow" while confirmation is on. */
export function isDangerousConfirmImpact(impact: ApprovalImpact | null): boolean {
  return impact !== null && DANGEROUS_CONFIRM_IMPACTS.has(impact);
}

/** Proportional confirmation gate for approval cards without loosening approvalImpact:
 *  - Read-only and ordinary recognized local commands approve in one click.
 *  - Genuinely dangerous operations (destructive, external, push, publish, deploy, send, money, in-person)
 *    and truly unrecognized/opaque commands still require a second confirmation. */
export function confirmationImpact(ix: Interaction): ApprovalImpact | null {
  const policyImpact = approvalImpact(ix);
  if (ix.kind === "screen") return policyImpact;
  if (ix.kind !== "permission") return null;
  const action = approvalAction(ix);
  if (policyImpact && DANGEROUS_CONFIRM_IMPACTS.has(policyImpact)) return policyImpact;
  if (action.impact !== "local_read" && action.impact !== "local_change" && DANGEROUS_CONFIRM_IMPACTS.has(action.impact)) {
    return action.impact;
  }
  if (!policyImpact) return null;
  if (ix.gated_command && ix.gated_command.risk !== "read") return policyImpact;
  if (ix.fields?.length) return policyImpact;
  if ((action.impact === "local_read" || action.impact === "local_change" || action.impact === "remote_read") && !action.complex) {
    return null;
  }
  return policyImpact;
}
