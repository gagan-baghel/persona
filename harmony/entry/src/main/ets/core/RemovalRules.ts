/**
 * Pure policy & wire parsing rules for `machine-remove` and
 * `assistant-conversation-delete` (#24997 / #25118).
 *
 * Matches `apple/Shared/Removal.swift`, `MachineRemovalView.swift`,
 * and `ConversationDeleteView.swift` with zero ArkUI imports.
 */

export const MACHINE_REMOVE_FEATURE = 'machine_remove';
export const ASSISTANT_CONVERSATION_DELETE_FEATURE = 'assistant_conversation_delete';

export interface MachineRemovalTarget {
  readonly id: string;
  readonly kind: string;
  readonly linkSwitchRunning?: boolean;
}

export interface ConversationDeleteTarget {
  readonly conversationId: string;
  readonly machineId?: string;
  readonly kind?: string;
  readonly assistant?: boolean;
  readonly isMain?: boolean;
  readonly isBackgroundSupervisor?: boolean;
  readonly isDirectionLead?: boolean;
  readonly state?: string;
  readonly status?: string;
  readonly busy?: boolean;
  readonly starting?: boolean;
  readonly listWaiting?: boolean;
  readonly pendingInteractions?: number;
  readonly queued?: boolean;
  readonly queuedRelayed?: number;
  readonly backgroundWaiting?: boolean;
  readonly compactionState?: string;
  readonly working?: boolean;
  readonly deleted?: boolean;
}

export interface MachineRemoveResult {
  readonly deleted: boolean;
  readonly restartRequired: boolean;
  readonly offline: boolean;
  readonly hub: boolean;
}

export interface ConversationDeleteResult {
  readonly deleted: boolean;
  readonly alreadyDeleted: boolean;
}

export interface RemovalErrorResolution {
  readonly code: string;
  readonly messageKey: string;
  readonly isIdempotentSuccess: boolean;
}

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function readText(rec: Record<string, Object>, key: string): string {
  const value = rec[key];
  return typeof value === 'string' ? value.trim() : '';
}

function readBool(rec: Record<string, Object>, key: string): boolean {
  return rec[key] === true;
}

function readNumber(rec: Record<string, Object>, key: string): number {
  const value = rec[key];
  return typeof value === 'number' && Number.isFinite(value) ? value : 0;
}

export function canRemoveMachine(
  features: readonly string[],
  machine: MachineRemovalTarget | undefined | null,
  isDemo: boolean = false
): boolean {
  if (isDemo || !machine || !machine.id.trim()) return false;
  if (!features.includes(MACHINE_REMOVE_FEATURE)) return false;
  if ((machine.kind || '').trim().toLowerCase() === 'hub') return false;
  if (machine.linkSwitchRunning === true) return false;
  return true;
}

export function isMachineRemovalVisible(
  features: readonly string[],
  machine: MachineRemovalTarget | undefined | null,
  isDemo: boolean = false
): boolean {
  if (isDemo || !machine || !machine.id.trim()) return false;
  if (!features.includes(MACHINE_REMOVE_FEATURE)) return false;
  if ((machine.kind || '').trim().toLowerCase() === 'hub') return false;
  return true;
}

export function machineRemoveDisabledReason(machine: MachineRemovalTarget | undefined | null): string {
  if (!machine) return '';
  if ((machine.kind || '').trim().toLowerCase() === 'hub') return 'removal_hub_protected';
  if (machine.linkSwitchRunning === true) return 'removal_link_switch_in_progress';
  return '';
}

export function machineRemovePath(machineId: string): string {
  return '/api/v1/machines/' + encodeURIComponent(machineId.trim());
}

