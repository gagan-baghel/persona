/**
 * Plain-language Approval Explanations (`#23300`)
 * matching `web/src/lib/approval-impact.ts`, `web/src/lib/approval-action.ts`,
 * `web/src/views/chat/approval-explanation.ts`, and `server/internal/assistantwire/approval_explanation.go`.
 *
 * Zero ArkUI dependencies so host `node --test` suites can import directly.
 */
import { supportedInterfaceLocale } from './ClientLocale';
import { foldCardText } from './CardActions';
import type { FoldCardResult } from './CardActions';
import { legacyProduct } from './WireCompatibility';

export type ApprovalImpact =
  | 'push'
  | 'publish'
  | 'deploy'
  | 'remote_read'
  | 'send'
  | 'external'
  | 'money'
  | 'irreversible'
  | 'in_person'
  | 'unknown'
  | 'local_read'
  | 'local_change';

export interface ApprovalActionSummary {
  readonly verbs: readonly string[];
  readonly impact: ApprovalImpact;
  readonly complex: boolean;
}

interface ActionEntry {
  readonly verb: string;
  readonly impact: ApprovalImpact;
}

function effect(verb: string, impact: ApprovalImpact): ActionEntry {
  return { verb, impact };
}

const LOCAL_READ: ActionEntry = effect('read_files', 'local_read');
const LOCAL_CHANGE: ActionEntry = effect('edit_files', 'local_change');
const REMOTE_READ: ActionEntry = effect('remote_read', 'remote_read');
const UNKNOWN_ACTION: ActionEntry = effect('unknown', 'unknown');

const SHELL_TOOLS: readonly string[] = ['Bash', 'exec_command', 'shell'];
const SHELLS: readonly string[] = ['sh', 'bash', 'zsh'];
const PERSONA_SERVERS: ReadonlySet<string> = new Set<string>(['persona', legacyProduct]);

const IMPACT_RANK: readonly ApprovalImpact[] = [
  'irreversible',
  'money',
  'in_person',
  'deploy',
  'publish',
  'push',
  'send',
  'external',
  'remote_read',
  'unknown',
  'local_change',
  'local_read'
];

const TOOL_ACTION_VERBS: Record<string, string> = {
  Read: 'read_files',
  Grep: 'read_files',
  Glob: 'read_files',
  Write: 'write_files',
  Edit: 'edit_files',
  MultiEdit: 'edit_files',
  NotebookEdit: 'edit_files',
  WebFetch: 'remote_read',
  WebSearch: 'remote_read',
  kb_get: 'read_files',
  kb_search: 'read_files',
  kb_update: 'edit_files',
  todo_create: 'create_todo',
  todo_update: 'edit_todo',
  todo_complete: 'edit_todo',
  todo_delete: 'delete_todo',
  persona_settings: 'settings',
  phone_calendar_create_event: 'calendar',
  phone_calendar_update_event: 'calendar',
  phone_calendar_delete_event: 'calendar_delete',
  phone_reminders_create: 'reminder',
  phone_reminders_update: 'reminder',
  mail_move: 'move_mail',
  mail_read: 'remote_read',
  mail_search: 'remote_read',
  conversation_send: 'send',
  file_transfer: 'transfer'
};

const TOOL_ACTION_IMPACTS: Record<string, ApprovalImpact> = {
  Read: 'local_read',
  Grep: 'local_read',
  Glob: 'local_read',
  Write: 'local_change',
  Edit: 'local_change',
  MultiEdit: 'local_change',
  NotebookEdit: 'local_change',
  WebFetch: 'remote_read',
  WebSearch: 'remote_read',
  kb_get: 'local_read',
  kb_search: 'local_read',
  kb_update: 'local_change',
  todo_create: 'local_change',
  todo_update: 'local_change',
  todo_complete: 'local_change',
  todo_delete: 'irreversible',
  persona_settings: 'local_change',
  phone_calendar_create_event: 'external',
  phone_calendar_update_event: 'external',
  phone_calendar_delete_event: 'irreversible',
  phone_reminders_create: 'local_change',
  phone_reminders_update: 'local_change',
  mail_move: 'external',
  mail_read: 'remote_read',
  mail_search: 'remote_read',
  conversation_send: 'send',
  file_transfer: 'external'
};

function asRecord(value: Object | undefined | null): Record<string, Object> | undefined {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return undefined;
  return value as Record<string, Object>;
}

function readText(obj: Record<string, Object> | undefined, key: string): string {
  if (!obj) return '';
  const val = obj[key];
  return typeof val === 'string' ? val : '';
}

function readTrimmed(obj: Record<string, Object> | undefined, key: string): string {
  return readText(obj, key).trim();
}

function readStringArray(obj: Record<string, Object> | undefined, key: string): string[] {
  if (!obj || !Array.isArray(obj[key])) return [];
  const out: string[] = [];
  for (const item of obj[key] as Object[]) {
    if (typeof item === 'string') out.push(item);
  }
  return out;
}

function hasField(obj: Record<string, Object> | undefined, key: string): boolean {
  return !!obj && obj[key] !== undefined;
}

function programBasename(program: string): string {
  const parts = program.split(/[\\/]/);
  const last = parts.length > 0 ? parts[parts.length - 1] : '';
  return last.replace(/\.exe$/i, '');
}

function unwrapInteraction(raw: Object | undefined | null): Record<string, Object> {
  const rec = asRecord(raw);
  if (!rec) return {};
  const nested = asRecord(rec['interaction']);
  return nested && Object.keys(nested).length > 0 ? nested : rec;
}

