/**
 * Pure TypeScript helpers for unified driver takeover (`w7-f5`) and `#21333` External Claude Fork / Takeover:
 * - Reads driver-level `DriverTakeoverWire` (`claude` | `codex` | `driver`) via `DriverDescriptor`
 * - Reads per-session `Session.capabilities.claude_takeover` and `Session.capabilities.takeover`
 *   (`{ running, can_resume, reason? }`)
 * - Prepare (`GET /api/v1/machines/{mid}/claude/{sid}/takeover`)
 * - Commit (`POST /api/v1/machines/{mid}/claude/{sid}/takeover` with `{ token, confirm_stop }`)
 * - Refusal handling (`claude_takeover_fork_only`, `claude_takeover_expired`, `claude_takeover_changed`,
 *   `claude_takeover_confirmation_required`, `claude_takeover_unsupported`)
 * - Fallback fork (`POST /api/v1/sessions/{mid}/{sid}/fork` with `{ at?, side? }`)
 *
 * Zero ArkUI imports so Node host tests and ArkTS can import directly.
 */

import {
  DRIVER_FAMILY_CLAUDE,
  DRIVER_FAMILY_CODEX,
  DRIVER_TAKEOVER_CLAUDE,
  DRIVER_TAKEOVER_CODEX,
  DRIVER_TAKEOVER_DRIVER,
  DRIVER_TAKEOVER_UNKNOWN,
  extractDriverDescriptor,
  resolveDriver,
  resolveTakeoverCapability
} from './DriverDescriptor.ts';
import type { DriverDescriptorWire, DriverTakeoverKind } from './DriverDescriptor.ts';

// Re-exported so model layers that already import this takeover module can compare
// against the wired Codex transport kind without a second core import edge.
export { DRIVER_TAKEOVER_CODEX };

export type ClaudeTakeoverReason = 'desktop' | 'writer_busy' | 'unavailable' | string;

export type ClaudeTakeoverRefusalKind =
  | 'fork_only'
  | 'expired'
  | 'changed'
  | 'confirmation_required'
  | 'unsupported'
  | 'forbidden'
  | 'failed';

export interface ClaudeTakeoverCapability {
  readonly running: boolean;
  readonly can_resume: boolean;
  readonly reason: string;
}

/** Unified session-level takeover capability combining driver descriptor kind with per-session eligibility (`w7-f5`). */
export interface SessionTakeoverCapability {
  readonly kind: DriverTakeoverKind;
  readonly running: boolean;
  readonly can_resume: boolean;
  readonly reason: string;
  readonly driverSupported: boolean;
}

export interface ClaudeTakeoverPlan {
  readonly running: boolean;
  readonly can_resume: boolean;
  readonly reason: string;
  readonly token: string;
}

export interface ClaudeTakeoverErrorInfo {
  readonly kind: ClaudeTakeoverRefusalKind;
  readonly code: string;
  readonly messageKey: string;
  readonly offerForkFallback: boolean;
  readonly retryPrepare: boolean;
}

export const CLAUDE_TAKEOVER_CODE_FORK_ONLY: string = 'claude_takeover_fork_only';
export const CLAUDE_TAKEOVER_CODE_EXPIRED: string = 'claude_takeover_expired';
export const CLAUDE_TAKEOVER_CODE_CHANGED: string = 'claude_takeover_changed';
export const CLAUDE_TAKEOVER_CODE_CONFIRM_REQUIRED: string = 'claude_takeover_confirmation_required';
export const CLAUDE_TAKEOVER_CODE_UNSUPPORTED: string = 'claude_takeover_unsupported';
export const CLAUDE_TAKEOVER_CODE_USER_ONLY: string = 'user_confirmation_required';

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function str(rec: Record<string, Object>, key: string, fallback: string = ''): string {
  const value = rec[key];
  return typeof value === 'string' ? value : fallback;
}

function bool(rec: Record<string, Object>, key: string, fallback: boolean = false): boolean {
  const value = rec[key];
  return typeof value === 'boolean' ? value : fallback;
}

function readTakeoverBlock(raw: Record<string, Object>): ClaudeTakeoverCapability | null {
  if (Object.keys(raw).length === 0) return null;
  if (typeof raw['running'] !== 'boolean' && typeof raw['can_resume'] !== 'boolean') return null;
  return {
    running: bool(raw, 'running', false),
    can_resume: bool(raw, 'can_resume', false),
    reason: str(raw, 'reason').trim()
  };
}

/**
 * Extracts the unified takeover capability for a session across Claude, Codex, and
 * descriptor-declared extension drivers (`w7-f5`). Descriptor `takeover.supported === false`
 * disables takeover; older hubs without a descriptor fall back to built-in family rules.
 */
