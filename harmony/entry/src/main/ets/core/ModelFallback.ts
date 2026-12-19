/**
 * Pure TypeScript refusal fallback model & restore helper (`f7844dd2e8`),
 * aligned with `web/src/lib/model-fallback.ts`, `model-restore.ts`, and `refusal-public.ts`.
 */

import { replyModelName } from './EngineSwitch';

export const FALLBACK_UNAVAILABLE = 'model_fallback_unavailable';

const RECOVERY_CAUSE_KEYS: Record<string, string> = {
  safeguards_refusal: 'model_fallback_cause_safeguards_refusal',
  quota_exhausted: 'model_fallback_cause_quota_exhausted',
  rate_limited: 'model_fallback_cause_rate_limited',
  server_error: 'model_fallback_cause_server_error',
  model_unavailable: 'model_fallback_cause_model_unavailable'
};

export interface FallbackView {
  readonly original: string;
  readonly originalLabel: string;
  readonly fallback: string;
  readonly fallbackLabel: string;
  readonly error: string;
  readonly pending: boolean;
  readonly target: string;
  readonly targetLabel: string;
  readonly causeKey: string;
  readonly category: string;
  readonly explanation: string;
  readonly refusalText: string;
  readonly recoveryTried: string;
  readonly recoveryReset: string;
  readonly returning: string;
  readonly revisionKey: string;
}

function asObj(raw: Object | null | undefined): Record<string, Object> | null {
  return raw && typeof raw === 'object' && !Array.isArray(raw) ? (raw as Record<string, Object>) : null;
}

function asStr(raw: Record<string, Object> | null, key: string): string {
  if (!raw) return '';
  const v = raw[key];
  return typeof v === 'string' ? v.trim() : '';
}

export function recoveryCauseKey(category: string | undefined): string {
  const key = (category || '').trim();
  return key && Object.prototype.hasOwnProperty.call(RECOVERY_CAUSE_KEYS, key) ? RECOVERY_CAUSE_KEYS[key] : '';
}

export function refusalDividerReason(
  hasRefusal: boolean,
  category: string | undefined,
  standaloneOnly: boolean,
  t: (key: string) => string
): string {
  if (!hasRefusal) return '';
  if (standaloneOnly) return t('model_refusal_standalone_line');
  const causeKey = recoveryCauseKey(category);
  return causeKey ? t(causeKey) : t('model_refusal_divider_reason');
}

export function parseModelFallbackView(sessionData: Record<string, Object> | null | undefined): FallbackView | null {
  const data = asObj(sessionData);
  if (!data) return null;
  const f = asObj(data['model_fallback']);
  if (!f || asStr(f, 'subtype') !== 'model_refusal_fallback') return null;
  const fallback = asStr(f, 'fallback_model');
  if (!fallback) return null;
  const original = asStr(f, 'original_model');
  const restore = asObj(data['model_restore']);
  const pending = asStr(restore, 'state') === 'next_start';
  const target = pending ? (asStr(restore, 'to') || original) : '';
  const returning = f['recovery_returning'] === true ? original : '';
  const category = asStr(f, 'category');
  const error = asStr(data, 'turn_error');
  const explanation = asStr(f, 'explanation');
  const refusalText = asStr(f, 'text');
  const recoveryTried = asStr(f, 'recovery_tried');
  const recoveryReset = asStr(f, 'recovery_reset');

  const revisionKey = JSON.stringify([
    original,
    fallback,
    pending,
    target,
    returning,
    category,
    error,
    recoveryReset
  ]);

  return {
    original,
    originalLabel: replyModelName(original) || original,
    fallback,
    fallbackLabel: replyModelName(fallback) || fallback,
    error,
    pending,
    target,
    targetLabel: replyModelName(target) || target,
    causeKey: recoveryCauseKey(category),
    category,
    explanation,
    refusalText,
    recoveryTried,
    recoveryReset,
    returning,
    revisionKey
  };
}

export function restoreModelPath(machineId: string, sessionId: string): string {
  return '/api/v1/sessions/' + encodeURIComponent((machineId || '').trim()) +
    '/' + encodeURIComponent((sessionId || '').trim()) + '/restore-model';
}

export function restoreModelErrorKey(code: string | undefined): string {
  switch ((code || '').trim()) {
    case 'restore_busy':
      return 'model_fallback_err_busy';
    case 'restore_unsupported':
      return 'model_fallback_err_unsupported';
    case 'restore_nothing':
      return 'model_fallback_err_nothing';
    case 'restore_unknown':
      return 'model_fallback_err_unknown';
    case 'node_outdated':
      return 'model_fallback_err_outdated';
    default:
      return 'failed';
  }
}

export interface ModelFallbackPresentationPolicy {
  readonly showSwitchBack: boolean;
  readonly showTerminalManualStep: boolean;
  readonly terminalTargetLabel: string;
}

/** Terminal sessions disallow one-tap model restore; show `/model` instruction step unless returning (#24276). */
export function resolveModelFallbackPresentation(
  fallback: FallbackView,
  connected: boolean,
  demo: boolean,
  isTerminalSession: boolean
): ModelFallbackPresentationPolicy {
  const targetLabel = fallback.originalLabel || fallback.original;
  const eligible = !fallback.pending && !fallback.returning && !!targetLabel;
  return {
    showSwitchBack: eligible && !isTerminalSession && connected && !demo,
    showTerminalManualStep: eligible && isTerminalSession,
    terminalTargetLabel: targetLabel
  };
}