export function canDeleteAssistantConversation(
  features: readonly string[],
  target: ConversationDeleteTarget | undefined | null,
  isDemo: boolean = false
): boolean {
  if (isDemo || !target || !target.conversationId.trim()) return false;
  if (target.machineId !== undefined && !target.machineId.trim()) return false;
  if (!features.includes(ASSISTANT_CONVERSATION_DELETE_FEATURE)) return false;
  if (target.kind && target.kind !== 'conversation') return false;
  if (target.assistant === false) return false;
  if (target.deleted === true) return false;
  if (target.isMain === true) return false;
  if (target.isBackgroundSupervisor === true) return false;
  if (target.isDirectionLead === true) return false;
  if (
    target.busy === true ||
    target.starting === true ||
    target.listWaiting === true ||
    (target.pendingInteractions !== undefined && target.pendingInteractions > 0) ||
    target.queued === true ||
    (target.queuedRelayed !== undefined && target.queuedRelayed > 0) ||
    target.backgroundWaiting === true ||
    (target.compactionState || '').trim().toLowerCase() === 'running' ||
    target.working === true
  ) {
    return false;
  }
  const st = (target.state || '').trim().toLowerCase();
  const status = (target.status || '').trim().toLowerCase();
  if (['working', 'running', 'streaming', 'thinking', 'queued', 'starting', 'needs_you', 'needs-you', 'blocked', 'busy', 'active'].includes(st)) return false;
  if (['working', 'running', 'streaming', 'thinking', 'queued', 'starting', 'needs_you', 'needs-you', 'blocked', 'busy', 'active'].includes(status)) return false;
  return true;
}

export function isDeletedConversation(rowOrData: Object | undefined | null): boolean {
  if (!rowOrData || typeof rowOrData !== 'object') return false;
  const obj = rowOrData as Record<string, Object>;
  const directData = typeof obj['data'] === 'function'
    ? (obj as { data: () => Record<string, Object> }).data()
    : obj;
  return directData['deleted'] === true;
}

export function filterOutDeletedConversations<T>(
  items: readonly T[],
  readRowData: (item: T) => Object | undefined | null
): T[] {
  return items.filter((item: T) => !isDeletedConversation(readRowData(item)));
}

export function assistantConversationDeletePath(conversationId: string): string {
  return '/api/v1/assistant/conversations/' + encodeURIComponent(conversationId.trim());
}

export function buildAssistantConversationDeleteBody(machineId: string): Record<string, Object> {
  return { machine_id: machineId.trim() };
}

export function parseMachineRemoveResult(raw: Object | undefined | null): MachineRemoveResult {
  const rec = asRecord(raw);
  const restart = asRecord(rec['restart']);
  return {
    deleted: readBool(rec, 'deleted') || readBool(rec, 'ok'),
    restartRequired: readBool(restart, 'required') || readBool(rec, 'restart_required'),
    offline: readBool(rec, 'offline'),
    hub: readBool(rec, 'hub')
  };
}

export function parseConversationDeleteResult(raw: Object | undefined | null): ConversationDeleteResult {
  const rec = asRecord(raw);
  const code = readText(rec, 'code');
  const already = code === 'conversation_deleted';
  return {
    deleted: already || readBool(rec, 'deleted') || readBool(rec, 'ok'),
    alreadyDeleted: already
  };
}

export function mapRemovalError(
  err: Object | undefined | null,
  kind: 'machine' | 'conversation'
): RemovalErrorResolution {
  const rec = asRecord(err);
  const status = readNumber(rec, 'status');
  const code = readText(rec, 'code') || readText(rec, 'message');
  const normalized = code.toLowerCase();

  if (kind === 'machine') {
    if (normalized === 'link_switch_in_progress' || (status === 409 && normalized.includes('link_switch'))) {
      return {
        code: 'link_switch_in_progress',
        messageKey: 'removal_link_switch_in_progress',
        isIdempotentSuccess: false
      };
    }
    if (normalized === 'hub_protected' || normalized === 'is_hub' || normalized === 'cannot_remove_hub') {
      return {
        code: normalized || 'hub_protected',
        messageKey: 'removal_hub_protected',
        isIdempotentSuccess: false
      };
    }
    return {
      code: normalized || 'failed',
      messageKey: 'removal_machine_failed',
      isIdempotentSuccess: false
    };
  }

  if (normalized === 'conversation_deleted') {
    return {
      code: 'conversation_deleted',
      messageKey: 'conversation_deleted_notice',
      isIdempotentSuccess: true
    };
  }
  if (normalized === 'conversation_busy' || normalized === 'working' || normalized === 'queued' || status === 409) {
    return {
      code: normalized || 'conversation_busy',
      messageKey: 'conversation_delete_busy',
      isIdempotentSuccess: false
    };
  }
  if (['main_conversation', 'background_supervisor', 'direction_lead', 'protected'].includes(normalized)) {
    return {
      code: normalized,
      messageKey: 'conversation_delete_protected',
      isIdempotentSuccess: false
    };
  }
  return {
    code: normalized || 'failed',
    messageKey: 'conversation_delete_failed',
    isIdempotentSuccess: false
  };
}
