// The composer's "/" list for a conversation, as the web composer offers it (web/src/lib/composer-commands.ts
// agentCommands, web/src/views/shell/chat/Composer.tsx AGENT_COMMANDS): /model and /switch open the model menu, /btw asks on
// the side, /permissions opens the permission menu, /clear clears an idle terminal Agent's context after a
// confirmation (POST /api/v1/sessions/{mid}/{sid}/clear), and /compact, /context and /loop are the Agent's own
// commands, put in the box to send as they are.

export type SlashAction = 'model' | 'switch' | 'btw' | 'permissions' | 'clear' | 'insert';

export interface SlashCommandChoice {
  readonly name: string;
  readonly detailKey: string;
  readonly action: SlashAction;
  /** What the box holds after picking it, for `insert`. */
  readonly text: string;
}

/** What the open conversation can do, read by the view from its row, its computer and the hub. */
export interface SlashContext {
  readonly assistant: boolean;
  /** A Persona conversation whose model picker is available. */
  readonly assistantPicker: boolean;
  readonly session: boolean;
  readonly features: readonly string[];
  readonly canAskSide: boolean;
  /** The permission menu is in the model chip's menu (`sessionModeAvailable(row, 'permission_mode')`). */
  readonly permissions: boolean;
  /** The session row's wire data; empty for a Persona conversation. */
  readonly data: Record<string, Object>;
  /** The row's state (working, needs_you, offline, idle, ...). */
  readonly state: string;
  /** The session's computer: online, and its `session_clear` support ('' when an older hub omits it). */
  readonly machineOnline: boolean;
  readonly machineClear: string;
}

export const SESSION_CLEAR_FEATURE: string = 'session_clear';
const CLEARABLE_TERMINAL_AGENTS: readonly string[] = ['claude', 'codex', 'agy'];

function text(data: Record<string, Object>, key: string): string {
  const v = data[key];
  return typeof v === 'string' ? v : '';
}

function flag(data: Record<string, Object>, key: string): boolean {
  return data[key] === true;
}

function capabilities(data: Record<string, Object>): Record<string, Object> | undefined {
  const v = data['capabilities'];
  return v && typeof v === 'object' && !Array.isArray(v) ? v as Record<string, Object> : undefined;
}

/** web lib/format.ts sessionCan for `send` and `terminal`. */
function can(data: Record<string, Object>, operation: string): boolean {
  if (flag(data, 'deleted')) return false;
  const caps = capabilities(data);
  if (!text(data, 'source_kind') && !caps) return true;
  return !!caps && caps[operation] === true;
}

function idle(state: string): boolean {
  return state !== 'working' && state !== 'needs_you' && state !== 'offline' && state !== 'unknown';
}

/** A terminal Agent the hub's clear takes requests for (web canRequestTerminalClear): a typed /clear always goes
 *  through it, after the confirmation, so the hub can say why it refuses instead of the words reaching the Agent. */
export function canRequestClear(ctx: SlashContext): boolean {
  const d = ctx.data;
  if (!ctx.session || ctx.assistant || !ctx.features.includes(SESSION_CLEAR_FEATURE)) return false;
  if (flag(d, 'assistant') || flag(d, 'archived') || text(d, 'source_kind') || text(d, 'read_only_reason') ||
    flag(d, 'read_only') || !text(d, 'pane_id')) return false;
  const agent = text(d, 'agent');
  if (agent && !CLEARABLE_TERMINAL_AGENTS.includes(agent)) return false;
  return can(d, 'send') && can(d, 'terminal');
}

/** Offered in the list: also an idle Agent on an online computer that supports it (web canClearTerminalSession). */
export function canClearSession(ctx: SlashContext): boolean {
  if (!canRequestClear(ctx)) return false;
  if (!ctx.machineOnline || ctx.machineClear !== '' && ctx.machineClear !== 'supported') return false;
  return idle(ctx.state);
}

/** Takes typed commands: a terminal Agent, or a writable Antigravity CLI companion (web takesTypedCommands). */
function takesTypedCommands(d: Record<string, Object>): boolean {
  if (flag(d, 'assistant')) return false;
  const source = text(d, 'source_kind');
  if (!source) return true;
  return source === 'runtime' && text(d, 'agent') === 'agy' && !text(d, 'host') && can(d, 'send');
}

/** Claude Code's terminal (web claudeTerminal). */
function claudeTerminal(d: Record<string, Object>): boolean {
  if (flag(d, 'assistant') || text(d, 'source_kind')) return false;
  const agent = text(d, 'agent');
  return !agent || agent === 'claude';
}

/** Claude Code, which takes /loop (web hasLoop). */
function hasLoop(d: Record<string, Object>): boolean {
  const agent = text(d, 'agent');
  return (!agent || agent === 'claude') && !text(d, 'source_kind').startsWith('codex');
}

/** Every command the conversation offers, in the web palette's order. */
export function allSlashCommands(ctx: SlashContext): SlashCommandChoice[] {
  const out: SlashCommandChoice[] = [];
  const d = ctx.data;
  const agentSession = ctx.session && !ctx.assistant;
  if (ctx.assistant ? ctx.assistantPicker : ctx.session) {
    out.push({ name: '/model', detailKey: 'slash_model_detail', action: 'model', text: '' });
  }
  const switchOk = ctx.assistant ? ctx.assistantPicker
    : ctx.features.includes('engine_switch') || ctx.features.includes('launcher_switch');
  if (switchOk) out.push({ name: '/switch', detailKey: 'slash_switch_detail', action: 'switch', text: '' });
  if (ctx.canAskSide) out.push({ name: '/btw', detailKey: 'btw_desc', action: 'btw', text: '' });
  if (agentSession && takesTypedCommands(d)) {
    out.push({ name: '/compact', detailKey: 'slash_compact_detail', action: 'insert', text: '/compact' });
  }
  if (agentSession && claudeTerminal(d)) {
    out.push({ name: '/context', detailKey: 'slash_context_detail', action: 'insert', text: '/context' });
  }
  if (ctx.permissions) out.push({ name: '/permissions', detailKey: 'slash_permissions_detail', action: 'permissions', text: '' });
  if (agentSession && hasLoop(d)) out.push({ name: '/loop', detailKey: 'slash_loop_detail', action: 'insert', text: '/loop ' });
  if (canClearSession(ctx)) out.push({ name: '/clear', detailKey: 'slash_clear_detail', action: 'clear', text: '' });
  return out;
}

/** The list under a draft that is "/" and part of one word. */
export function matchingSlashCommands(ctx: SlashContext, draft: string): SlashCommandChoice[] {
  if (!draft || !draft.startsWith('/') || draft.includes('\n') || draft.includes(' ')) return [];
  const needle = draft.slice(1).toLowerCase();
  return allSlashCommands(ctx).filter((cmd: SlashCommandChoice) => cmd.name.slice(1).startsWith(needle));
}

/** A typed command sent with the send button that the app answers itself (/clear, /permissions), not the Agent. */
export function typedLocalCommand(ctx: SlashContext, draft: string): SlashCommandChoice | undefined {
  const word = draft.trim().toLowerCase();
  if (word === '/clear') {
    return canRequestClear(ctx) ? { name: '/clear', detailKey: 'slash_clear_detail', action: 'clear', text: '' } : undefined;
  }
  if (word !== '/permissions') return undefined;
  return allSlashCommands(ctx).find((cmd: SlashCommandChoice) => cmd.name === word);
}
