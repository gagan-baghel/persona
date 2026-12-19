/**
 * Pure data helpers for the opt-in To-Verify Drawer (`verify_drawer` Lab).
 * Mirrors `web/src/views/assistant/VerifyDrawer.tsx` (`9e59eebe0e`): extracts concise
 * summary sentences first, then deliverables, goal, and collapsed verification checks.
 */

import type {
  CardDeliverableInput,
  CardDeliverableKind,
  CardDeliverableKindValue,
  CardDeliverableLink,
  UnknownCardDeliverableKind
} from './CardLinks.ts';
import { isKnownCardDeliverableKind, normalizeCardDeliverableLinks } from './CardLinks.ts';

export type VerifyDeliverableKind = 'link' | 'file' | 'image';

export interface VerifyDrawerDeliverable {
  readonly label: string;
  readonly target: string;
  readonly kind: VerifyDeliverableKind;
}

export interface VerifyDrawerCheckItem {
  readonly label: string;
  readonly passed: boolean;
  readonly detail: string;
}

export interface VerifyDrawerContent {
  readonly title: string;
  readonly verdict: string;
  readonly recommend: string;
  readonly summarySentences: string[];
  readonly detailNote: string;
  readonly goal: string;
  readonly deliverables: VerifyDrawerDeliverable[];
  readonly deliverableLinks: CardDeliverableLink[];
  readonly checks: VerifyDrawerCheckItem[];
  readonly passedCheckCount: number;
  readonly totalCheckCount: number;
}

function asRecord(value: Object | undefined): Record<string, Object> | undefined {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return undefined;
  return value as Record<string, Object>;
}

function asText(value: Object | undefined): string {
  return typeof value === 'string' ? value.trim() : '';
}

function forwardableDeliverableKind(rawKind: Object | undefined): CardDeliverableKind | undefined {
  if (typeof rawKind === 'string') {
    const trimmed = rawKind.trim();
    return isKnownCardDeliverableKind(trimmed) ? (trimmed as CardDeliverableKindValue) : undefined;
  }
  const obj = asRecord(rawKind);
  if (obj) {
    const unknownText = asText(obj['unknown']);
    if (unknownText) {
      const preserved: UnknownCardDeliverableKind = { unknown: unknownText };
      return preserved;
    }
  }
  return undefined;
}