function isCommandPrompt(dialog: Record<string, Object> | undefined): boolean {
  if (!dialog) return false;
  return readText(dialog, 'kind') === 'command_prompt' || hasField(dialog, 'command');
}

function localPath(rawPath: Object | undefined | null): boolean {
  if (typeof rawPath !== 'string' || !rawPath.trim()) return false;
  const value = rawPath.trim().replaceAll('\\', '/');
  return !value.startsWith('//') && (/^[a-z]:\//i.test(value) || !/^[^/]+:/.test(value));
}

function localTarget(rawPath: Object | undefined | null, cwd: Object | undefined | null): boolean {
  if (!localPath(rawPath)) return false;
  const path = rawPath as string;
  const absolute = /^(?:\/|[a-z]:[\\/])/i;
  return absolute.test(path) || (localPath(cwd) && absolute.test(cwd as string));
}

function patchImpact(input: Object | undefined | null, cwd: Object | undefined | null): ApprovalImpact | undefined {
  if (typeof input !== 'string') return 'unknown';
  const lines = input.trim().split(/\r?\n/);
  const first = lines.shift();
  const last = lines.pop();
  if (first !== '*** Begin Patch' || last !== '*** End Patch') return 'unknown';
  let files = 0;
  for (const line of lines) {
    if (!line.startsWith('*** ') || line === '*** End of File') continue;
    const match = /^\*\*\* (?:(?:Add|Delete|Update) File|Move to): (.+)$/.exec(line);
    const path = match?.[1];
    if (!localTarget(path, cwd)) return 'unknown';
    files++;
  }
  return files ? undefined : 'unknown';
}

function commandImpact(words: readonly string[]): ApprovalImpact | undefined {
  if (words.length === 0) return 'unknown';
  const program = words[0];
  const args = words.slice(1);
  const verb = args[0] || '';
  const action = args[1] || '';

  if (program === 'git') {
    let i = 0;
    let configured = false;
    while (args[i] === '-C' || args[i] === '-c') {
      if (args[i] === '-C' && !localPath(args[i + 1])) return 'unknown';
      if (args[i] === '-c') configured = true;
      i += 2;
    }
    const gitVerb = args[i] || '';
    const flags = args.slice(i + 1);
    if (gitVerb === 'push') return 'push';
    if (gitVerb === 'send-email') return 'send';
    if (configured) return 'unknown';
    if (gitVerb === 'status' && flags.every((a: string) => /^(?:-s|-b|-sb|--short|--branch|--porcelain)$/.test(a))) return undefined;
    if ((gitVerb === 'diff' || gitVerb === 'log') && flags.every((a: string) => /^(?:--stat|--name-only|--oneline|--cached|--staged|-\d+)$/.test(a))) return undefined;
    return 'unknown';
  }
  if (
    (program === 'docker' && verb === 'push') ||
    (['npm', 'pnpm', 'yarn', 'cargo'].includes(program) && verb === 'publish') ||
    (program === 'gh' && verb === 'release' && action === 'create')
  ) return 'publish';
  if (
    (['vercel', 'netlify', 'firebase', 'wrangler'].includes(program) && verb === 'deploy') ||
    (program === 'kubectl' && (['apply', 'delete', 'replace', 'set'].includes(verb) ||
      (verb === 'rollout' && ['restart', 'undo', 'pause', 'resume'].includes(action)))) ||
    (program === 'terraform' && ['apply', 'destroy'].includes(verb))
  ) return 'deploy';
  if (program === 'kubectl' && verb === 'rollout' && ['status', 'history'].includes(action)) return 'remote_read';
  if (
    ['mail', 'mailx', 'sendmail'].includes(program) ||
    (['gh', 'glab'].includes(program) && ['issue', 'pr', 'mr'].includes(verb) && ['comment', 'review', 'create'].includes(action)) ||
    (program === 'lark-cli' && verb === 'im' && ['+send', '+reply'].includes(action))
  ) return 'send';
  if (program === 'echo' || program === 'pwd') return undefined;
  if (['cd', 'ls', 'cat', 'head', 'tail', 'wc', 'mkdir', 'touch'].includes(program)) {
    return args.every((arg: string) => localPath(arg)) ? undefined : 'unknown';
  }
  return 'unknown';
}

const READ_ONLY_COMMANDS: ReadonlySet<string> = new Set([
  'ls', 'cat', 'head', 'tail', 'wc', 'rg', 'grep', 'egrep', 'fgrep', 'pwd',
  'stat', 'file', 'du', 'df', 'tree', 'diff', 'cmp', 'comm', 'uniq', 'cut', 'tr',
  'nl', 'column', 'fold', 'rev', 'paste', 'expand', 'unexpand', 'od', 'hexdump',
  'xxd', 'strings', 'shasum', 'sha256sum', 'sha512sum', 'md5', 'md5sum', 'cksum',
  'readlink', 'realpath', 'basename', 'dirname', 'which', 'whereis', 'type',
  'id', 'whoami', 'uname', 'uptime', 'date', 'hostname', 'printenv', 'jq'
]);

const DESTRUCTIVE_DISK_COMMANDS: ReadonlySet<string> = new Set([
  'dd', 'mkfs', 'fdisk', 'diskutil', 'parted', 'wipefs'
]);

function unquoteRedirectTarget(raw: string): string {
  let out = '';
  for (let i = 0; i < raw.length; i++) {
    const c = raw[i];
    if (c === '\'' || c === '"') {
      const end = raw.indexOf(c, i + 1);
      if (end === -1) return raw;
      out += raw.slice(i + 1, end);
      i = end;
    } else if (c === '\\' && i + 1 < raw.length) {
      out += raw[i + 1];
      i++;
    } else {
      out += c;
    }
  }
  return out;
}

/**
 * Quote-aware scan of output redirections. Returns true when any unquoted redirect's complete
 * target word (after quote/escape removal) is not `/dev/null` or an fd descriptor (`&1`/`&2`).
 * Input redirections (`<`), heredocs, force-clobber (`>|`), and suffixed tricks fail closed.
 */
function hasUnsafeRedirect(source: string): boolean {
  let quote: string = '';
  for (let i = 0; i < source.length;) {
    const c = source[i];
    if (quote) {
      if (c === '\\') { i += 2; continue; }
      if (c === quote) quote = '';
      i++;
      continue;
    }
    if (c === '\'' || c === '"') { quote = c; i++; continue; }
    if (c === '\\') { i += 2; continue; }
    if (c === '<') return true;
    if (c !== '>') { i++; continue; }
    let j = i + 1;
    if (source[j] === '>') j++;
    if (source[j] === '|') return true;
    while (j < source.length && (source[j] === ' ' || source[j] === '\t')) j++;
    let raw = '';
    let targetQuote: string = '';
    while (j < source.length) {
      const ch = source[j];
      if (targetQuote) {
        if (ch === '\\') { raw += ch + (source[j + 1] ?? ''); j += 2; continue; }
        if (ch === targetQuote) { targetQuote = ''; j++; continue; }
        raw += ch; j++; continue;
      }
      if (ch === '\'' || ch === '"') { targetQuote = ch; j++; continue; }
      if (ch === '\\') { raw += ch + (source[j + 1] ?? ''); j += 2; continue; }
      if (ch === ' ' || ch === '\t' || ch === '\n' || ch === ';' || ch === '|' || ch === '<' || ch === '>') break;
      raw += ch; j++;
    }
    const target = unquoteRedirectTarget(raw);
    if (target !== '/dev/null' && target !== '&1' && target !== '&2') return true;
    i = j;
  }
  return false;
}

/**
 * Tokenizes literal shell commands for plain-language action summaries, allowing home-relative `~` paths
 * and output-to-null/descriptor redirects (`2>/dev/null`, `>/dev/null`, `&>/dev/null`, `2>&1`) while keeping
 * real-file redirects and substitutions on the conservative unknown path. Policy risk classification keeps
 * using the stricter `literalShellCommands`.
 */
export function literalActionCommands(source: string): string[][] | undefined {
  if (hasUnsafeRedirect(source)) return undefined;
  const tokenPattern = /[ \t]+|&&|\|\||[;|\n]|(?:\d+&?|&)?>{1,2}\s*(?:\/dev\/null|&[12])(?=$|[\s;|&<>])|(?:[\w~./:@%,+=*-]+|'[^']*'|"[^"\\$`]*"|\\[\w-])+/gy;
  const benignRedirectPattern = /^(?:\d+&?|&)?>{1,2}\s*(?:\/dev\/null|&[12])$/;
  const commands: string[][] = [];
  let words: string[] = [];
  let offset = 0;
  let match = tokenPattern.exec(source);
  while (match !== null) {
    const token = match[0];
    if (match.index !== offset) return undefined;
    offset += token.length;
    if (/^[ \t]/.test(token) || benignRedirectPattern.test(token)) {
      match = tokenPattern.exec(source);
      continue;
    }
    if (/^[;&|\n]/.test(token)) {
      if (words.length === 0) return undefined;
      commands.push(words);
      words = [];
    } else {
      const cleaned = token.replace(
        /'([^']*)'|"([^"]*)"|\\([\w-])/g,
        (_full: string, single: string, dbl: string, escaped: string): string => {
          if (single !== undefined) return single;
          if (dbl !== undefined) return dbl;
          return escaped !== undefined ? escaped : '';
        }
      );
      words.push(cleaned);
    }
    match = tokenPattern.exec(source);
  }
  if (offset !== source.length || (words.length === 0 && !source.endsWith(';'))) return undefined;
  if (words.length > 0) commands.push(words);
  return commands;
}

