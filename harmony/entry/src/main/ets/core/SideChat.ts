// Pure logic for Assistant read-only side chats (#21873) and Agent side chats (#19005).
// Kept ArkTS-compatible and host-testable without OHOS UI dependencies.

export const SIDE_CHAT_FEATURE: string = 'session_side';
export const ASSISTANT_ASIDE_FEATURE: string = 'assistant_aside';
export const ASIDE_ORIGIN: string = 'aside';
export const SIDE_TEXT_MAX: number = 32000;

export interface SideChatEligibility {
  assistant: boolean;
  archived?: boolean;
  deleted?: boolean;
  starting?: boolean;
  guest?: boolean;
  space?: string;
  origin?: string;
  meeting?: boolean;
  isSubagent?: boolean;
  isBackgroundSupervisor?: boolean;
  sourceKind?: string;
  agent?: string;
  launcher?: string;
  sessionId: string;
  machineId?: string;
  foldedUnder?: string;
  viewerRole?: string;
}

export interface SideChatTarget {
  assistant: boolean;
  sessionId: string;
  machineId: string;
  foldedUnder?: string;
}

export interface SideChatResult {
  sessionId: string;
  sendError: string;
}

export interface SidePromptValidation {
  valid: boolean;
  trimmed: string;
  errorKey: string;
}

export function isAside(assistant: boolean | undefined, origin: string | undefined): boolean {
  return assistant !== false && (origin || '').trim() === ASIDE_ORIGIN;
}

export function isSupportedAsideEngine(agent: string = '', launcher: string = '', sourceKind: string = ''): boolean {
  if ((sourceKind || '').trim() === 'runtime') return false;
  const rawAgent = (agent || '').trim().toLowerCase().replace(/[\s._-]+/g, '');
  const rawLauncher = (launcher || '').trim().toLowerCase().replace(/[\s._-]+/g, '');
  const candidate = rawAgent || rawLauncher;
  if (!candidate) return true;
  if (candidate === 'claude' || candidate === 'claudecode') return true;
  if (candidate === 'codex' || candidate === 'codexapp' || candidate === 'codexcli') return true;
  if (candidate.startsWith('claude') || candidate.startsWith('codex')) return true;
  return false;
}

export function canAskOnTheSide(input: SideChatEligibility | undefined, features: readonly string[]): boolean {
  if (!input || !input.sessionId) return false;
  if (input.archived || input.deleted || input.starting) return false;
  const role = (input.viewerRole || '').trim().toLowerCase();
  if (role === 'answer_only' || role === 'read_only') return false;

  if (input.assistant) {
    if (!features.includes(ASSISTANT_ASIDE_FEATURE)) return false;
    if (input.guest) return false;
    if ((input.space || '').trim().length > 0) return false;
    if (input.meeting) return false;
    if (input.isBackgroundSupervisor) return false;
    const origin = (input.origin || '').trim();
    if (origin === 'inbox' || origin === ASIDE_ORIGIN || origin === 'task' || origin === 'meeting') return false;
    return isSupportedAsideEngine(input.agent, input.launcher, input.sourceKind);
  }

  if (!features.includes(SIDE_CHAT_FEATURE)) return false;
  if (input.isSubagent) return false;
  if (input.sessionId.includes('@')) return false;
  return (input.machineId || '').trim().length > 0;
}

export function sideChatPath(target: SideChatTarget): string {
  if (target.assistant) {
    return '/api/v1/assistant/conversations/' + encodeURIComponent(target.sessionId) + '/aside';
  }
  return '/api/v1/sessions/' + encodeURIComponent(target.machineId) + '/' + encodeURIComponent(target.sessionId) + '/fork';
}

export function validateSidePrompt(rawText: string): SidePromptValidation {
  const trimmed = (rawText || '').trim();
  if (!trimmed) return { valid: false, trimmed: '', errorKey: 'side_chat_text_required' };
  const runeCount = Array.from(trimmed).length;
  if (runeCount > SIDE_TEXT_MAX) return { valid: false, trimmed, errorKey: 'side_chat_text_too_long' };
  return { valid: true, trimmed, errorKey: '' };
}

export function buildSideChatPayload(
  assistant: boolean,
  text: string,
  lang: string,
  clientMsgId: string,
  machineId: string = ''
): Record<string, Object> {
  const payload: Record<string, Object> = {};
  if (!assistant) payload['side'] = true;
  payload['text'] = text.trim();
  if (lang.trim()) payload['lang'] = lang.trim();
  if (clientMsgId.trim()) payload['client_msg_id'] = clientMsgId.trim();
  if (assistant && machineId.trim()) payload['machine_id'] = machineId.trim();
  return payload;
}

export function parseSideChatResult(raw: Record<string, Object>): SideChatResult {
  const sid = typeof raw['session_id'] === 'string' ? (raw['session_id'] as string).trim() : '';
  const sendError = typeof raw['send_error'] === 'string' ? (raw['send_error'] as string).trim() : '';
  return { sessionId: sid, sendError };
}

export function sideParentOf(target: SideChatTarget): string {
  return (target.foldedUnder || '').trim() || target.sessionId;
}

