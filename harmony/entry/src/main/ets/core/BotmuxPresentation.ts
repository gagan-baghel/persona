/**
 * Pure TypeScript decoding and display presentation for BotMux transcript items (`Item.botmux`)
 * and `Session.botmux_external_trigger` / `Session.botmux_external_trigger_reason`.
 * Mirrors `apple/Packages/PersonaKit/Sources/PersonaKit/BotmuxDisplay.swift`,
 * `apple/Persona/Views/Chat/BotmuxPresentation.swift`, and `server/internal/proto/item.go`.
 */

import type { ToolTurnProjection } from './Domain';
import { formatWhen, isMeaningfulTime, parseTimeMs } from './TimeRule.ts';

export type BotmuxDisplayMode = 'decode' | 'all';

export interface BotmuxAttachmentMeta {
  readonly kind: string;
  readonly name?: string;
  readonly mime_type?: string;
}

export interface BotmuxMessage {
  readonly kind: string;
  readonly text: string;
  readonly sender?: string;
  readonly sender_type?: string;
  readonly quoted: boolean;
  readonly topic_context: boolean;
  readonly thread: boolean;
  readonly attachments: number;
  readonly attachment_meta: readonly BotmuxAttachmentMeta[];
  readonly mentions: readonly string[];
  readonly source?: string;
  readonly final: boolean;
  readonly voice: boolean;
  readonly truncated: boolean;
}

export interface BotmuxExternalTrigger {
  readonly active: boolean;
  readonly reason: string;
}

export interface BotmuxSyntheticReply {
  readonly id: string;
  readonly itemId: string;
  readonly at: number;
  readonly botmux: BotmuxMessage;
}

function asRecord(value: Object | undefined): Record<string, Object> | undefined {
  if (value === null || value === undefined || typeof value !== 'object' || Array.isArray(value)) {
    return undefined;
  }
  return value as Record<string, Object>;
}

function str(rec: Record<string, Object> | undefined, key: string): string {
  const val = rec?.[key];
  return typeof val === 'string' ? val : '';
}

export function parseBotmuxMessage(raw: Object | undefined): BotmuxMessage | undefined {
  const rec = asRecord(raw);
  if (!rec) return undefined;
  const kind = str(rec, 'kind').trim();
  if (!kind) return undefined;
  const text = str(rec, 'text');
  const attachmentsRaw = rec['attachments'];
  const attachments = typeof attachmentsRaw === 'number' && Number.isFinite(attachmentsRaw)
    ? Math.max(0, Math.trunc(attachmentsRaw))
    : 0;

  const attachmentMeta: BotmuxAttachmentMeta[] = [];
  if (Array.isArray(rec['attachment_meta'])) {
    for (const item of rec['attachment_meta'] as Object[]) {
      const m = asRecord(item);
      if (!m) continue;
      const aKind = str(m, 'kind').trim();
      if (!aKind) continue;
      attachmentMeta.push({
        kind: aKind,
        name: str(m, 'name').trim() || undefined,
        mime_type: str(m, 'mime_type').trim() || undefined
      });
    }
  }

  const mentions: string[] = Array.isArray(rec['mentions'])
    ? (rec['mentions'] as Object[])
        .filter((v: Object) => typeof v === 'string')
        .map((v: Object) => (v as string).trim())
        .filter((v: string) => v.length > 0)
    : [];

  return {
    kind,
    text,
    sender: str(rec, 'sender').trim() || undefined,
    sender_type: str(rec, 'sender_type').trim() || undefined,
    quoted: rec['quoted'] === true,
    topic_context: rec['topic_context'] === true,
    thread: rec['thread'] === true,
    attachments,
    attachment_meta: attachmentMeta,
    mentions,
    source: str(rec, 'source').trim() || undefined,
    final: rec['final'] === true,
    voice: rec['voice'] === true,
    truncated: rec['truncated'] === true
  };
}

export function isBotmuxInbound(msg: BotmuxMessage): boolean {
  return msg.kind === 'message' || msg.kind === 'trigger';
}

export function hidesBotmuxSentinel(text: string | undefined, role: string, mode: BotmuxDisplayMode): boolean {
  return mode === 'decode' && role === 'assistant' && (text || '').trim() === 'BOTMUX_NOTHING_TO_SEND';
}

export function needsBotmuxReplyPlaceholder(msg: BotmuxMessage): boolean {
  return msg.kind === 'reply' && msg.attachments === 0 && msg.text.trim().length === 0;
}

export function isBotmuxSessionData(sessionData: Record<string, Object> | undefined): boolean {
  if (!sessionData) return false;
  return (
    str(sessionData, 'host').trim() === 'botmux' ||
    str(sessionData, 'host_kind').trim() === 'botmux' ||
    sessionData['botmux_external_trigger'] === true
  );
}

export function parseBotmuxExternalTrigger(sessionData: Record<string, Object> | undefined): BotmuxExternalTrigger | undefined {
  if (!sessionData || sessionData['botmux_external_trigger'] !== true) return undefined;
  return {
    active: true,
    reason: str(sessionData, 'botmux_external_trigger_reason').trim()
  };
}

export function normalizeBotmuxTimestampMs(rawAt: string | number | undefined | null): number {
  if (typeof rawAt === 'number') {
    if (!Number.isFinite(rawAt) || rawAt <= 0) return Number.NaN;
    return rawAt < 1e11 ? rawAt * 1000 : rawAt;
  }
  return parseTimeMs(rawAt);
}

export function formatBotmuxTimestamp(
  rawAt: string | number | undefined | null,
  nowMs: number = Date.now(),
  locale: string = 'en',
  timeZone?: string
): string {
  const ms = normalizeBotmuxTimestampMs(rawAt);
  if (!isMeaningfulTime(ms, nowMs)) return '';
  return formatWhen(ms, nowMs, locale, timeZone);
}

export function extractBotmuxRepliesFromWork(work: ToolTurnProjection | undefined): BotmuxSyntheticReply[] {
  if (!work) return [];
  const replies: BotmuxSyntheticReply[] = [];
  for (const step of work.inspectionSteps) {
    if (step.kind === 'tool') {
      const outcome = asRecord(step.result?.outcome as Object | undefined);
      const stopped = outcome?.['stopped'] === true;
      if (step.result === null || step.failed || stopped) continue;
      const msg = parseBotmuxMessage(step.use['botmux'] as Object | undefined);
      if (msg && msg.kind === 'reply') {
        const tsRaw = typeof step.use['ts'] === 'string' ? Date.parse(step.use['ts'] as string) : 0;
        replies.push({
          id: step.id + '#botmux-reply',
          itemId: step.id,
          at: isMeaningfulTime(tsRaw) ? tsRaw : 0,
          botmux: msg
        });
      }
    } else if (step.kind === 'fold') {
      const fold = step.item.fold as Record<string, Object> | undefined;
      const foldedList = fold?.['botmux'];
      if (Array.isArray(foldedList)) {
        for (let i = 0; i < foldedList.length; i++) {
          const msg = parseBotmuxMessage(foldedList[i] as Object);
          if (msg && msg.kind === 'reply') {
            const tsRaw = typeof step.item['ts'] === 'string' ? Date.parse(step.item['ts'] as string) : 0;
            replies.push({
              id: step.id + '#botmux-reply-' + String(i),
              itemId: step.id,
              at: isMeaningfulTime(tsRaw) ? tsRaw : 0,
              botmux: msg
            });
          }
        }
      }
    }
  }
  return replies;
}