/**
 * Sentence-case a joined list of translated action phrases: only the first phrase keeps its leading capital;
 * later ordinary phrases drop it ("Inspect local files and display text."). Acronyms and CamelCase brands
 * ("MCP", "GitHub") keep their first letter; CJK scripts have no letter case so this is a no-op for them.
 */
export function sentenceCaseActions(labels: readonly string[]): string[] {
  const result: string[] = [];
  for (let i = 0; i < labels.length; i++) {
    const label = labels[i];
    if (i === 0 || !label) {
      result.push(label);
      continue;
    }
    const firstWord = label.split(/\s+/)[0] || label;
    if (/^[A-Z0-9]+$/.test(firstWord) || /[a-z][A-Z]/.test(firstWord)) {
      result.push(label);
    } else {
      result.push(label.charAt(0).toLowerCase() + label.slice(1));
    }
  }
  return result;
}

/**
 * Splits a shell command string into literal argv word arrays when no substitution or redirection is used.
 */
export function literalShellCommands(source: string): string[][] | undefined {
  const tokenPattern = /[ \t]+|&&|\|\||[;|\n]|(?:[\w./:@%,+=*-]+|'[^']*'|"[^"\\$`]*"|\\[\w-])+/gy;
  const commands: string[][] = [];
  let words: string[] = [];
  let offset = 0;
  let match = tokenPattern.exec(source);
  while (match !== null) {
    const token = match[0];
    if (match.index !== offset) return undefined;
    offset += token.length;
    if (/^[ \t]/.test(token)) {
      match = tokenPattern.exec(source);
      continue;
    }
    if (/^[;&|\n]/.test(token)) {
      if (words.length === 0) return undefined;
      commands.push(words);
      words = [];
    } else {
      const cleaned = token.replace(
        /'([^']*)'|"([^"]*)"|\\([\w-])/g,
        (_full: string, single: string, dbl: string, escaped: string): string => {
          if (single !== undefined) return single;
          if (dbl !== undefined) return dbl;
          return escaped !== undefined ? escaped : '';
        }
      );
      words.push(cleaned);
    }
    match = tokenPattern.exec(source);
  }
  if (offset !== source.length || (words.length === 0 && !source.endsWith(';'))) return undefined;
  if (words.length > 0) commands.push(words);
  return commands;
}