export function mapSideChatError(status: number, code: string, userMessage: string, assistant: boolean): string {
  const normalizedCode = (code || '').trim().toLowerCase();
  if (normalizedCode === 'aside_text_required') return 'side_chat_text_required';
  if (normalizedCode === 'aside_text_too_long' || normalizedCode === 'side_text_too_long') return 'side_chat_text_too_long';
  if (normalizedCode === 'aside_unsupported') return 'side_chat_aside_unsupported';
  if (normalizedCode === 'side_unsupported') return 'side_chat_side_unsupported';
  if (status === 409) return assistant ? 'side_chat_aside_unsupported' : 'side_chat_side_unsupported';
  if (status === 403) return 'permission_denied';
  if (userMessage && userMessage.trim()) return userMessage.trim();
  return 'side_chat_failed';
}

export function buildSideQuoteContextJson(
  sideTitle: string,
  sideSessionId: string,
  sideMachineId: string,
  replyText: string,
  prefixLabel: string
): string {
  const title = sideTitle.trim() ? prefixLabel + ' · ' + sideTitle.trim() : prefixLabel;
  const ref: Record<string, Object> = {};
  ref['kind'] = 'quote';
  ref['title'] = title;
  ref['url'] = '';
  ref['msg'] = sideSessionId;
  ref['part'] = 'selection';
  ref['text'] = replyText.trim();
  if (sideMachineId) ref['machine_id'] = sideMachineId;
  const envelope: Record<string, Object> = {};
  envelope['contexts'] = [ref];
  return JSON.stringify(envelope);
}

/** Parses `/btw <optional question>` while rejecting `/btween`, inline `/btw`, and other slash commands (#25701). */
export function btwQuestion(text: string): string | undefined {
  const match = /^\/btw(?:\s+([\s\S]*))?$/i.exec((text || '').trim());
  if (!match) return undefined;
  return (match[1] ?? '').trim();
}

export function promoteSideQuestionPath(assistant: boolean, machineId: string, sessionId: string): string {
  if (assistant) {
    return '/api/v1/assistant/conversations/' + encodeURIComponent(sessionId) + '/aside/promote';
  }
  return '/api/v1/sessions/' + encodeURIComponent(machineId) + '/' + encodeURIComponent(sessionId) + '/fork';
}

export function promoteSideQuestionBody(assistant: boolean): Record<string, Object> {
  if (assistant) return {};
  const body: Record<string, Object> = {};
  body['promote_side'] = true;
  return body;
}

export type PointerInputSource = 'unknown' | 'mouse' | 'touch' | 'pen';

/**
 * Follows recent pointer input before implicitly restoring composer focus (#25719):
 * mouse/trackpad enables implicit focus restoration; touch/pen prevents popping open the soft keyboard.
 */
export function pointerAllowsFocusRestore(
  latestSource: PointerInputSource,
  initialFinePointer: boolean = false
): boolean {
  if (latestSource === 'mouse') return true;
  if (latestSource === 'touch' || latestSource === 'pen') return false;
  return initialFinePointer;
}

export interface SideQuestionQuote {
  readonly id?: string;
  readonly text: string;
  readonly from: string;
  readonly sourceUrl?: string;
  readonly sourceLabel?: string;
  readonly messageId?: string;
}

export interface SideQuestionTab {
  readonly id: string;
  readonly isDraft: boolean;
  readonly sourceSessionId: string;
}

export interface SideQuestionDraftState {
  readonly id: string;
  readonly question: string;
  readonly quotes: readonly SideQuestionQuote[];
}

export function buildSideSourceUrl(
  isAssistant: boolean,
  machineId: string,
  sessionId: string,
  itemId: string = ''
): string {
  const cleanSession = (sessionId || '').trim();
  if (!cleanSession) return '';
  const base = isAssistant
    ? '/persona/' + encodeURIComponent(cleanSession)
    : '/s/' + encodeURIComponent((machineId || '').trim()) + '/' + encodeURIComponent(cleanSession);
  const cleanItem = (itemId || '').trim();
  return cleanItem ? base + '?at=' + encodeURIComponent(cleanItem) : base;
}

export function formatSideQuestionQuoteBlock(quote: SideQuestionQuote): string {
  const lines: string[] = [];
  if (quote.sourceUrl) {
    const label = (quote.sourceLabel || quote.from || quote.sourceUrl).replace(/[\[\]]/g, '').trim();
    lines.push('> [' + (label || quote.sourceUrl) + '](' + quote.sourceUrl + ')');
  } else if (quote.from.trim()) {
    lines.push('> **' + quote.from.trim() + '**');
  }
  const quotedLines = (quote.text || '').replace(/\r\n/g, '\n').split('\n');
  for (let i = 0; i < quotedLines.length; i++) {
    lines.push('> ' + quotedLines[i]);
  }
  return lines.join('\n');
}

