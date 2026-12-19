/** Pure payload parser and inline confirmation state machine for AgentUIExtensionAbility cards. */

import { parseXiaoYiUri } from './XiaoYiRoutes';
import {
  buildQuestionResolutionPayload,
  containsSecretOrCredentialText,
  evaluateInteractiveApprovalSafety,
  nextQuestionConfirmStep,
  nextWatchToggleState,
  normalizeCardRiskLevel,
  normalizeWatchCardStatus,
  parseDiffPreviewLines,
  parsePlanSteps,
  parseQuestionOptions,
  redactPreviewTokens
} from './XiaoYiInteractiveCardState';
import type {
  QuestionConfirmStep,
  WatchToggleState,
  WatchToggleStep,
  XiaoYiCardDiffLine,
  XiaoYiCardPlanStep,
  XiaoYiCardQuestionOption,
  XiaoYiCardRiskLevel,
  XiaoYiSafetyGuardReason,
  XiaoYiWatchCardStatus
} from './XiaoYiInteractiveCardState';

export type {
  QuestionConfirmStep,
  WatchToggleState,
  WatchToggleStep,
  XiaoYiCardDiffLine,
  XiaoYiCardPlanStep,
  XiaoYiCardQuestionOption,
  XiaoYiCardRiskLevel,
  XiaoYiSafetyGuardReason,
  XiaoYiWatchCardStatus
};
export {
  buildQuestionResolutionPayload,
  evaluateInteractiveApprovalSafety,
  nextQuestionConfirmStep,
  nextWatchToggleState
};

export type AgentCardVariant =
  | 'status'
  | 'approval'
  | 'answer'
  | 'receipt'
  | 'permission_diff'
  | 'plan'
  | 'question'
  | 'watch';

export interface AgentCardSessionRow {
  title: string;
  state: string;
  machine: string;
}

export interface AgentCardModel {
  variant: AgentCardVariant;
  title: string;
  body: string;
  deepLinkUri: string;
  profileId: string;
  managerId: string;
  workingCount: number;
  pendingCount: number;
  unreadCount: number;
  sessions: AgentCardSessionRow[];
  decisionId: string;
  decisionKind: string;
  canApproveInline: boolean;
  riskLevel: XiaoYiCardRiskLevel;
  riskTag: string;
  commandPreview: string;
  filePath: string;
  diffLines: XiaoYiCardDiffLine[];
  safetyReason: XiaoYiSafetyGuardReason;
  requiresAppHandoff: boolean;
  planSteps: XiaoYiCardPlanStep[];
  planBadge: string;
  questionKey: string;
  questionOptions: XiaoYiCardQuestionOption[];
  allowFreeform: boolean;
  watchId: string;
  watchName: string;
  watchStatus: XiaoYiWatchCardStatus;
  watchUnreadCount: number;
  watchSourceLabel: string;
}

export type InlineConfirmStep = 'idle' | 'confirming' | 'submitting' | 'approved' | 'failed';

const MAX_TITLE_CHARS: number = 140;
const MAX_BODY_CHARS: number = 1200;
const MAX_SESSIONS: number = 3;

function clip(raw: string, maxChars: number): string {
  const clean = (raw || '').replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/g, '').trim();
  const chars = Array.from(clean);
  return chars.length <= maxChars ? clean : chars.slice(0, maxChars - 1).join('') + '…';
}

function readStr(map: Record<string, Object>, key: string): string {
  const val = map[key];
  return typeof val === 'string' ? val : '';
}

function readNum(map: Record<string, Object>, key: string): number {
  const val = map[key];
  return typeof val === 'number' && Number.isFinite(val) && val >= 0 ? Math.floor(val) : 0;
}

function readBool(map: Record<string, Object>, key: string): boolean {
  const val = map[key];
  return typeof val === 'boolean' ? val : val === 'true' || val === '1';
}

function normalizeVariant(raw: string): AgentCardVariant {
  const lowered = raw.trim().toLowerCase();
  if (lowered === 'status' || lowered === 'approval' || lowered === 'answer' || lowered === 'receipt' ||
    lowered === 'permission_diff' || lowered === 'plan' || lowered === 'question' || lowered === 'watch') {
    return lowered;
  }
  return 'answer';
}

function safeDeepLink(raw: string, variant: AgentCardVariant): string {
  const fallback = variant === 'watch'
    ? 'persona://open?dest=watches'
    : variant === 'status' || variant === 'approval' || variant === 'permission_diff' || variant === 'plan'
      ? 'persona://open?dest=agents'
      : 'persona://open?dest=assistant';
  if (!raw) return fallback;
  return parseXiaoYiUri(raw) ? raw.trim() : fallback;
}

function parseSessions(raw: Object | undefined): AgentCardSessionRow[] {
  if (!Array.isArray(raw)) return [];
  const rows: AgentCardSessionRow[] = [];
  const items = raw as Object[];
  for (let i = 0; i < items.length && rows.length < MAX_SESSIONS; i++) {
    const item = items[i];
    if (!item || typeof item !== 'object' || Array.isArray(item)) continue;
    const rec = item as Record<string, Object>;
    const title = clip(readStr(rec, 'title'), 80);
    if (!title) continue;
    rows.push({
      title: title,
      state: clip(readStr(rec, 'state') || 'working', 24),
      machine: clip(readStr(rec, 'machine'), 48)
    });
  }
  return rows;
}

