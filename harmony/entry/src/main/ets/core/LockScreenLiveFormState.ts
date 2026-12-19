/**
 * Pure TypeScript privacy projection and state formatters for LiveViewLockScreenExtensionAbility
 * and LiveFormExtensionAbility. Zero platform or ArkUI imports.
 */

import { containsRootEscalationText, containsSecretOrCredentialText } from './XiaoYiInteractiveCardState';

export type LockScreenPhase = 'needsYou' | 'working' | 'done' | 'none';

export interface LockScreenSummaryState {
  workingCount: number;
  pendingCount: number;
  unreadCount: number;
  phase: LockScreenPhase;
  statusLabel: string;
  canApproveOnLockScreen: false;
  unlockRequiredForActions: true;
  redacted: boolean;
}

export interface LockScreenSanitizeResult {
  text: string;
  redacted: boolean;
}

export interface LiveFormSceneControl {
  id: 'check_status' | 'quick_ask' | 'view_watches';
  dest: 'agents' | 'assistant' | 'watches';
  titleKey: string;
}

export interface LiveFormCardState {
  formId: string;
  workingCount: number;
  pendingCount: number;
  watchesCount: number;
  borderRadius: number;
  controls: readonly LiveFormSceneControl[];
}

export const LIVE_FORM_CONTROLS: readonly LiveFormSceneControl[] = [
  { id: 'check_status', dest: 'agents', titleKey: 'xy2_liveform_check_status' },
  { id: 'quick_ask', dest: 'assistant', titleKey: 'xy2_liveform_quick_ask' },
  { id: 'view_watches', dest: 'watches', titleKey: 'xy2_liveform_view_watches' }
];

const LOCKSCREEN_SENSITIVE_PATTERNS: readonly RegExp[] = [
  /\bbypasspermissions\b/i,
  /\bssh(?::\/\/|\s+-[a-zA-Z]|\s+[^\s]+@)/i,
  /\bid_(?:rsa|ed25519|ecdsa|dsa)\b/i,
  /\bkeychain\b/i,
  /\bcookie\s*[:=]/i,
  /---\s*a\/|\+\+\+\s*b\//,
  /\bsecret_handoff\b|\bsecret_run\b/i
];

function readStr(map: Record<string, Object>, key: string): string {
  const val = map[key];
  return typeof val === 'string' ? val : '';
}

function readNum(map: Record<string, Object>, key: string): number {
  const val = map[key];
  if (typeof val === 'number' && Number.isFinite(val) && val >= 0) {
    return Math.min(999, Math.floor(val));
  }
  if (typeof val === 'string' && /^\d+$/.test(val.trim())) {
    return Math.min(999, Number(val.trim()));
  }
  return 0;
}

function clipText(raw: string, maxChars: number): string {
  const clean = (raw || '').replace(/[\u0000-\u001f\u007f]/g, ' ').replace(/\s+/g, ' ').trim();
  const chars = Array.from(clean);
  return chars.length <= maxChars ? clean : chars.slice(0, maxChars - 1).join('') + '…';
}

/**
 * Redact any secret, SSH, token, diff, or bypassPermissions text before display on the lock screen.
 * Returns an empty string with `redacted: true` whenever sensitive material is detected.
 */
export function sanitizeLockScreenText(raw: string): LockScreenSanitizeResult {
  const clean = clipText(raw, 96);
  if (!clean) return { text: '', redacted: false };
  if (containsSecretOrCredentialText(clean) || containsRootEscalationText(clean)) {
    return { text: '', redacted: true };
  }
  for (let i = 0; i < LOCKSCREEN_SENSITIVE_PATTERNS.length; i++) {
    if (LOCKSCREEN_SENSITIVE_PATTERNS[i].test(clean)) {
      return { text: '', redacted: true };
    }
  }
  return { text: clean, redacted: false };
}

/**
 * Parse untrusted lock-screen parameters into a strict privacy-safe LockScreenSummaryState.
 * Lock screen NEVER permits inline approval of secrets, bypassPermissions, or privileged actions.
 */
export function parseLockScreenState(params?: Record<string, Object>): LockScreenSummaryState {
  const map: Record<string, Object> = params || {};
  const workingCount = readNum(map, 'workingCount') || readNum(map, 'working');
  const pendingCount = readNum(map, 'pendingCount') || readNum(map, 'needsYou');
  const unreadCount = readNum(map, 'unreadCount') || readNum(map, 'unread');

  const rawPhase = readStr(map, 'phase').trim();
  let phase: LockScreenPhase = 'none';
  if (rawPhase === 'needsYou' || rawPhase === 'working' || rawPhase === 'done' || rawPhase === 'none') {
    phase = rawPhase;
  } else if (pendingCount > 0) {
    phase = 'needsYou';
  } else if (workingCount > 0) {
    phase = 'working';
  } else if (unreadCount > 0) {
    phase = 'done';
  }

  const candidateLabel = readStr(map, 'statusLabel') || readStr(map, 'subtitle') || readStr(map, 'status');
  const sanitized = sanitizeLockScreenText(candidateLabel);
  const rawDetail = readStr(map, 'detail');
  const rawCommand = readStr(map, 'command');
  // Check raw detail/command/mode flags too so sensitive state always forces redaction even if statusLabel was blank.
  const hasSensitiveHint = sanitizeLockScreenText(rawDetail).redacted ||
    sanitizeLockScreenText(rawCommand).redacted ||
    readStr(map, 'mode') === 'bypassPermissions' ||
    readStr(map, 'planThen') === 'bypassPermissions';

  return {
    workingCount: workingCount,
    pendingCount: pendingCount,
    unreadCount: unreadCount,
    phase: phase,
    statusLabel: hasSensitiveHint ? '' : sanitized.text,
    canApproveOnLockScreen: false,
    unlockRequiredForActions: true,
    redacted: sanitized.redacted || hasSensitiveHint
  };
}

/** Parse LiveForm LocalStorage parameters into bounded interactive widget state. */
export function parseLiveFormCardState(params?: Record<string, Object>): LiveFormCardState {
  const map: Record<string, Object> = params || {};
  const formId = clipText(readStr(map, 'formId'), 64);
  const workingCount = readNum(map, 'workingCount');
  const pendingCount = readNum(map, 'pendingCount');
  const watchesCount = readNum(map, 'watchesCount');
  const rawRadius = map['borderRadius'];
  const borderRadius = typeof rawRadius === 'number' && Number.isFinite(rawRadius) && rawRadius >= 0
    ? Math.min(48, rawRadius)
    : 16;

  return {
    formId: formId,
    workingCount: workingCount,
    pendingCount: pendingCount,
    watchesCount: watchesCount,
    borderRadius: borderRadius,
    controls: LIVE_FORM_CONTROLS
  };
}
