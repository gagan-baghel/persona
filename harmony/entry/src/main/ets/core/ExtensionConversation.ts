export interface ConversationIntent {
  readonly scope: string;
  readonly object_ref: string;
  readonly context_ref?: string;
  readonly prompt_id?: string;
  readonly presentation?: 'adaptive' | 'panel' | 'sheet' | 'page';
}

export interface ExtensionConversationOrigin {
  readonly profileId: string;
  readonly managerId: string;
  readonly extensionId: string;
  readonly uiId: string;
}

export interface ExtensionConversation {
  readonly origin: ExtensionConversationOrigin;
  readonly intent: ConversationIntent;
  draft: string;
  isCurrent(): boolean;
  openBoundSession(machine: string, session: string): Promise<boolean>;
}

export interface ExtensionConversationHost {
  readonly presentation: 'page' | 'sheet';
  available(origin: ExtensionConversationOrigin): boolean;
  open(conversation: ExtensionConversation): boolean;
  close(conversation: ExtensionConversation): void;
}

const workspaceId = /^[a-z0-9][a-z0-9_-]{0,31}$/;
const intentFields = ['scope', 'object_ref', 'context_ref', 'prompt_id', 'presentation'];

export function validConversationOrigin(origin: ExtensionConversationOrigin): boolean {
  return !!origin.profileId.trim() && !!origin.managerId.trim() && workspaceId.test(origin.extensionId) && workspaceId.test(origin.uiId);
}

export function parseConversationIntent(result: Record<string, Object>): ConversationIntent | undefined {
  const raw = result['conversation'];
  if (!raw || typeof raw !== 'object' || Array.isArray(raw) ||
    Object.keys(result).some(key => key === 'open_url' || key === 'push' || key === 'pop')) return undefined;
  const intent = raw as ConversationIntent;
  const fields = Object.keys(raw);
  if (fields.some(key => !intentFields.includes(key))) return undefined;
  if (typeof intent.scope !== 'string' || !workspaceId.test(intent.scope) ||
    typeof intent.object_ref !== 'string' || !/^obj_[0-9a-f]{4,64}$/.test(intent.object_ref)) return undefined;
  if (fields.includes('context_ref') && (typeof intent.context_ref !== 'string' || !/^ctx_[0-9a-f]{4,64}$/.test(intent.context_ref))) return undefined;
  if (fields.includes('prompt_id') && (typeof intent.prompt_id !== 'string' || !workspaceId.test(intent.prompt_id))) return undefined;
  if (fields.includes('presentation') && (typeof intent.presentation !== 'string' || !['adaptive', 'panel', 'sheet', 'page'].includes(intent.presentation))) return undefined;
  return intent;
}
