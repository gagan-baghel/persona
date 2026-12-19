/**
 * Pure TypeScript helpers for Claude Code Held Message cards (`#26048` / `#25941`).
 * Matches `server/internal/dialogwire/dialog.go` (`Dialog.Held`),
 * `server/internal/assistant/screencard/screencard.go`, and `web/src/views/chat/HeldMessageCard.tsx`.
 * Zero ArkUI / `@kit.*` imports so host Node test suites can import directly.
 */

export type HeldCause = 'no_mode' | 'mismatch' | 'setting' | '';

export interface HeldMessageData {
  readonly cause: HeldCause;
  readonly deliver: string;
  readonly deny: string;
  readonly from: string;
  readonly fromRuntime: string;
  readonly fromSession: string;
  readonly text: string;
  readonly detailFallback: string;
  readonly pressable: boolean;
}

export interface HeldWhyResult {
  readonly key: string;
  readonly from: string;
}

export interface HeldMessagePreview {
  readonly text: string;
  readonly truncated: boolean;
}

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function cleanStr(value: Object | undefined): string {
  return typeof value === 'string' ? value.trim() : '';
}

function rawStr(value: Object | undefined): string {
  return typeof value === 'string' ? value : '';
}

function parseRawObject(rawJsonOrObj: string | Record<string, Object> | null | undefined): Record<string, Object> {
  if (!rawJsonOrObj) return {};
  if (typeof rawJsonOrObj === 'string') {
    const clean = rawJsonOrObj.trim();
    if (!clean) return {};
    try {
      const parsed = JSON.parse(clean) as Object;
      return asRecord(parsed);
    } catch (_) {
      return {};
    }
  }
  return asRecord(rawJsonOrObj);
}

function normalizeHeldCause(raw: string): HeldCause {
  if (raw === 'no_mode' || raw === 'mismatch' || raw === 'setting') return raw;
  return '';
}

export function parseHeldMessage(
  rawJsonOrObj: string | Record<string, Object> | null | undefined,
  promptFallback: string = ''
): HeldMessageData | undefined {
  const envelope = parseRawObject(rawJsonOrObj);
  const nestedInteraction = asRecord(envelope['interaction']);
  const interaction = Object.keys(nestedInteraction).length > 0 ? nestedInteraction : envelope;
  const dialog = asRecord(interaction['dialog']);
  if (Object.keys(dialog).length === 0) return undefined;
  const heldRaw = dialog['held'];
  if (!heldRaw || typeof heldRaw !== 'object' || Array.isArray(heldRaw)) return undefined;
  const held = asRecord(heldRaw);
  const cause = normalizeHeldCause(cleanStr(held['cause']));
  const deliver = cleanStr(held['deliver']);
  const deny = cleanStr(held['deny']);
  const from = cleanStr(held['from']);
  const fromRuntime = cleanStr(held['from_runtime']);
  const fromSession = cleanStr(held['from_session']);
  const text = rawStr(held['text']);
  const detailFallback = cleanStr(dialog['detail']) || (promptFallback || '').trim();
  const pressable = Boolean(deliver && deny);
  return {
    cause,
    deliver,
    deny,
    from,
    fromRuntime,
    fromSession,
    text,
    detailFallback,
    pressable
  };
}

export function heldWhy(cause: string, from: string): HeldWhyResult {
  const sender = (from || '').trim();
  if (cause === 'no_mode') return { key: 'held_why_no_mode', from: sender };
  if (cause === 'mismatch') {
    return sender
      ? { key: 'held_why_mismatch', from: sender }
      : { key: 'held_why_mismatch_unknown', from: '' };
  }
  if (cause === 'setting') return { key: 'held_why_setting', from: '' };
  return { key: '', from: '' };
}

export function heldDisplaySender(held: HeldMessageData): string {
  const parts: string[] = [];
  if (held.from) parts.push(held.from);
  if (held.fromRuntime) parts.push(held.fromRuntime);
  return parts.join(' · ');
}

export function heldBodyText(held: HeldMessageData): string {
  if (held.text.trim()) return held.text;
  return held.detailFallback;
}

export function heldMessagePreview(
  text: string,
  maxLines: number = 6,
  maxChars: number = 420
): HeldMessagePreview {
  const normalized = (text || '').trim();
  if (!normalized) return { text: '', truncated: false };
  const lines = normalized.split(/\r?\n/);
  const lineLimit = Math.max(1, maxLines);
  let clippedLines = lines;
  let truncated = false;
  if (lines.length > lineLimit) {
    clippedLines = lines.slice(0, lineLimit);
    truncated = true;
  }
  let joined = clippedLines.join('\n').trim();
  if (joined.length > maxChars) {
    joined = joined.slice(0, maxChars).trimEnd() + '…';
    truncated = true;
  }
  return { text: joined, truncated };
}

export function heldResolutionOption(
  held: HeldMessageData | undefined,
  action: 'deliver' | 'deny'
): string {
  if (!held || !held.pressable) return '';
  return action === 'deliver' ? held.deliver : held.deny;
}

export function heldResolutionSummaryKey(
  held: HeldMessageData | undefined,
  optionKey: string
): '' | 'held_delivered' | 'held_not_delivered' {
  if (!held) return '';
  const clean = (optionKey || '').trim();
  if (!clean) return '';
  if (held.deliver && clean === held.deliver) return 'held_delivered';
  if (held.deny && clean === held.deny) return 'held_not_delivered';
  return '';
}
