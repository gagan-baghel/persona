export interface CardReplyValueEntry {
  readonly key: string;
  readonly value: string;
}

export interface AssistantActionTag {
  readonly view: string;
  readonly action: string;
  readonly values: Record<string, string>;
  readonly html?: string;
}

export interface CardReplyParsed {
  readonly text: string;
  readonly viewId: string;
  readonly action: string;
  readonly values: Record<string, string>;
  readonly sortedValues: readonly CardReplyValueEntry[];
  readonly summary: string;
}

export type CardReplyPresentation = 'attached' | 'receipt' | 'bubble';

export interface CardReplyPlacementItem {
  readonly messageId: string;
  readonly viewId: string;
  readonly targetLineId: string;
  readonly parsed: CardReplyParsed;
}

export interface CardReplyEvalOptions {
  readonly inOutbox: boolean;
  readonly editing: boolean;
  readonly hasForward: boolean;
  readonly hasOtherSource: boolean;
  readonly hasMedia: boolean;
  readonly hasQuotes?: boolean;
  readonly cardPresent: boolean;
  readonly adjacentToCard?: boolean;
}

export interface CardReplyTimelineEntry {
  readonly lineId: string;
  readonly role: string;
  readonly messageId?: string;
  readonly cardViewId?: string;
  readonly cardItemId?: string;
  readonly isDayDivider?: boolean;
  readonly cardReply?: CardReplyParsed;
  readonly inOutbox?: boolean;
  readonly editing?: boolean;
  readonly hasForward?: boolean;
  readonly hasOtherSource?: boolean;
  readonly hasMedia?: boolean;
  readonly hasQuotes?: boolean;
}

export interface CardReplyPlacementPlan {
  readonly hiddenUserIds: ReadonlySet<string>;
  readonly attachedByCardLineId: ReadonlyMap<string, readonly CardReplyPlacementItem[]>;
  readonly receiptByMessageId: ReadonlyMap<string, CardReplyPlacementItem>;
  readonly outboxBadgeMessageIds: ReadonlySet<string>;
}

