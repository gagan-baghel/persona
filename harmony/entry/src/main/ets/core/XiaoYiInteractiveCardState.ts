/**
 * Pure state machines, payload decoders, and fail-closed safety guards for XiaoYi 2.0 interactive cards
 * (`permission_diff`, `plan`, `question`, `watch`). Zero platform or ArkUI imports.
 */

export type XiaoYiInteractiveVariant = 'permission_diff' | 'plan' | 'question' | 'watch';
export type XiaoYiCardRiskLevel = 'low' | 'medium' | 'high' | 'critical';
export type XiaoYiCardDiffLineKind = 'add' | 'remove' | 'context';
export type XiaoYiWatchCardStatus = 'watching' | 'paused';
export type QuestionConfirmStep = 'idle' | 'confirming' | 'submitting' | 'answered' | 'failed';
export type WatchToggleStep = 'idle' | 'confirming' | 'submitting' | 'updated' | 'failed';

export type XiaoYiSafetyGuardReason =
  | ''
  | 'bypass_permissions'
  | 'root_escalation'
  | 'secret_handoff'
  | 'secret_token'
  | 'owner_approval_phrase'
  | 'requires_review'
  | 'missing_decision_id'
  | 'disabled_by_payload'
  | 'unsupported_variant';

export interface XiaoYiCardDiffLine {
  kind: XiaoYiCardDiffLineKind;
  text: string;
}

export interface XiaoYiCardPlanStep {
  title: string;
  status: 'pending' | 'active' | 'done';
}

export interface XiaoYiCardQuestionOption {
  id: string;
  label: string;
}

export interface XiaoYiSafetyEvaluation {
  canApproveInline: boolean;
  blockedReason: XiaoYiSafetyGuardReason;
  requiresAppHandoff: boolean;
}

export interface WatchToggleState {
  step: WatchToggleStep;
  status: XiaoYiWatchCardStatus;
  pendingAction: 'pause' | 'resume' | '';
}

export const MAX_DIFF_LINES: number = 8;
export const MAX_DIFF_LINE_CHARS: number = 140;
export const MAX_PLAN_STEPS: number = 5;
export const MAX_QUESTION_OPTIONS: number = 4;