export function extractSessionTakeoverCapability(
  sessionData: Record<string, Object> | undefined,
  descriptor?: DriverDescriptorWire
): SessionTakeoverCapability | null {
  if (!sessionData) return null;
  const effectiveDescriptor = descriptor ?? extractDriverDescriptor(sessionData);
  const agent = str(sessionData, 'agent').trim();
  const agentType = str(sessionData, 'agent_type').trim();
  const launcher = str(sessionData, 'launcher').trim();
  const sourceKind = str(sessionData, 'source_kind').trim();
  const driverCap = effectiveDescriptor
    ? resolveTakeoverCapability(effectiveDescriptor)
    : resolveTakeoverCapability({ agent, agentType, launcher, sourceKind });

  if (effectiveDescriptor?.takeover !== undefined && !driverCap.supported) {
    return null;
  }

  const caps = asRecord(sessionData['capabilities']);
  const claudeBlock = readTakeoverBlock(asRecord(caps['claude_takeover']));
  if (claudeBlock) {
    const kind: DriverTakeoverKind = driverCap.supported && driverCap.kind ? driverCap.kind : DRIVER_TAKEOVER_CLAUDE;
    return {
      kind,
      running: claudeBlock.running,
      can_resume: claudeBlock.can_resume,
      reason: claudeBlock.reason,
      driverSupported: true
    };
  }

  const genericRaw = asRecord(caps['takeover']);
  if (Object.keys(genericRaw).length > 0) {
    const resolved = resolveDriver({ agent, agentType, launcher, sourceKind, driver: effectiveDescriptor });
    let kind: DriverTakeoverKind = driverCap.supported ? driverCap.kind : DRIVER_TAKEOVER_UNKNOWN;
    if (!kind) {
      if (resolved.family === DRIVER_FAMILY_CODEX || sourceKind.toLowerCase().startsWith('codex')) {
        kind = DRIVER_TAKEOVER_CODEX;
      } else if (resolved.family === DRIVER_FAMILY_CLAUDE) {
        kind = DRIVER_TAKEOVER_CLAUDE;
      }
    }
    if (!kind) return null;
    return {
      kind,
      running: bool(genericRaw, 'running', false),
      can_resume: bool(genericRaw, 'can_resume', false),
      reason: str(genericRaw, 'reason').trim(),
      driverSupported: driverCap.supported || kind === DRIVER_TAKEOVER_CODEX || kind === DRIVER_TAKEOVER_CLAUDE
    };
  }

  return null;
}

export function isSessionTakeoverOffered(
  connected: boolean,
  rowKind: string,
  machineId: string,
  canSend: boolean,
  sessionData: Record<string, Object> | undefined,
  descriptor?: DriverDescriptorWire
): boolean {
  if (!connected || rowKind !== 'session' || !machineId || canSend || !sessionData) return false;
  if (bool(sessionData, 'assistant', false) || bool(sessionData, 'archived', false) || bool(sessionData, 'deleted', false)) {
    return false;
  }
  return extractSessionTakeoverCapability(sessionData, descriptor) !== null;
}

export function sessionTakeoverPath(kind: DriverTakeoverKind, machineId: string, sessionId: string): string {
  const mid = encodeURIComponent((machineId || '').trim());
  const sid = encodeURIComponent((sessionId || '').trim());
  if (!mid || !sid) return '';
  if (kind === DRIVER_TAKEOVER_CLAUDE) return '/api/v1/machines/' + mid + '/claude/' + sid + '/takeover';
  if (kind === DRIVER_TAKEOVER_CODEX) return '/api/v1/machines/' + mid + '/codex/' + sid + '/takeover';
  if (kind === DRIVER_TAKEOVER_DRIVER) return '/api/v1/machines/' + mid + '/sessions/' + sid + '/takeover';
  return '';
}

export function extractClaudeTakeoverCapability(
  sessionData: Record<string, Object> | undefined,
  descriptor?: DriverDescriptorWire
): ClaudeTakeoverCapability | null {
  if (!sessionData) return null;
  const effectiveDescriptor = descriptor ?? extractDriverDescriptor(sessionData);
  if (effectiveDescriptor?.takeover !== undefined) {
    const cap = resolveTakeoverCapability(effectiveDescriptor);
    if (!cap.supported || (cap.kind && cap.kind !== DRIVER_TAKEOVER_CLAUDE)) return null;
  }
  const caps = asRecord(sessionData['capabilities']);
  return readTakeoverBlock(asRecord(caps['claude_takeover']));
}