const ACTION_TAG_SUFFIX_RE = /<persona-action\b([^>]*)>([\s\S]*?)<\/persona-action>\s*$/;
const ATTR_RE = /([a-zA-Z0-9_-]+)\s*=\s*(?:"([^"]*)"|'([^']*)')/g;
const OPENING_FENCE_RE = /^ {0,3}(`{3,}|~{3,})(.*)$/;

function unescapeXml(value: string): string {
  return value
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&apos;/g, '\'')
    .replace(/&#39;/g, '\'')
    .replace(/&amp;/g, '&');
}

/** Matches Apple's `AssistantViewBlocks.isInsideFence` check so examples inside code fences stay untouched. */
export function isInsideMarkdownFence(source: string, offset: number): boolean {
  const prefix = source.slice(0, Math.max(0, offset));
  const lines = prefix.split('\n');
  let fenceChar = '';
  let fenceLen = 0;
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i].replace(/\r$/, '');
    const m = OPENING_FENCE_RE.exec(line);
    if (!m) continue;
    const seq = m[1];
    const info = m[2];
    if (!fenceChar) {
      if (seq[0] === '`' && info.includes('`')) continue;
      fenceChar = seq[0];
      fenceLen = seq.length;
    } else if (seq[0] === fenceChar && seq.length >= fenceLen && info.trim().length === 0) {
      fenceChar = '';
      fenceLen = 0;
    }
  }
  return fenceChar.length > 0;
}

export function sortedCardReplyValues(values: Record<string, string>): CardReplyValueEntry[] {
  const keys = Object.keys(values).sort((a: string, b: string): number => (a < b ? -1 : a > b ? 1 : 0));
  return keys.map((key: string): CardReplyValueEntry => ({ key, value: values[key] }));
}

export function buildCardReplySummary(
  sortedValues: readonly CardReplyValueEntry[],
  action: string,
  text: string
): string {
  const parts: string[] = [];
  for (let i = 0; i < sortedValues.length; i++) {
    const val = sortedValues[i].value.trim();
    if (val) parts.push(val);
  }
  if (parts.length > 0) return parts.join(' · ');
  const firstLine = text.split('\n').map((line: string) => line.trim()).find((line: string) => line.length > 0) || '';
  return firstLine || action;
}

/** Strictly parses a trailing `<persona-action view="..." action="...">{"values":{...}}</persona-action>` tag. */
export function parseAssistantActionSource(source: string): CardReplyParsed | null {
  if (!source || !source.includes('<persona-action')) return null;
  const match = ACTION_TAG_SUFFIX_RE.exec(source);
  if (!match) return null;
  if (isInsideMarkdownFence(source, match.index)) return null;

  const attrText = match[1] || '';
  const rawBody = (match[2] || '').trim();
  let view = '';
  let action = '';
  ATTR_RE.lastIndex = 0;
  let attrMatch: RegExpExecArray | null = ATTR_RE.exec(attrText);
  while (attrMatch !== null) {
    const attrName = attrMatch[1].toLowerCase();
    const attrVal = unescapeXml(attrMatch[2] !== undefined ? attrMatch[2] : (attrMatch[3] || '')).trim();
    if (attrName === 'view') view = attrVal;
    else if (attrName === 'action') action = attrVal;
    attrMatch = ATTR_RE.exec(attrText);
  }
  if (!view || !action) return null;

  let decoded: Record<string, Object> | null = null;
  try {
    const parsed = JSON.parse(rawBody) as Object;
    if (parsed !== null && typeof parsed === 'object' && !Array.isArray(parsed)) {
      decoded = parsed as Record<string, Object>;
    }
  } catch (_) {
    return null;
  }
  if (!decoded) return null;
  const rawValues = decoded['values'];
  if (!rawValues || typeof rawValues !== 'object' || Array.isArray(rawValues)) return null;
  const valuesObj = rawValues as Record<string, Object>;
  const values: Record<string, string> = {};
  const valueKeys = Object.keys(valuesObj);
  for (let i = 0; i < valueKeys.length; i++) {
    const k = valueKeys[i];
    const v = valuesObj[k];
    if (typeof v !== 'string') return null;
    values[k] = v;
  }
  const htmlVal = decoded['html'];
  if (htmlVal !== undefined && typeof htmlVal !== 'string') return null;

  const cleanText = source.slice(0, match.index).replace(/[\r\n]+$/, '').trimEnd();
  const sorted = sortedCardReplyValues(values);
  return {
    text: cleanText,
    viewId: view,
    action,
    values,
    sortedValues: sorted,
    summary: buildCardReplySummary(sorted, action, cleanText)
  };
}

/** The text item a body card key names (`<item id>/<n>`), or the view ID itself for a feed card. */
export function cardItemOf(viewId: string): string {
  const slash = viewId.lastIndexOf('/');
  return slash > 0 ? viewId.slice(0, slash) : viewId;
}

export function evaluateCardReplyPresentation(options: CardReplyEvalOptions): CardReplyPresentation {
  if (
    options.inOutbox ||
    options.editing ||
    options.hasForward ||
    options.hasOtherSource ||
    options.hasQuotes === true ||
    options.hasMedia
  ) {
    return 'bubble';
  }
  const adjacent = options.adjacentToCard !== undefined ? options.adjacentToCard : options.cardPresent;
  return options.cardPresent && adjacent ? 'attached' : 'receipt';
}

export function extractFeedViewId(card: Record<string, Object> | undefined): string {
  if (!card || card['kind'] !== 'view') return '';
  const body = card['body'];
  if (body && typeof body === 'object' && !Array.isArray(body)) {
    const bodyRec = body as Record<string, Object>;
    const view = bodyRec['view'];
    if (view && typeof view === 'object' && !Array.isArray(view)) {
      const vid = (view as Record<string, Object>)['id'];
      if (typeof vid === 'string' && vid.trim()) return vid.trim();
    }
    if (typeof bodyRec['view_id'] === 'string' && (bodyRec['view_id'] as string).trim()) {
      return (bodyRec['view_id'] as string).trim();
    }
  }
  if (typeof card['ref'] === 'string' && (card['ref'] as string).trim()) {
    return (card['ref'] as string).trim();
  }
  return '';
}

function previousVisibleTimelineEntry(
  entries: readonly CardReplyTimelineEntry[],
  index: number
): CardReplyTimelineEntry | undefined {
  for (let i = index - 1; i >= 0; i--) {
    if (entries[i].isDayDivider === true) continue;
    return entries[i];
  }
  return undefined;
}

export function placeCardReplies(entries: readonly CardReplyTimelineEntry[]): CardReplyPlacementPlan {
  const hiddenUserIds = new Set<string>();
  const attachedByCardLineId = new Map<string, CardReplyPlacementItem[]>();
  const receiptByMessageId = new Map<string, CardReplyPlacementItem>();
  const outboxBadgeMessageIds = new Set<string>();
  const cardLineByViewId = new Map<string, string>();
  const cardLineByItemId = new Map<string, string>();

  for (let i = 0; i < entries.length; i++) {
    const entry = entries[i];
    if (entry.cardViewId && !cardLineByViewId.has(entry.cardViewId)) {
      cardLineByViewId.set(entry.cardViewId, entry.lineId);
    }
    if (entry.role === 'assistant' && entry.cardItemId && !cardLineByItemId.has(entry.cardItemId)) {
      cardLineByItemId.set(entry.cardItemId, entry.lineId);
    }
  }

  for (let i = 0; i < entries.length; i++) {
    const entry = entries[i];
    if (entry.role !== 'user' || !entry.cardReply || !entry.messageId) continue;
    const rawViewId = entry.cardReply.viewId;
    const itemId = cardItemOf(rawViewId);
    const cardLineId = cardLineByViewId.get(rawViewId) || cardLineByItemId.get(itemId) || '';
    const prev = previousVisibleTimelineEntry(entries, i);
    const adjacentToCard = prev !== undefined && (
      (prev.cardViewId !== undefined && prev.cardViewId === rawViewId) ||
      (prev.role === 'assistant' && prev.cardItemId !== undefined && prev.cardItemId === itemId)
    );
    const presentation = evaluateCardReplyPresentation({
      inOutbox: entry.inOutbox === true,
      editing: entry.editing === true,
      hasForward: entry.hasForward === true,
      hasOtherSource: entry.hasOtherSource === true,
      hasMedia: entry.hasMedia === true,
      hasQuotes: entry.hasQuotes === true,
      cardPresent: cardLineId.length > 0,
      adjacentToCard
    });
    const item: CardReplyPlacementItem = {
      messageId: entry.messageId,
      viewId: rawViewId,
      targetLineId: cardLineId,
      parsed: entry.cardReply
    };
    if (presentation === 'attached') {
      hiddenUserIds.add(entry.messageId);
      const list = attachedByCardLineId.get(cardLineId) || [];
      list.push(item);
      attachedByCardLineId.set(cardLineId, list);
    } else if (presentation === 'receipt') {
      receiptByMessageId.set(entry.messageId, item);
    } else {
      outboxBadgeMessageIds.add(entry.messageId);
    }
  }

  return {
    hiddenUserIds,
    attachedByCardLineId,
    receiptByMessageId,
    outboxBadgeMessageIds
  };
}