const SECRET_TOKEN_PATTERNS: readonly RegExp[] = [
  /op:\/\/[^\s]+/i,
  /\bsk-[A-Za-z0-9_-]{10,}\b/,
  /\bgh[pousr]_[A-Za-z0-9]{10,}\b/,
  /\bglpat-[A-Za-z0-9_-]{8,}\b/,
  /\bAKIA[0-9A-Z]{12,}\b/,
  /\bxox[bpoa]-[A-Za-z0-9-]{8,}\b/,
  /-----BEGIN\s+(?:[A-Z0-9]+\s+)*KEY-----/i,
  /\bbearer\s+[A-Za-z0-9._-]{8,}/i,
  /\b(?:password|passwd|secret|api_key|apikey|private_key|access_token|auth_token)\s*[:=]\s*['"]?\S+/i
];

const ROOT_ESCALATION_PATTERNS: readonly RegExp[] = [
  /(?:^|[\s;|&(])(?:sudo|doas|pkexec)\s+/i,
  /(?:^|[\s;|&(])su\s+-/i,
  /\bchmod\s+\+?s\b/i,
  /\bchown\s+root\b/i
];

function clipLine(raw: string, maxChars: number): string {
  const clean = (raw || '').replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/g, '').trim();
  const chars = Array.from(clean);
  return chars.length <= maxChars ? clean : chars.slice(0, maxChars - 1).join('') + '…';
}

function readStr(map: Record<string, Object>, key: string): string {
  const val = map[key];
  return typeof val === 'string' ? val : '';
}

function readBool(map: Record<string, Object>, key: string): boolean {
  const val = map[key];
  return typeof val === 'boolean' ? val : val === 'true' || val === '1';
}

function hasNonEmptyStringArray(val: Object | undefined): boolean {
  if (!Array.isArray(val)) return false;
  const items = val as Object[];
  for (let i = 0; i < items.length; i++) {
    if (typeof items[i] === 'string' && (items[i] as string).trim().length > 0) {
      return true;
    }
  }
  return false;
}

/** Detect secret references, private keys, or credential tokens in card text payloads. */
export function containsSecretOrCredentialText(text: string): boolean {
  const value = (text || '').trim();
  if (!value) return false;
  for (let i = 0; i < SECRET_TOKEN_PATTERNS.length; i++) {
    if (SECRET_TOKEN_PATTERNS[i].test(value)) return true;
  }
  return false;
}

/** Detect root privilege escalation commands in command or diff preview strings. */
export function containsRootEscalationText(text: string): boolean {
  const value = (text || '').trim();
  if (!value) return false;
  for (let i = 0; i < ROOT_ESCALATION_PATTERNS.length; i++) {
    if (ROOT_ESCALATION_PATTERNS[i].test(value)) return true;
  }
  return false;
}

/** Mask secret tokens before rendering any fallback preview line. */
export function redactPreviewTokens(text: string): string {
  let out = clipLine(text, MAX_DIFF_LINE_CHARS);
  if (!out) return '';
  if (containsSecretOrCredentialText(out)) {
    return '[redacted-secret]';
  }
  return out;
}

function collectPreviewCorpus(map: Record<string, Object>): string {
  const parts: string[] = [
    readStr(map, 'command'),
    readStr(map, 'commandPreview'),
    readStr(map, 'diff'),
    readStr(map, 'diffPreview'),
    readStr(map, 'summary'),
    readStr(map, 'body'),
    readStr(map, 'text'),
    readStr(map, 'filePath')
  ];
  const rawLines = map['diffLines'];
  if (Array.isArray(rawLines)) {
    const items = rawLines as Object[];
    for (let i = 0; i < items.length; i++) {
      const item = items[i];
      if (typeof item === 'string') {
        parts.push(item);
      } else if (item && typeof item === 'object' && !Array.isArray(item)) {
        parts.push(readStr(item as Record<string, Object>, 'text'));
      }
    }
  }
  return parts.filter((p: string): boolean => p.length > 0).join('\n');
}

function hasBypassPermissionsFlag(map: Record<string, Object>): boolean {
  if (readBool(map, 'bypassPermissions') || readBool(map, 'hasBypassPermissions')) return true;
  const fields = ['planThen', 'plan_then', 'mode', 'permissionMode', 'permission_mode', 'nextMode'];
  for (let i = 0; i < fields.length; i++) {
    if (readStr(map, fields[i]).trim() === 'bypassPermissions') return true;
  }
  return false;
}

function hasRootEscalationFlag(map: Record<string, Object>, corpus: string): boolean {
  if (readBool(map, 'isRootEscalation') || readBool(map, 'rootEscalation') ||
    readBool(map, 'requiresRoot') || readBool(map, 'escalatesRoot')) {
    return true;
  }
  const tool = readStr(map, 'toolName').trim().toLowerCase();
  if (tool === 'sudo' || tool === 'su' || tool === 'doas' || tool === 'pkexec') return true;
  return containsRootEscalationText(corpus);
}

function hasSecretHandoffFlag(map: Record<string, Object>): boolean {
  if (readBool(map, 'interactionIsSecretHandoff') || readBool(map, 'isSecretHandoff') ||
    readBool(map, 'secretHandoff') || readBool(map, 'keychainHandoff') ||
    readBool(map, 'hasRequiredFields')) {
    return true;
  }
  const tool = (readStr(map, 'toolName') || readStr(map, 'tool_name')).trim();
  return tool === 'secret_handoff' || tool === 'secret_run';
}

function hasOwnerApprovalPhraseFlag(map: Record<string, Object>): boolean {
  if (readBool(map, 'ownerProposal') || readBool(map, 'owner_proposal') ||
    readBool(map, 'hasOwnerApprovalPhrase') || readBool(map, 'requiresOwnerApprovalPhrase')) {
    return true;
  }
  if (readStr(map, 'ownerApprovalPhrase').trim() || readStr(map, 'owner_approval_phrase').trim()) {
    return true;
  }
  return hasNonEmptyStringArray(map['ownerApprovalPhrases']) ||
    hasNonEmptyStringArray(map['owner_approval_phrases']);
}

function hasVoiceLintHardBlocksFlag(map: Record<string, Object>): boolean {
  if (readBool(map, 'hasVoiceLintHardBlocks') || readBool(map, 'has_voice_lint_hard_blocks')) {
    return true;
  }
  const reportObj = map['lint_report'] !== undefined ? map['lint_report'] : map['lintReport'];
  if (reportObj && typeof reportObj === 'object' && !Array.isArray(reportObj)) {
    const rec = reportObj as Record<string, Object>;
    const blocks = rec['hard_blocks'] !== undefined ? rec['hard_blocks'] : rec['hardBlocks'];
    if (Array.isArray(blocks) && (blocks as Object[]).length > 0) {
      return true;
    }
  }
  return false;
}

/**
 * Strictest fail-closed safety guard for inline approval inside AgentUIExtensionAbility.
 * NEVER allows inline approval for bypassPermissions, root escalation, secret/keychain handoffs,
 * secret tokens, or owner-approval-phrase requests.
 */
export function evaluateInteractiveApprovalSafety(
  map: Record<string, Object>,
  variant: string,
  decisionId: string,
  decisionKind: string,
  canApproveFlag: boolean
): XiaoYiSafetyEvaluation {
  const corpus = collectPreviewCorpus(map);

  if (hasBypassPermissionsFlag(map)) {
    return { canApproveInline: false, blockedReason: 'bypass_permissions', requiresAppHandoff: true };
  }
  if (hasRootEscalationFlag(map, corpus)) {
    return { canApproveInline: false, blockedReason: 'root_escalation', requiresAppHandoff: true };
  }
  if (hasSecretHandoffFlag(map)) {
    return { canApproveInline: false, blockedReason: 'secret_handoff', requiresAppHandoff: true };
  }
  if (readBool(map, 'hasSecretToken') || readBool(map, 'containsSecretToken') || containsSecretOrCredentialText(corpus)) {
    return { canApproveInline: false, blockedReason: 'secret_token', requiresAppHandoff: true };
  }
  if (hasOwnerApprovalPhraseFlag(map)) {
    return { canApproveInline: false, blockedReason: 'owner_approval_phrase', requiresAppHandoff: true };
  }
  if (readBool(map, 'hasSenderOptions') || readBool(map, 'hasEditableText') ||
    readBool(map, 'requiresCardInput') || hasVoiceLintHardBlocksFlag(map)) {
    return { canApproveInline: false, blockedReason: 'requires_review', requiresAppHandoff: true };
  }
  if (variant !== 'approval' && variant !== 'permission_diff' && variant !== 'plan') {
    return { canApproveInline: false, blockedReason: 'unsupported_variant', requiresAppHandoff: false };
  }
  if (!decisionId) {
    return { canApproveInline: false, blockedReason: 'missing_decision_id', requiresAppHandoff: true };
  }
  if (!canApproveFlag) {
    return { canApproveInline: false, blockedReason: 'disabled_by_payload', requiresAppHandoff: true };
  }
  const effectiveKind = decisionKind || (variant === 'plan' ? 'plan' : variant === 'permission_diff' ? 'permission' : '');
  if (effectiveKind !== 'permission' && effectiveKind !== 'plan') {
    return { canApproveInline: false, blockedReason: 'unsupported_variant', requiresAppHandoff: true };
  }
  return { canApproveInline: true, blockedReason: '', requiresAppHandoff: false };
}

/** Normalize card risk tier, escalating automatically when a safety guard blocks inline approval. */
export function normalizeCardRiskLevel(
  rawRisk: string,
  safetyReason: XiaoYiSafetyGuardReason,
  variant: string
): XiaoYiCardRiskLevel {
  if (safetyReason === 'bypass_permissions' || safetyReason === 'root_escalation' ||
    safetyReason === 'secret_handoff' || safetyReason === 'secret_token') {
    return 'critical';
  }
  if (safetyReason === 'owner_approval_phrase') {
    return 'high';
  }
  const lowered = (rawRisk || '').trim().toLowerCase();
  if (lowered === 'low' || lowered === 'medium' || lowered === 'high' || lowered === 'critical') {
    return lowered;
  }
  return variant === 'permission_diff' ? 'medium' : 'low';
}

/** Parse bounded command/file diff lines while redacting any credential patterns. */
export function parseDiffPreviewLines(map: Record<string, Object>): XiaoYiCardDiffLine[] {
  const out: XiaoYiCardDiffLine[] = [];
  const rawLines = map['diffLines'];
  if (Array.isArray(rawLines)) {
    const items = rawLines as Object[];
    for (let i = 0; i < items.length && out.length < MAX_DIFF_LINES; i++) {
      const item = items[i];
      if (typeof item === 'string') {
        const cleaned = redactPreviewTokens(item);
        if (!cleaned) continue;
        const kind: XiaoYiCardDiffLineKind = cleaned.startsWith('+') ? 'add' : cleaned.startsWith('-') ? 'remove' : 'context';
        out.push({ kind: kind, text: cleaned });
      } else if (item && typeof item === 'object' && !Array.isArray(item)) {
        const rec = item as Record<string, Object>;
        const cleaned = redactPreviewTokens(readStr(rec, 'text'));
        if (!cleaned) continue;
        const rawKind = readStr(rec, 'kind').trim().toLowerCase();
        const kind: XiaoYiCardDiffLineKind = rawKind === 'add' || rawKind === 'remove' ? rawKind : 'context';
        out.push({ kind: kind, text: cleaned });
      }
    }
    return out;
  }

  const diffText = readStr(map, 'diffPreview') || readStr(map, 'diff');
  if (!diffText) return out;
  const split = diffText.split('\n');
  for (let i = 0; i < split.length && out.length < MAX_DIFF_LINES; i++) {
    const line = redactPreviewTokens(split[i]);
    if (!line) continue;
    const kind: XiaoYiCardDiffLineKind = line.startsWith('+') ? 'add' : line.startsWith('-') ? 'remove' : 'context';
    out.push({ kind: kind, text: line });
  }
  return out;
}

/** Parse bounded structured plan steps for the `plan` card variant. */
export function parsePlanSteps(map: Record<string, Object>): XiaoYiCardPlanStep[] {
  const out: XiaoYiCardPlanStep[] = [];
  const raw = map['planSteps'] || map['steps'];
  if (!Array.isArray(raw)) return out;
  const items = raw as Object[];
  for (let i = 0; i < items.length && out.length < MAX_PLAN_STEPS; i++) {
    const item = items[i];
    if (typeof item === 'string') {
      const title = clipLine(item, 100);
      if (title) out.push({ title: title, status: 'pending' });
    } else if (item && typeof item === 'object' && !Array.isArray(item)) {
      const rec = item as Record<string, Object>;
      const title = clipLine(readStr(rec, 'title') || readStr(rec, 'label'), 100);
      if (!title) continue;
      const rawStatus = readStr(rec, 'status').trim().toLowerCase();
      const status: 'pending' | 'active' | 'done' =
        rawStatus === 'done' || rawStatus === 'completed' ? 'done' : rawStatus === 'active' ? 'active' : 'pending';
      out.push({ title: title, status: status });
    }
  }
  return out;
}

function hasOptionPreview(options: Object | undefined): boolean {
  return Array.isArray(options) && (options as Object[]).some((opt: Object) =>
    !!opt && typeof opt === 'object' && !!readStr(opt as Record<string, Object>, 'preview').trim());
}

// Like OneTapQuestion, check the entire question before the four-choice display limit.
// A notification may include both the shortcut labels and the original questions.
function requiresOptionPreview(map: Record<string, Object>): boolean {
  if (hasOptionPreview(map['options']) || hasOptionPreview(map['choices'])) return true;
  const questions = map['questions'];
  return Array.isArray(questions) && (questions as Object[]).some((item: Object) =>
    !!item && typeof item === 'object' && hasOptionPreview((item as Record<string, Object>)['options']));
}

/** Parse bounded quick-choice options (`<= 4`) for the `question` card variant. */
export function parseQuestionOptions(map: Record<string, Object>): XiaoYiCardQuestionOption[] {
  const out: XiaoYiCardQuestionOption[] = [];
  const raw = map['options'] || map['choices'];
  if (!Array.isArray(raw) || requiresOptionPreview(map)) return out;
  const items = raw as Object[];
  for (let i = 0; i < items.length && out.length < MAX_QUESTION_OPTIONS; i++) {
    const item = items[i];
    if (typeof item === 'string') {
      const label = clipLine(item, 48);
      if (label) out.push({ id: 'opt_' + String(out.length), label: label });
    } else if (item && typeof item === 'object' && !Array.isArray(item)) {
      const rec = item as Record<string, Object>;
      const label = clipLine(readStr(rec, 'label') || readStr(rec, 'title') || readStr(rec, 'value'), 48);
      if (!label) continue;
      const id = clipLine(readStr(rec, 'id') || ('opt_' + String(out.length)), 48);
      out.push({ id: id, label: label });
    }
  }
  return out;
}

/** Normalize watch status into `'watching'` or `'paused'`. */
export function normalizeWatchCardStatus(raw: string): XiaoYiWatchCardStatus {
  const lowered = (raw || '').trim().toLowerCase();
  if (lowered === 'paused') return 'paused';
  return 'watching';
}

/** Build a safe answer resolution payload for a selected question choice pill. */
export function buildQuestionResolutionPayload(
  questionKey: string,
  option: XiaoYiCardQuestionOption
): Record<string, Object> | undefined {
  const label = clipLine(option.label, 120);
  if (!label) return undefined;
  const key = clipLine(questionKey, 64) || 'question_0';
  const answers: Record<string, Object> = {};
  answers[key] = label;
  const payload: Record<string, Object> = {};
  payload['answers'] = answers;
  return payload;
}

/** Pure two-step confirmation reducer for quick-choice pills in `question` cards. */
export function nextQuestionConfirmStep(
  current: QuestionConfirmStep,
  event: 'select' | 'cancel' | 'confirm' | 'ok' | 'error'
): QuestionConfirmStep {
  if (event === 'cancel') return current === 'confirming' ? 'idle' : current;
  if (event === 'select') return current === 'idle' || current === 'confirming' || current === 'failed' ? 'confirming' : current;
  if (event === 'confirm') return current === 'confirming' ? 'submitting' : current;
  if (event === 'ok') return current === 'submitting' ? 'answered' : current;
  if (event === 'error') return current === 'submitting' ? 'failed' : current;
  return current;
}

/** Pure two-step confirmation reducer for Pause/Resume toggles in `watch` cards. */
export function nextWatchToggleState(
  current: WatchToggleState,
  event: 'request' | 'cancel' | 'confirm' | 'ok' | 'error'
): WatchToggleState {
  if (event === 'cancel') {
    if (current.step !== 'confirming') return current;
    return { step: 'idle', status: current.status, pendingAction: '' };
  }
  if (event === 'request') {
    if (current.step !== 'idle' && current.step !== 'updated' && current.step !== 'failed') return current;
    const action: 'pause' | 'resume' = current.status === 'watching' ? 'pause' : 'resume';
    return { step: 'confirming', status: current.status, pendingAction: action };
  }
  if (event === 'confirm') {
    if (current.step !== 'confirming') return current;
    return { step: 'submitting', status: current.status, pendingAction: current.pendingAction };
  }
  if (event === 'ok') {
    if (current.step !== 'submitting') return current;
    const nextStatus: XiaoYiWatchCardStatus = current.pendingAction === 'pause'
      ? 'paused'
      : current.pendingAction === 'resume'
        ? 'watching'
        : current.status;
    return { step: 'updated', status: nextStatus, pendingAction: '' };
  }
  if (event === 'error') {
    if (current.step !== 'submitting') return current;
    return { step: 'failed', status: current.status, pendingAction: '' };
  }
  return current;
}