function shellImpact(source: string): ApprovalImpact | undefined {
  const normalized = source.replace(/^[ \t\n]+|[ \t\n]+$/g, '').replace(/\$\{IFS\}|\$IFS\b/g, ' ');
  const commands = literalShellCommands(normalized);
  if (!commands) return 'unknown';
  for (const words of commands) {
    const impact = commandImpact(words);
    if (impact) return impact;
  }
  return normalized !== source && source.includes('$') ? 'unknown' : undefined;
}

export function approvalCommand(raw: Object | undefined | null): string | string[] | undefined {
  const ix = unwrapInteraction(raw);
  const tool = readText(ix, 'tool_name');
  if (!asRecord(ix['gated_command']) && !SHELL_TOOLS.includes(tool)) return undefined;
  const input = asRecord(ix['tool_input']);
  if (!input) return undefined;
  if (input['command'] !== undefined && input['cmd'] !== undefined) return undefined;
  const value = input['command'] !== undefined ? input['command'] : input['cmd'];
  if (typeof value === 'string') return value;
  if (Array.isArray(value) && value.length > 0 && (value as Object[]).every((v: Object) => typeof v === 'string')) {
    return value as string[];
  }
  return undefined;
}

export function approvalImpact(raw: Object | undefined | null): ApprovalImpact | undefined {
  const ix = unwrapInteraction(raw);
  const kind = readText(ix, 'kind');
  const dialog = asRecord(ix['dialog']);
  if (kind === 'screen' && isCommandPrompt(dialog)) {
    const displayed = dialog?.['command'];
    return typeof displayed === 'string' ? (shellImpact(displayed) || 'unknown') : 'unknown';
  }
  if (kind !== 'permission') return undefined;
  if (hasField(ix, 'editable_text') || (Array.isArray(ix['sender_options']) && (ix['sender_options'] as Object[]).length > 0)) {
    return 'send';
  }
  const gated = asRecord(ix['gated_command']);
  if (gated) {
    const risk = readText(gated, 'risk');
    if (risk !== 'read' && risk !== 'write') return 'unknown';
  }
  if (ix['outward_write'] === true) return 'external';
  const tool = readText(ix, 'tool_name');
  if (tool === 'persona_settings') {
    if (Array.isArray(ix['fields']) && (ix['fields'] as Object[]).length > 0) return 'unknown';
    const dc = readText(ix, 'decision_class');
    if (dc === 'direction' || dc === 'owner_knows') return undefined;
    if (dc === 'outward') return 'external';
    if (dc === 'money' || dc === 'irreversible' || dc === 'in_person') return dc;
    return 'unknown';
  }
  const input = asRecord(ix['tool_input']);
  if (input && input['workdir'] !== undefined && !localPath(input['workdir'])) return 'unknown';
  if (input && input['cwd'] !== undefined && !localPath(input['cwd'])) return 'unknown';
  const cwd = input && input['workdir'] !== undefined ? input['workdir'] : input?.['cwd'];
  if (cwd === undefined && ix['cwd'] && !localPath(ix['cwd'])) return 'unknown';
  if (tool === 'Edit') {
    const alwaysKeys = readStringArray(ix, 'always_keys');
    for (const key of alwaysKeys) {
      const m = /^codex-(?:edit|root):(.+)$/.exec(key);
      if (m?.[1] && !localPath(m[1])) return 'external';
    }
    if (typeof input?.['old_string'] !== 'string' || typeof input?.['new_string'] !== 'string') return 'unknown';
  }
  if (['Read', 'Write', 'Edit', 'MultiEdit'].includes(tool)) return localTarget(input?.['file_path'], cwd) ? undefined : 'unknown';
  if (tool === 'NotebookEdit') return localTarget(input?.['notebook_path'], cwd) ? undefined : 'unknown';
  if (tool === 'apply_patch') return patchImpact(input?.['input'], cwd);
  if (tool === 'Grep' || tool === 'Glob') return localTarget(input?.['path'] !== undefined ? input['path'] : '.', cwd) ? undefined : 'unknown';
  if (SHELL_TOOLS.includes(tool)) {
    if (input?.['shell'] || input?.['env']) return 'unknown';
    if (input?.['cmd'] !== undefined && input?.['command'] !== undefined) return 'unknown';
    const cmd = input?.['command'] !== undefined ? input['command'] : input?.['cmd'];
    if (typeof cmd === 'string') return shellImpact(cmd);
    if (Array.isArray(cmd) && cmd.length > 0 && (cmd as Object[]).every((arg: Object) => typeof arg === 'string')) {
      const arr = cmd as string[];
      if (['sh', 'bash', '/bin/sh', '/bin/bash'].includes(arr[0]) && arr.length === 3 && /^-l?c$/.test(arr[1])) {
        return shellImpact(arr[2]);
      }
      return commandImpact(arr);
    }
    return 'unknown';
  }
  const tail = (tool.split('__').pop() || '').toLowerCase();
  if (/(^|_)(push|push_files)($|_)/.test(tail)) return 'push';
  if (/(^|_)deploy($|_)/.test(tail)) return 'deploy';
  if (/(^|_)publish($|_)/.test(tail)) return 'publish';
  if (/(^|_)(send|reply|forward|comment|post_message)($|_)/.test(tail)) return 'send';
  return 'unknown';
}