function stripInlineMarkdown(input: string): string {
  if (!input) return '';
  let text = input
    .replace(/!\[([^\]]*)\]\([^)]+\)/g, '$1')
    .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
    .replace(/`([^`]+)`/g, '$1')
    .replace(/[*_~]+([^*_~\n]+)[*_~]+/g, '$1')
    .replace(/^#+\s+/gm, '')
    .replace(/\s+/g, ' ')
    .trim();
  return text;
}

function splitSentences(text: string): string[] {
  const cleaned = stripInlineMarkdown(text);
  if (!cleaned) return [];
  const rawParts = cleaned.split(/(?<=[.!?。！？])\s+|(?<=[。！？])(?=\S)/);
  const out: string[] = [];
  for (let i = 0; i < rawParts.length; i++) {
    const part = rawParts[i].trim();
    if (part) out.push(part);
  }
  return out.length > 0 ? out : [cleaned];
}

function looksLikeImage(label: string, target: string, mime: string): boolean {
  if (mime.toLowerCase().startsWith('image/')) return true;
  const probe = (target || label).toLowerCase();
  return /\.(png|jpe?g|gif|webp|bmp|heic)(\?.*)?$/.test(probe);
}

function parseDeliverables(todo: Record<string, Object> | undefined): VerifyDrawerDeliverable[] {
  if (!todo) return [];
  const raw = todo['deliverables'];
  if (!Array.isArray(raw)) return [];
  const out: VerifyDrawerDeliverable[] = [];
  const seen = new Set<string>();
  const arr = raw as Object[];
  for (let i = 0; i < arr.length && out.length < 12; i++) {
    const entry = arr[i];
    if (typeof entry === 'string') {
      const target = entry.trim();
      if (!target || seen.has(target)) continue;
      seen.add(target);
      const kind: VerifyDeliverableKind = looksLikeImage(target, target, '')
        ? 'image'
        : (/^https?:\/\//i.test(target) ? 'link' : 'file');
      out.push({ label: target, target, kind });
      continue;
    }
    const rec = asRecord(entry);
    if (!rec) continue;
    const target = asText(rec['url']) || asText(rec['href']) || asText(rec['path']) || asText(rec['file']);
    const label = asText(rec['label']) || asText(rec['title']) || asText(rec['name']) || target;
    if (!label && !target) continue;
    const key = (target || label).toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    const mime = asText(rec['mime_type']) || asText(rec['content_type']);
    const rawKind = asText(rec['kind']).toLowerCase();
    let kind: VerifyDeliverableKind = 'file';
    if (rawKind === 'image' || looksLikeImage(label, target, mime)) kind = 'image';
    else if (rawKind === 'link' || /^https?:\/\//i.test(target)) kind = 'link';
    out.push({ label, target: target || label, kind });
  }
  return out;
}

function parseChecks(todo: Record<string, Object> | undefined): VerifyDrawerCheckItem[] {
  if (!todo) return [];
  const supervision = asRecord(todo['supervision']);
  if (!supervision) return [];
  let rawChecks = supervision['checks'];
  if (!Array.isArray(rawChecks) && Array.isArray(supervision['reviews'])) {
    const reviews = supervision['reviews'] as Object[];
    for (let i = reviews.length - 1; i >= 0; i--) {
      const rev = asRecord(reviews[i]);
      if (rev && Array.isArray(rev['checks'])) {
        rawChecks = rev['checks'];
        break;
      }
    }
  }
  if (!Array.isArray(rawChecks)) return [];
  const out: VerifyDrawerCheckItem[] = [];
  const arr = rawChecks as Object[];
  for (let i = 0; i < arr.length && out.length < 24; i++) {
    const rec = asRecord(arr[i]);
    if (!rec) continue;
    const label = asText(rec['label']) || asText(rec['title']) || asText(rec['name']);
    if (!label) continue;
    const status = asText(rec['status']).toLowerCase();
    const passed = rec['passed'] === true || rec['ok'] === true || status === 'passed' || status === 'ok' || status === 'pass';
    const detail = stripInlineMarkdown(asText(rec['detail']) || asText(rec['note']) || asText(rec['reason']));
    out.push({ label, passed, detail });
  }
  return out;
}

function extractSupervisionSources(todo: Record<string, Object> | undefined): string[] {
  if (!todo) return [];
  const supervision = asRecord(todo['supervision']);
  if (!supervision) return [];
  const rawReviews = supervision['reviews'];
  if (!Array.isArray(rawReviews)) return [];
  const reviews = rawReviews as Object[];
  for (let i = reviews.length - 1; i >= 0; i--) {
    const rev = asRecord(reviews[i]);
    if (!rev) continue;
    const note = asText(rev['note']);
    const reason = asText(rev['reason']);
    const sources: string[] = [];
    if (note) sources.push(note);
    if (reason && reason !== note) sources.push(reason);
    if (sources.length > 0) return sources;
  }
  return [];
}

/**
 * Formats one verification card/todo pair into summary sentences (max 2),
 * deliverables, goal, and collapsed verification checks.
 */
export function buildVerifyDrawerContent(
  row: Record<string, Object>,
  todo?: Record<string, Object>
): VerifyDrawerContent {
  const title = asText(row['title']) || (todo ? asText(todo['title']) : '');
  const verdict = asText(row['verdict']);
  const recommend = asText(row['recommend']);
  const rawDetail = stripInlineMarkdown(asText(row['detail']));

  const sources = extractSupervisionSources(todo);
  if (sources.length === 0) {
    if (verdict) sources.push(verdict);
    if (rawDetail && rawDetail !== verdict) sources.push(rawDetail);
  }

  const summarySentences: string[] = [];
  const seenSentences = new Set<string>();
  for (let i = 0; i < sources.length && summarySentences.length < 2; i++) {
    const parts = splitSentences(sources[i]);
    for (let j = 0; j < parts.length && summarySentences.length < 2; j++) {
      const sentence = parts[j];
      if (!seenSentences.has(sentence)) {
        seenSentences.add(sentence);
        summarySentences.push(sentence);
      }
    }
  }

  const joinedSummary = summarySentences.join(' ');
  const detailNote = rawDetail && rawDetail !== joinedSummary && !summarySentences.includes(rawDetail) ? rawDetail : '';

  const rawGoal = todo ? (asText(todo['goal']) || asText(todo['prompt'])) : '';
  const cleanedGoal = stripInlineMarkdown(rawGoal);
  const goal = cleanedGoal && cleanedGoal !== title ? cleanedGoal : '';

  const deliverables = parseDeliverables(todo);
  const resolvedTodoId = asText(row?.['id']) || asText(todo?.['id']);
  const structuredInputs: (CardDeliverableInput | Record<string, Object>)[] = [];
  const legacyUrls: string[] = [];

  if (row && Array.isArray(row['links'])) {
    const rowLinks = row['links'] as Object[];
    for (let i = 0; i < rowLinks.length; i++) {
      const rec = asRecord(rowLinks[i]);
      if (rec) structuredInputs.push(rec);
    }
  }

  const todoAsk = todo ? asRecord(todo['ask']) : undefined;
  if (todoAsk && Array.isArray(todoAsk['links'])) {
    const askLinks = todoAsk['links'] as Object[];
    for (let i = 0; i < askLinks.length; i++) {
      const rec = asRecord(askLinks[i]);
      if (rec) structuredInputs.push(rec);
    }
  }
  if (todo && Array.isArray(todo['links'])) {
    const rootLinks = todo['links'] as Object[];
    for (let i = 0; i < rootLinks.length; i++) {
      const rec = asRecord(rootLinks[i]);
      if (rec) structuredInputs.push(rec);
    }
  }
  const todoDelivery = todo ? asRecord(todo['delivery']) : undefined;
  if (todoDelivery && Array.isArray(todoDelivery['links'])) {
    const deliveryLinks = todoDelivery['links'] as Object[];
    for (let i = 0; i < deliveryLinks.length; i++) {
      const rec = asRecord(deliveryLinks[i]);
      if (rec) structuredInputs.push(rec);
    }
  }
  if (todo && Array.isArray(todo['deliverables'])) {
    const rawArr = todo['deliverables'] as Object[];
    for (let i = 0; i < rawArr.length; i++) {
      const entry = rawArr[i];
      if (typeof entry === 'string') {
        const trimmed = entry.trim();
        if (trimmed) legacyUrls.push(trimmed);
        continue;
      }
      const rec = asRecord(entry);
      if (!rec) continue;
      const urlOrHref = asText(rec['url']) || asText(rec['href']);
      if (!urlOrHref) continue;
      const label = asText(rec['label']) || asText(rec['title']) || asText(rec['name']);
      structuredInputs.push({
        label,
        url: urlOrHref,
        kind: forwardableDeliverableKind(rec['kind'])
      });
    }
  }

  if (row) {
    legacyUrls.push(asText(row['evidence_link']), asText(row['evidence_url']), asText(row['url']));
  }
  if (todoAsk) {
    legacyUrls.push(
      asText(todoAsk['evidence_link']),
      asText(todoAsk['evidence_url']),
      asText(todoAsk['link']),
      asText(todoAsk['url'])
    );
  }
  if (todo) {
    legacyUrls.push(
      asText(todo['evidence_link']),
      asText(todo['evidence_url']),
      asText(todo['pr_url']),
      asText(todo['url'])
    );
  }
  if (todoDelivery) {
    legacyUrls.push(asText(todoDelivery['url']), asText(todoDelivery['link']));
  }

  const deliverableLinks = normalizeCardDeliverableLinks(structuredInputs, legacyUrls, resolvedTodoId);
  const checks = parseChecks(todo);
  let passedCheckCount = 0;
  for (let i = 0; i < checks.length; i++) {
    if (checks[i].passed) passedCheckCount++;
  }

  return {
    title,
    verdict,
    recommend,
    summarySentences,
    detailNote,
    goal,
    deliverables,
    deliverableLinks,
    checks,
    passedCheckCount,
    totalCheckCount: checks.length
  };
}