/** Decode untrusted Want/LocalStorage parameters into a bounded AgentCardModel. */
export function parseAgentCardPayload(params?: Record<string, Object>): AgentCardModel {
  const map: Record<string, Object> = params || {};
  const variant = normalizeVariant(readStr(map, 'cardType') || readStr(map, 'variant'));
  const rawDecisionKind = clip(readStr(map, 'decisionKind'), 32);
  const decisionKind = rawDecisionKind || (variant === 'plan' ? 'plan' : variant === 'permission_diff' ? 'permission' : variant === 'question' ? 'question' : '');
  const canApproveFlag = readBool(map, 'canApproveInline');
  const decisionId = clip(readStr(map, 'decisionId'), 128);

  const safety = evaluateInteractiveApprovalSafety(map, variant, decisionId, decisionKind, canApproveFlag);
  const riskLevel = normalizeCardRiskLevel(readStr(map, 'riskLevel') || readStr(map, 'risk'), safety.blockedReason, variant);
  const riskTag = clip(readStr(map, 'riskTag'), 48);
  const commandPreview = redactPreviewTokens(readStr(map, 'commandPreview') || readStr(map, 'command'));
  const filePath = clip(readStr(map, 'filePath') || readStr(map, 'path'), 180);
  const diffLines = parseDiffPreviewLines(map);
  const planSteps = parsePlanSteps(map);
  const planBadge = clip(readStr(map, 'planBadge') || readStr(map, 'mode'), 32);
  const questionKey = clip(readStr(map, 'questionKey') || 'question_0', 64);
  const questionOptions = parseQuestionOptions(map);
  const allowFreeform = map['allowFreeform'] === undefined ? true : readBool(map, 'allowFreeform');
  const watchId = clip(readStr(map, 'watchId') || readStr(map, 'id'), 128);
  const watchName = clip(readStr(map, 'watchName') || readStr(map, 'title'), 120);
  const watchStatus = normalizeWatchCardStatus(readStr(map, 'watchStatus') || readStr(map, 'status'));
  const watchUnreadCount = readNum(map, 'watchUnreadCount') || readNum(map, 'unreadCount') || readNum(map, 'triggerCount');
  const watchSourceLabel = clip(readStr(map, 'watchSourceLabel') || readStr(map, 'sourceLabel'), 48);

  const deepLinkUri = safeDeepLink(readStr(map, 'deepLinkUri'), variant);
  const parsedRoute = parseXiaoYiUri(deepLinkUri);
  const profileId = clip(readStr(map, 'profileId') || readStr(map, 'profile') || (parsedRoute ? parsedRoute.profile : ''), 128);
  const managerId = clip(readStr(map, 'managerId') || readStr(map, 'manager') || (parsedRoute ? parsedRoute.manager : ''), 128);

  const rawBody = readStr(map, 'summary') || readStr(map, 'body') || readStr(map, 'text') || readStr(map, 'question');
  const body = containsSecretOrCredentialText(rawBody) ? redactPreviewTokens(rawBody) : clip(rawBody, MAX_BODY_CHARS);

  return {
    variant: variant,
    title: clip(readStr(map, 'title') || 'Persona', MAX_TITLE_CHARS),
    body: body,
    deepLinkUri: deepLinkUri,
    profileId: profileId,
    managerId: managerId,
    workingCount: readNum(map, 'workingCount'),
    pendingCount: readNum(map, 'pendingCount'),
    unreadCount: readNum(map, 'unreadCount'),
    sessions: parseSessions(map['sessions']),
    decisionId: decisionId,
    decisionKind: decisionKind,
    canApproveInline: safety.canApproveInline,
    riskLevel: riskLevel,
    riskTag: riskTag,
    commandPreview: commandPreview,
    filePath: filePath,
    diffLines: diffLines,
    safetyReason: safety.blockedReason,
    requiresAppHandoff: safety.requiresAppHandoff,
    planSteps: planSteps,
    planBadge: planBadge,
    questionKey: questionKey,
    questionOptions: questionOptions,
    allowFreeform: allowFreeform,
    watchId: watchId,
    watchName: watchName,
    watchStatus: watchStatus,
    watchUnreadCount: watchUnreadCount,
    watchSourceLabel: watchSourceLabel
  };
}

/** Build the safe resolution payload for an inline card confirmation (NEVER bypassPermissions). */
export function buildInlineCardResolution(decisionKind: string): Record<string, Object> | undefined {
  if (decisionKind === 'permission' || decisionKind === 'permission_diff') {
    const body: Record<string, Object> = {};
    body['allow'] = true;
    return body;
  }
  if (decisionKind === 'plan') {
    const body: Record<string, Object> = {};
    body['approve'] = true;
    body['mode'] = 'acceptEdits';
    return body;
  }
  return undefined;
}

/** Pure inline two-step confirmation reducer (avoids sub-windows forbidden in AgentUIExtensionAbility). */
export function nextInlineConfirmStep(current: InlineConfirmStep, event: 'request' | 'cancel' | 'confirm' | 'ok' | 'error'): InlineConfirmStep {
  if (event === 'cancel') return current === 'confirming' ? 'idle' : current;
  if (event === 'request') return current === 'idle' || current === 'failed' ? 'confirming' : current;
  if (event === 'confirm') return current === 'confirming' ? 'submitting' : current;
  if (event === 'ok') return current === 'submitting' ? 'approved' : current;
  if (event === 'error') return current === 'submitting' ? 'failed' : current;
  return current;
}