function gitWritesOutput(flags: readonly string[]): boolean {
  for (let i = 0; i < flags.length; i++) {
    const f = flags[i];
    if (/^--output=.+/.test(f) || (f === '--output' && i + 1 < flags.length)) return true;
  }
  return false;
}

function findAction(args: readonly string[]): ActionEntry {
  for (const a of args) {
    if (a === '-exec' || a === '-execdir' || a === '-ok' || a === '-okdir') return UNKNOWN_ACTION;
    if (a === '-delete') return effect('delete_files', 'irreversible');
    if (a === '-fprint' || a === '-fprint0' || a === '-fprintf' || a === '-fls') return effect('write_files', 'local_change');
  }
  return LOCAL_READ;
}

function sortAction(args: readonly string[]): ActionEntry {
  for (const a of args) {
    if (/^--compress-program(?:=|$)/.test(a)) return UNKNOWN_ACTION;
    if (/^(?:-o|--output(?:=|$))/.test(a)) return effect('write_files', 'local_change');
  }
  return LOCAL_READ;
}

function gitAction(args: readonly string[]): ActionEntry {
  let index = 0;
  while (args[index] === '-C' && args[index + 1]) index += 2;
  const rest = args.slice(index);
  const verb = rest[0] || '';
  const flags = rest.slice(1);
  switch (verb) {
    case 'push': return effect('push', 'push');
    case 'send-email': return effect('send', 'send');
    case 'fetch':
    case 'ls-remote': return REMOTE_READ;
    case 'pull': return effect('git_pull', 'external');
    case 'reset': return effect('git_reset', flags.includes('--hard') ? 'irreversible' : 'local_change');
    case 'rebase': return effect('git_rebase', 'local_change');
    case 'checkout':
    case 'switch':
      return effect('git_checkout', flags.includes('--force') || flags.includes('-f') || flags.includes('--') ? 'irreversible' : 'local_change');
    case 'clean':
      return flags.some((f: string) => f === '--force' || /^-[a-zA-Z]*f/.test(f))
        ? effect('delete_files', 'irreversible')
        : effect('git_read', 'local_read');
    case 'diff':
    case 'log':
    case 'show':
    case 'blame':
    case 'shortlog':
      return gitWritesOutput(flags) ? effect('write_files', 'local_change') : effect('git_read', 'local_read');
    case 'status':
    case 'rev-parse':
    case 'describe':
    case 'ls-files': return effect('git_read', 'local_read');
    case 'branch':
      if (flags.length === 0 || flags.every((f: string) => /^(?:-[arvl]|--all|--remotes|--list|--show-current|--contains|--no-contains|--merged|--no-merged|--sort=.*|--format=.*|-v+)$/.test(f))) {
        return effect('git_read', 'local_read');
      }
      return flags.some((f: string) => f === '-D' || f === '-d' || f === '--delete')
        ? effect('delete_files', 'irreversible')
        : effect('git_edit', 'local_change');
    case 'tag':
      if (flags.every((f: string) => /^(?:-l|--list|-n\d*|--contains|--no-contains|--merged|--no-merged|--sort=.*|--format=.*)$/.test(f))) {
        return effect('git_read', 'local_read');
      }
      return flags.some((f: string) => f === '-d' || f === '--delete')
        ? effect('delete_files', 'irreversible')
        : effect('git_edit', 'local_change');
    case 'add':
    case 'commit':
    case 'merge': return effect('git_edit', 'local_change');
    default: return UNKNOWN_ACTION;
  }
}