export function formatSideQuestionPrompt(question: string, quotes: readonly SideQuestionQuote[]): string {
  const trimmedQ = (question || '').trim();
  const quoteBlocks: string[] = [];
  for (let i = 0; i < quotes.length; i++) {
    if ((quotes[i].text || '').trim()) {
      quoteBlocks.push(formatSideQuestionQuoteBlock(quotes[i]));
    }
  }
  if (quoteBlocks.length === 0) return trimmedQ;
  if (!trimmedQ) return quoteBlocks.join('\n\n');
  return quoteBlocks.join('\n\n') + '\n\n' + trimmedQ;
}

/**
 * Pure per-conversation tab and draft store for closeable side-question tabs (#25701, #25802).
 * Closing a tab removes it from the open tab strip without deleting any server conversation or saved draft.
 */
export class SideQuestionTabBook {
  private openTabs: Map<string, readonly SideQuestionTab[]> = new Map();
  private savedDrafts: Map<string, readonly SideQuestionTab[]> = new Map();
  private draftStates: Map<string, SideQuestionDraftState> = new Map();

  private scopeKey(ownerKey: string, machineId: string, parentId: string): string {
    return ownerKey + '\0' + machineId + '\0' + parentId;
  }

  tabsFor(ownerKey: string, machineId: string, parentId: string): readonly SideQuestionTab[] {
    return this.openTabs.get(this.scopeKey(ownerKey, machineId, parentId)) || [];
  }

  draftsFor(ownerKey: string, machineId: string, parentId: string): readonly SideQuestionTab[] {
    return this.savedDrafts.get(this.scopeKey(ownerKey, machineId, parentId)) || [];
  }

  draftState(draftId: string): SideQuestionDraftState | undefined {
    return this.draftStates.get(draftId);
  }

  rememberTab(
    ownerKey: string,
    machineId: string,
    parentId: string,
    id: string,
    isDraft: boolean = false,
    sourceSessionId: string = ''
  ): void {
    const key = this.scopeKey(ownerKey, machineId, parentId);
    const current = this.openTabs.get(key) || [];
    if (!current.some((tab: SideQuestionTab) => tab.id === id)) {
      const entry: SideQuestionTab = { id, isDraft, sourceSessionId };
      this.openTabs.set(key, current.concat([entry]));
      if (isDraft) {
        const drafts = this.savedDrafts.get(key) || [];
        if (!drafts.some((tab: SideQuestionTab) => tab.id === id)) {
          this.savedDrafts.set(key, drafts.concat([entry]));
        }
      }
    }
  }

  openNewDraftTab(
    ownerKey: string,
    machineId: string,
    parentId: string,
    sourceSessionId: string,
    draftId: string,
    quote?: SideQuestionQuote,
    initialQuestion: string = ''
  ): string {
    const quotes: SideQuestionQuote[] = quote && quote.text.trim()
      ? [{
          id: quote.id || ('q:' + draftId + ':0'),
          text: quote.text,
          from: quote.from,
          sourceUrl: quote.sourceUrl,
          sourceLabel: quote.sourceLabel,
          messageId: quote.messageId
        }]
      : [];
    this.draftStates.set(draftId, { id: draftId, question: initialQuestion, quotes });
    this.rememberTab(ownerKey, machineId, parentId, draftId, true, sourceSessionId);
    return draftId;
  }

  updateDraftQuestion(draftId: string, question: string): void {
    const existing = this.draftStates.get(draftId);
    if (!existing) {
      this.draftStates.set(draftId, { id: draftId, question, quotes: [] });
      return;
    }
    this.draftStates.set(draftId, { id: draftId, question, quotes: existing.quotes });
  }

  removeDraftQuote(draftId: string, index: number): void {
    const existing = this.draftStates.get(draftId);
    if (!existing || index < 0 || index >= existing.quotes.length) return;
    const nextQuotes = existing.quotes.filter((_q: SideQuestionQuote, idx: number) => idx !== index);
    this.draftStates.set(draftId, { id: draftId, question: existing.question, quotes: nextQuotes });
  }

  closeTab(ownerKey: string, machineId: string, parentId: string, id: string): string | undefined {
    const key = this.scopeKey(ownerKey, machineId, parentId);
    const remaining = (this.openTabs.get(key) || []).filter((tab: SideQuestionTab) => tab.id !== id);
    this.openTabs.set(key, remaining);
    return remaining.length > 0 ? remaining[remaining.length - 1].id : undefined;
  }

  replaceDraftTab(
    ownerKey: string,
    machineId: string,
    parentId: string,
    draftId: string,
    sessionId: string
  ): void {
    const key = this.scopeKey(ownerKey, machineId, parentId);
    const updated = (this.openTabs.get(key) || []).map((tab: SideQuestionTab): SideQuestionTab =>
      tab.id === draftId ? { id: sessionId, isDraft: false, sourceSessionId: '' } : tab
    );
    this.openTabs.set(key, updated);
    const drafts = (this.savedDrafts.get(key) || []).filter((tab: SideQuestionTab) => tab.id !== draftId);
    this.savedDrafts.set(key, drafts);
    this.draftStates.delete(draftId);
  }

  clearAll(): void {
    this.openTabs.clear();
    this.savedDrafts.clear();
    this.draftStates.clear();
  }
}
