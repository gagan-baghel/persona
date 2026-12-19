import type { JsonObject, JsonValue, ToolInspectionStep, TranscriptItem } from './Domain';
import { legacyProduct } from './WireCompatibility.ts';

const personaTool = new RegExp('^mcp__(?:plugin_)?(?:persona|' + legacyProduct + ')__([a-z][a-z0-9_]*)$');
const singlePersonaTool = new RegExp('^mcp_(?:persona|' + legacyProduct + ')(?:_[0-9a-fA-F]{8,16})?_([a-z][a-z0-9_]*)$');

function record(value: JsonValue | undefined): JsonObject | undefined {
  return value !== null && typeof value === 'object' && !Array.isArray(value) ? value as JsonObject : undefined;
}

function text(value: JsonValue | undefined): string {
  return typeof value === 'string' ? value.trim() : '';
}

function parsed(value: string): JsonObject | undefined {
  if (!value.trimStart().startsWith('{')) return undefined;
  try { return record(JSON.parse(value) as JsonValue); } catch (_) { return undefined; }
}

function roleHandle(value: JsonValue | undefined): string | undefined {
  return typeof value === 'string' && /^@?[a-z0-9_-]+$/.test(value) ? value.replace(/^@/, '') : undefined;
}

export function collaborationToolName(item: TranscriptItem): string | undefined {
  const name = text(item.tool_name ?? item.tool ?? item.name);
  const tool = personaTool.exec(name)?.[1] ?? singlePersonaTool.exec(name)?.[1] ?? name;
  return tool === 'task_spawn' || tool === 'agent_start' || tool === 'task_plan' ? tool : undefined;
}

/** The empty handle is a delegation with an automatically selected role. */
export function collaborationHandle(item: TranscriptItem): string | undefined {
  const tool = collaborationToolName(item);
  const input = record(item.tool_input ?? item.input);
  if (tool === 'task_spawn') return roleHandle(input?.tier) ?? '';
  if (tool === 'agent_start') return roleHandle(input?.tier);
  if (tool === 'task_plan' && Array.isArray(input?.tasks) && input.tasks.length === 1) {
    return roleHandle(record(input.tasks[0])?.tier);
  }
  return undefined;
}

/**
 * A successfully launched spawn stands for its child and keeps one standalone card. A plan or Agent-start attempt,
 * a spawn still running and a failed retry stay in the work summary with their inspectable input and result.
 */
export function standaloneCollaborationStep(use: TranscriptItem, result: TranscriptItem | null): boolean {
  return collaborationToolName(use) === 'task_spawn' && result !== null && result.is_error !== true;
}

export interface CollaborationCall {
  readonly handle: string;
  readonly presetDisplayName: string;
  readonly engine: string;
  readonly description: string;
  readonly status: 'running' | 'done' | 'failed';
  readonly model: string;
  readonly speed: string;
  readonly machine: string;
  readonly session: string;
  readonly todo: string;
  readonly resultText: string;
  readonly reports: string[];
}

export function collaborationCall(step: ToolInspectionStep, handle: string): CollaborationCall {
  const input = record(step.use.tool_input ?? step.use.input);
  const task = Array.isArray(input?.tasks) ? record(input.tasks[0]) : undefined;
  const raw = step.result?.text || '';
  const candidate = parsed(raw);
  const session = text(candidate?.session_id);
  const receipt = session ? candidate : undefined;
  const launch = record(receipt?.launch);
  const reports = step.reports.map(item => text(record(item.task)?.detail) || text(item.text)).filter(value => !!value);
  const reportStatus = text(record(step.reports[step.reports.length - 1]?.task)?.status);
  return {
    handle: text(launch?.preset) || handle,
    presetDisplayName: text(launch?.preset_display_name),
    engine: text(launch?.agent) || text(launch?.runtime) || text(launch?.legacy_launcher),
    description: text(input?.toolSummary) || text(input?.title) || text(input?.description) || text(input?.prompt) ||
      text(task?.title) || text(task?.description) || text(task?.prompt),
    status: step.failed || reportStatus === 'failed' || reportStatus === 'stopped' ? 'failed' :
      step.running || reportStatus === 'running' ? 'running' : 'done',
    model: text(launch?.actual_model) || text(launch?.model) || text(input?.model),
    speed: text(launch?.speed) || text(input?.speed),
    machine: text(receipt?.machine_id), session, todo: text(receipt?.todo_id),
    resultText: receipt ? '' : raw,
    reports,
  };
}