function shellAction(words: readonly string[]): ActionEntry {
  if (words.length === 0) return UNKNOWN_ACTION;
  const name = programBasename(words[0]);
  const args = words.slice(1);
  const verb = args[0] || '';
  const action = args[1] || '';

  if (name === 'git') return gitAction(args);
  if (['rm', 'rmdir', 'unlink', 'shred', 'srm'].includes(name)) return effect('delete_files', 'irreversible');
  if (DESTRUCTIVE_DISK_COMMANDS.has(name) || name.startsWith('mkfs.')) return effect('irreversible', 'irreversible');
  if (name === 'mv') return effect('move_files', 'local_change');
  if (['chmod', 'chown', 'chgrp'].includes(name)) return effect('file_access', 'local_change');
  if (['ssh', 'scp', 'sftp', 'rsync'].includes(name)) return effect('remote_command', 'external');
  if (name === 'curl' || name === 'wget') {
    if (
      (name === 'wget' && args.some((a: string) => /^(?:-K|--config|-i$|--input-file|-e$|--execute)/.test(a))) ||
      (name === 'curl' && args.some((a: string) => /^(?:-K|--config)/.test(a)))
    ) return UNKNOWN_ACTION;
    if (args.some((a: string) => /^(?:--(?:data|form|upload-file|json|post-|body-)|-[dFT]|-X(?!GET)|--method(?:=|$)|--request(?:=|$))/.test(a))) {
      return effect('remote_request', 'external');
    }
    if (name === 'wget' || args.some((a: string) => /^(?:-[oO]|--output|--remote-name)/.test(a))) {
      return effect('download', 'remote_read');
    }
    return REMOTE_READ;
  }
  if (
    (name === 'docker' && verb === 'push') ||
    (['npm', 'pnpm', 'yarn', 'cargo', 'gem', 'bun'].includes(name) && verb === 'publish') ||
    (name === 'twine' && verb === 'upload') ||
    (name === 'gh' && verb === 'release' && ['create', 'upload'].includes(action))
  ) return effect('publish', 'publish');
  if (
    (['vercel', 'netlify', 'firebase', 'wrangler'].includes(name) && verb === 'deploy') ||
    (name === 'kubectl' && (['apply', 'delete', 'replace', 'set', 'patch', 'scale'].includes(verb) ||
      (verb === 'rollout' && ['restart', 'undo', 'pause', 'resume'].includes(action)))) ||
    (name === 'terraform' && ['apply', 'destroy'].includes(verb)) ||
    (name === 'helm' && ['install', 'upgrade', 'uninstall'].includes(verb))
  ) return effect('deploy', 'deploy');
  if (name === 'kubectl' && (['get', 'describe', 'logs'].includes(verb) || (verb === 'rollout' && ['status', 'history'].includes(action)))) {
    return REMOTE_READ;
  }
  if (name === 'gh' || name === 'glab') {
    if (verb === 'api') {
      return args.slice(1).some((a: string) => /^(?:-[fFX]|--(?:field|raw-field|input|method))/.test(a))
        ? effect('remote_request', 'external')
        : REMOTE_READ;
    }
    if (['issue', 'pr', 'mr'].includes(verb) && ['comment', 'review', 'create', 'note'].includes(action)) return effect('send', 'send');
    if (['issue', 'pr', 'mr', 'repo', 'release', 'run'].includes(verb) && ['view', 'list', 'status', 'checks', 'diff'].includes(action)) {
      return REMOTE_READ;
    }
    if (['merge', 'close', 'reopen', 'edit', 'delete', 'update'].includes(action)) return effect('remote_change', 'external');
    return UNKNOWN_ACTION;
  }
  if (name === 'lark-cli') {
    if (verb === 'im' && /^(?:\+(?:send|reply)|\+messages-(?:send|reply)|messages\.(?:create|reply))$/.test(action)) {
      return effect('send', 'send');
    }
    if (['+search', '+fetch', '+list', '+get', 'status'].includes(action) || /(?:\.|-)(?:list|get|search)$/.test(action)) {
      return REMOTE_READ;
    }
    if (/^(?:\+(?:update|create|delete)|[\w.-]+[.-](?:update|create|delete))$/.test(action)) {
      return effect('remote_change', 'external');
    }
    return UNKNOWN_ACTION;
  }
  if (['mail', 'mailx', 'sendmail'].includes(name)) return effect('send', 'send');
  if (name === 'find') return findAction(args);
  if (name === 'sort') return sortAction(args);
  if (READ_ONLY_COMMANDS.has(name)) return LOCAL_READ;
  if (name === 'env' && args.length === 0) return LOCAL_READ;
  if (name === 'command' && (verb === '-v' || verb === '-V')) return LOCAL_READ;
  if (['mkdir', 'touch', 'cp'].includes(name)) return effect('write_files', 'local_change');
  if (name === 'echo' || name === 'printf') return effect('display_text', 'local_read');
  if (name === 'cd') return effect('change_directory', 'local_read');
  return UNKNOWN_ACTION;
}

function commandActions(ix: Record<string, Object>): ActionEntry[] {
  const command = approvalCommand(ix);
  const input = asRecord(ix['tool_input']);
  if (!command || input?.['env'] || input?.['shell']) return [UNKNOWN_ACTION];
  const wrapped = Array.isArray(command) && command.length === 3 &&
    SHELLS.includes(programBasename(command[0])) && /^-l?c$/.test(command[1]);
  const source = typeof command === 'string' ? command : wrapped ? (command as string[])[2] : undefined;
  const commands = source === undefined ? [command as string[]] : literalActionCommands(source.trim());
  if (!commands || commands.length === 0) return [UNKNOWN_ACTION];
  const hasRemoteFetch = commands.some((words: string[]) => words.length > 0 && ['curl', 'wget'].includes(programBasename(words[0])));
  const hasShellExec = commands.some((words: string[]) => words.length > 0 && SHELLS.includes(programBasename(words[0])));
  if (hasRemoteFetch && hasShellExec) return [effect('remote_command', 'irreversible')];
  const actions = commands.map(shellAction);
  return actions.length > 1 ? actions.filter((a: ActionEntry) => a.verb !== 'change_directory') : actions;
}

function patchActions(raw: Object | undefined): ActionEntry[] {
  if (typeof raw !== 'string' || !raw.trim().startsWith('*** Begin Patch\n') || !raw.trim().endsWith('\n*** End Patch')) {
    return [UNKNOWN_ACTION];
  }
  const actions: ActionEntry[] = [];
  if (/^\*\*\* Add File: /m.test(raw)) actions.push(effect('write_files', 'local_change'));
  if (/^\*\*\* Update File: /m.test(raw)) actions.push(LOCAL_CHANGE);
  if (/^\*\*\* Delete File: /m.test(raw)) actions.push(effect('delete_files', 'irreversible'));
  if (/^\*\*\* Move to: /m.test(raw)) actions.push(effect('move_files', 'local_change'));
  return actions.length > 0 ? actions : [UNKNOWN_ACTION];
}