export function isClaudeTakeoverOffered(
  connected: boolean,
  rowKind: string,
  machineId: string,
  canSend: boolean,
  sessionData: Record<string, Object> | undefined,
  descriptor?: DriverDescriptorWire
): boolean {
  if (!connected || rowKind !== 'session' || !machineId || canSend || !sessionData) return false;
  if (bool(sessionData, 'assistant', false) || bool(sessionData, 'archived', false) || bool(sessionData, 'deleted', false)) {
    return false;
  }
  return extractClaudeTakeoverCapability(sessionData, descriptor) !== null;
}

export function canForkFallbackForClaudeTakeover(
  sessionData: Record<string, Object> | undefined
): boolean {
  if (!sessionData) return false;
  return bool(sessionData, 'can_fork', false);
}

export function claudeTakeoverPath(machineId: string, sessionId: string): string {
  return '/api/v1/machines/' + encodeURIComponent((machineId || '').trim()) +
    '/claude/' + encodeURIComponent((sessionId || '').trim()) + '/takeover';
}

export function claudeForkFallbackPath(machineId: string, sessionId: string): string {
  return '/api/v1/sessions/' + encodeURIComponent((machineId || '').trim()) +
    '/' + encodeURIComponent((sessionId || '').trim()) + '/fork';
}

export function parseClaudeTakeoverPlan(raw: Record<string, Object> | undefined): ClaudeTakeoverPlan | null {
  if (!raw) return null;
  if (typeof raw['running'] !== 'boolean' || typeof raw['can_resume'] !== 'boolean') return null;
  const canResume = bool(raw, 'can_resume', false);
  const token = str(raw, 'token').trim();
  if (canResume && !token) return null;
  return {
    running: bool(raw, 'running', false),
    can_resume: canResume,
    reason: str(raw, 'reason').trim(),
    token
  };
}

export function buildClaudeTakeoverCommitPayload(
  token: string,
  confirmStop: boolean
): Record<string, Object> {
  const body: Record<string, Object> = {};
  body['token'] = (token || '').trim();
  body['confirm_stop'] = confirmStop;
  return body;
}

export function buildClaudeForkFallbackPayload(
  at?: string,
  side?: boolean
): Record<string, Object> {
  const body: Record<string, Object> = {};
  const cleanAt = (at || '').trim();
  if (cleanAt) body['at'] = cleanAt;
  if (side === true) body['side'] = true;
  return body;
}

export function claudeTakeoverReasonMessageKey(reason: string): string {
  const clean = (reason || '').trim();
  if (clean === 'desktop') return 'claude_takeover_reason_desktop';
  if (clean === 'writer_busy') return 'claude_takeover_reason_writer_busy';
  return 'claude_takeover_reason_unavailable';
}

export function classifyClaudeTakeoverError(status: number, code: string): ClaudeTakeoverErrorInfo {
  const clean = (code || '').trim();
  if (clean === CLAUDE_TAKEOVER_CODE_FORK_ONLY) {
    return {
      kind: 'fork_only',
      code: clean,
      messageKey: 'claude_takeover_err_fork_only',
      offerForkFallback: true,
      retryPrepare: false
    };
  }
  if (clean === CLAUDE_TAKEOVER_CODE_EXPIRED) {
    return {
      kind: 'expired',
      code: clean,
      messageKey: 'claude_takeover_err_expired',
      offerForkFallback: false,
      retryPrepare: true
    };
  }
  if (clean === CLAUDE_TAKEOVER_CODE_CHANGED) {
    return {
      kind: 'changed',
      code: clean,
      messageKey: 'claude_takeover_err_changed',
      offerForkFallback: true,
      retryPrepare: true
    };
  }
  if (clean === CLAUDE_TAKEOVER_CODE_CONFIRM_REQUIRED) {
    return {
      kind: 'confirmation_required',
      code: clean,
      messageKey: 'claude_takeover_err_confirmation_required',
      offerForkFallback: false,
      retryPrepare: true
    };
  }
  if (clean === CLAUDE_TAKEOVER_CODE_UNSUPPORTED) {
    return {
      kind: 'unsupported',
      code: clean,
      messageKey: 'claude_takeover_err_unsupported',
      offerForkFallback: true,
      retryPrepare: false
    };
  }
  if (status === 403 || clean === CLAUDE_TAKEOVER_CODE_USER_ONLY) {
    return {
      kind: 'forbidden',
      code: clean || CLAUDE_TAKEOVER_CODE_USER_ONLY,
      messageKey: 'claude_takeover_err_user_only',
      offerForkFallback: false,
      retryPrepare: false
    };
  }
  return {
    kind: 'failed',
    code: clean,
    messageKey: 'failed',
    offerForkFallback: false,
    retryPrepare: true
  };
}