function personaToolName(tool: string): string {
  const prefix = /^mcp__(.+?)__/.exec(tool);
  return prefix && PERSONA_SERVERS.has(prefix[1]) ? tool.slice(prefix[0].length) : tool;
}

/** Classifies a permission/approval request into plain-language verbs, highest risk impact, and complexity flag. */
export function approvalAction(raw: Object | undefined | null): ApprovalActionSummary {
  const ix = unwrapInteraction(raw);
  const tool = readText(ix, 'tool_name');
  const policyImpact = approvalImpact(ix);
  const gated = asRecord(ix['gated_command']);
  const input = asRecord(ix['tool_input']);

  let actions: ActionEntry[];
  if (hasField(ix, 'editable_text') || (Array.isArray(ix['sender_options']) && (ix['sender_options'] as Object[]).length > 0)) {
    actions = [effect('send', 'send')];
  } else if (gated || SHELL_TOOLS.includes(tool)) {
    actions = commandActions(ix);
  } else if (tool === 'apply_patch') {
    actions = patchActions(input?.['input']);
  } else {
    const name = personaToolName(tool);
    if (TOOL_ACTION_VERBS[name]) {
      actions = [effect(TOOL_ACTION_VERBS[name], TOOL_ACTION_IMPACTS[name] || 'unknown')];
    } else if (policyImpact && policyImpact !== 'unknown') {
      actions = [effect(policyImpact, policyImpact)];
    } else {
      actions = [UNKNOWN_ACTION];
    }
  }

  const verbs: string[] = [];
  const seenVerbs = new Set<string>();
  for (const a of actions) {
    if (!seenVerbs.has(a.verb)) {
      seenVerbs.add(a.verb);
      verbs.push(a.verb);
    }
  }
  if (verbs.length === 0) verbs.push('change_directory');

  const impacts = new Set<ApprovalImpact>(actions.map((a: ActionEntry) => a.impact));
  if (policyImpact && policyImpact !== 'unknown') impacts.add(policyImpact);
  if (ix['outward_write'] === true) impacts.add('external');
  const impact: ApprovalImpact = IMPACT_RANK.find((risk: ApprovalImpact) => impacts.has(risk)) || 'local_read';

  const gatedRisk = readText(gated, 'risk');
  const complex = impacts.has('unknown') || verbs.length > 2 || gatedRisk === 'unknown' ||
    (policyImpact === 'unknown' && (tool === 'Edit' || tool === 'apply_patch'));

  return { verbs, impact, complex };
}

function formatActionList(phrases: readonly string[], localeTag: string): string {
  const cased = sentenceCaseActions(phrases);
  if (cased.length === 0) return '';
  if (cased.length === 1) return cased[0];
  const locale = supportedInterfaceLocale(localeTag || 'en');
  if (locale === 'zh-Hans') return cased.join('、');
  if (locale === 'ja') return cased.join('・');
  if (cased.length === 2) return cased[0] + ' and ' + cased[1];
  return cased.slice(0, -1).join(', ') + ', and ' + cased[cased.length - 1];
}

/** Formats the static one-sentence plain-language summary for display inside the permission card. */
export function formatApprovalActionSentence(
  summary: ApprovalActionSummary,
  trFn: (key: string) => string,
  localeTag: string = 'en'
): string {
  const phrases: string[] = [];
  for (const verb of summary.verbs) {
    const key = 'approval_action_' + verb;
    const translated = trFn(key);
    phrases.push(translated !== key ? translated : trFn('approval_action_unknown'));
  }
  const joined = formatActionList(phrases, localeTag);
  if (!joined) return '';
  return trFn('approval_explain_sentence').replace('{actions}', joined);
}

/** Privacy and gating check matching `web/src/views/chat/approval-explanation.ts`. */
export function shouldFetchAiApprovalExplanation(
  raw: Object | undefined | null,
  complex: boolean,
  plainExplainEnabled: boolean
): boolean {
  if (!plainExplainEnabled || !complex) return false;
  const root = asRecord(raw);
  const ix = unwrapInteraction(raw);
  const created = readTrimmed(ix, 'created_at') || readTrimmed(root, 'created_at');
  if (!created) return false;
  if (ix['private'] === true || root?.['private'] === true) return false;
  if (ix['secret'] === true || root?.['secret'] === true) return false;
  if (hasField(ix, 'editable_text') || hasField(root, 'editable_text')) return false;
  const fields = Array.isArray(ix['fields']) ? (ix['fields'] as Object[]) : [];
  if (fields.length > 0) return false;
  return true;
}

export function approvalExplanationId(raw: Object | undefined | null, fallbackId: string = ''): string {
  const root = asRecord(raw);
  const ix = unwrapInteraction(raw);
  return readTrimmed(ix, 'mirror_of') ||
    readTrimmed(root, 'mirror_of') ||
    readTrimmed(ix, 'id') ||
    readTrimmed(root, 'id') ||
    fallbackId.trim();
}

export function approvalExplanationCreatedAt(raw: Object | undefined | null): string {
  const root = asRecord(raw);
  const ix = unwrapInteraction(raw);
  return readTrimmed(ix, 'created_at') || readTrimmed(root, 'created_at');
}

export function approvalExplanationPath(id: string, createdAt: string): string {
  const cleanId = encodeURIComponent((id || '').trim());
  const cleanCreated = encodeURIComponent((createdAt || '').trim());
  return '/api/v1/assistant/approvals/' + cleanId + '/explanation?created_at=' + cleanCreated;
}

export function approvalExplanationHeaders(manager: string, languageTag: string): Record<string, string> {
  const headers: Record<string, string> = {};
  const cleanManager = (manager || '').trim();
  if (cleanManager) headers['X-Persona-Manager'] = cleanManager;
  headers['Accept-Language'] = supportedInterfaceLocale(languageTag || 'en');
  return headers;
}

export function parseApprovalExplanationResponse(raw: Object | undefined | null): string {
  const rec = asRecord(raw);
  if (!rec) return '';
  return readTrimmed(rec, 'explanation');
}

export function parseApprovalPlainExplainConfig(
  data: Object | undefined | null,
  expectedManager: string = ''
): boolean | undefined {
  const rec = asRecord(data);
  if (!rec) return undefined;
  const manager = readTrimmed(rec, 'manager');
  const expected = expectedManager.trim();
  if (expected && manager !== expected) return undefined;
  return typeof rec['approval_plain_explain'] === 'boolean'
    ? (rec['approval_plain_explain'] as boolean)
    : undefined;
}

export function buildApprovalPlainExplainPayload(enabled: boolean): Record<string, Object> {
  const body: Record<string, Object> = {};
  body['approval_plain_explain'] = enabled;
  return body;
}

export function verifyApprovalPlainExplainResponse(
  response: Object | undefined | null,
  expectedManager: string,
  expectedValue: boolean
): boolean {
  const rec = asRecord(response);
  if (!rec) return false;
  const expected = expectedManager.trim();
  const manager = readTrimmed(rec, 'manager');
  if (expected && manager !== expected) return false;
  return rec['approval_plain_explain'] === expectedValue;
}

export interface ApprovalCommandPreview {
  readonly commandText: string;
  readonly previewText: string;
  readonly truncated: boolean;
  readonly omittedLines: number;
  readonly isArray: boolean;
  readonly isGated: boolean;
  readonly gatedRisk: string;
  readonly gatedReferences: readonly string[];
  readonly showGatedReferences: boolean;
  readonly distinctFromSubject: boolean;
}

/**
 * Complete shell command or array argv text for approval cards (`#25863`).
 * Strings stay intact (including trailing line breaks); array commands serialize via JSON so argument boundaries remain visible.
 */
export function approvalCommandText(raw: Object | undefined | null): string | undefined {
  const command = approvalCommand(raw);
  if (command === undefined) return undefined;
  return Array.isArray(command) ? JSON.stringify(command) : command;
}

/** Folds AI explanation into a compact card preview before Details opens (2 lines by default, matching `#25863`). */
export function approvalExplanationPreview(explanation: string, maxLines: number = 2): FoldCardResult {
  return foldCardText(explanation || '', { maxLines });
}

/** Whether `gated_command.references` should be rendered inside Details (`gated.script || !command`, `#25863`). */
export function shouldShowApprovalGatedReferences(raw: Object | undefined | null): boolean {
  const ix = unwrapInteraction(raw);
  const gated = asRecord(ix['gated_command']);
  if (!gated) return false;
  const refs = Array.isArray(gated['references']) ? (gated['references'] as Object[]) : [];
  const hasRefs = refs.some((v: Object) => typeof v === 'string' && v.trim().length > 0);
  if (!hasRefs) return false;
  return gated['script'] === true || approvalCommand(ix) === undefined;
}

/**
 * Extracts a bounded 4-line command preview and gated metadata for approval cards (`#25863`),
 * while preserving the complete `commandText` (including trailing line breaks) for Details.
 */
export function approvalCommandPreview(
  raw: Object | undefined | null,
  maxLines: number = 4,
  shownSubject: string = ''
): ApprovalCommandPreview | undefined {
  const ix = unwrapInteraction(raw);
  const rawCommand = approvalCommand(ix);
  const commandText = rawCommand === undefined ? undefined : (Array.isArray(rawCommand) ? JSON.stringify(rawCommand) : rawCommand);
  const gated = asRecord(ix['gated_command']);
  const gatedRisk = readTrimmed(gated, 'risk');
  const rawRefs = Array.isArray(gated?.['references']) ? (gated?.['references'] as Object[]) : [];
  const gatedReferences: string[] = [];
  for (let i = 0; i < rawRefs.length; i++) {
    const val = rawRefs[i];
    if (typeof val === 'string' && val.trim().length > 0) {
      gatedReferences.push(val.trim());
    }
  }
  const showGatedReferences = gatedReferences.length > 0 && (gated?.['script'] === true || rawCommand === undefined);
  if (commandText === undefined && !gated) return undefined;
  const effectiveText = commandText ?? '';
  const folded = foldCardText(effectiveText, { maxLines });
  const isArray = Array.isArray(rawCommand);
  const cleanShown = (shownSubject || '').trim();
  const distinctFromSubject = effectiveText.trim().length > 0 && cleanShown !== effectiveText.trim();
  return {
    commandText: effectiveText,
    previewText: folded.text,
    truncated: folded.truncated,
    omittedLines: folded.omittedLines,
    isArray,
    isGated: Boolean(gated),
    gatedRisk,
    gatedReferences,
    showGatedReferences,
    distinctFromSubject
  };
}
