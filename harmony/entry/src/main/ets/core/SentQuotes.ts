/**
 * Leading `> ` quote splitter for user chat bubbles (`#24874`, parity with
 * `android/.../SentQuotes.kt`, `web/src/lib/drafts.ts` `splitQuotes`, and `apple/.../MessageComments.swift`).
 */

export interface SentQuoteTaskMeta {
  readonly title: string;
  readonly id?: string;
}

export interface SentQuoteSourceMeta {
  readonly title: string;
  readonly url: string;
}

export interface SentQuoteBlock {
  readonly quoted: string;
  readonly task?: SentQuoteTaskMeta;
  readonly source?: SentQuoteSourceMeta;
}

export interface SentQuotesSplit {
  readonly hasQuotes: boolean;
  readonly onlyQuotes: boolean;
  readonly quotes: readonly SentQuoteBlock[];
  readonly rest: string;
}

const TASK_LINE_RE = /^\[([^\]]+)\]\(task:([^)\s]+)\)$|^Task:\s*(.+)$/;
const SOURCE_LINK_RE = /^\[([^\]]+)\]\(((?:\/persona\/|\/s\/)[^)\s]+)\)$/;
const COMMENT_HEAD_RE = /^(?:\*\*)?(?:Comment|批注|コメント)\s+\d+/i;

function splitSingleLeadingQuote(source: string): { quote: string; rest: string } | null {
  if (!source) return null;
  const normalized = source.replace(/\r\n/g, '\n');
  const lines = normalized.split('\n');
  const quoteLines: string[] = [];
  let idx = 0;
  while (idx < lines.length) {
    const line = lines[idx];
    if (line.startsWith('> ')) {
      quoteLines.push(line.slice(2));
      idx++;
    } else if (line.startsWith('>')) {
      quoteLines.push(line.slice(1));
      idx++;
    } else {
      break;
    }
  }
  if (quoteLines.length === 0) return null;
  // Require at least one separating blank line OR end-of-message OR comment continuation
  const quoteText = quoteLines.join('\n').trim();
  if (!quoteText) return null;
  while (idx < lines.length && lines[idx].trim().length === 0) {
    idx++;
  }
  const rest = lines.slice(idx).join('\n');
  return { quote: quoteText, rest };
}

export function parseSentQuote(rawQuote: string): SentQuoteBlock {
  const lines = rawQuote.replace(/\r\n/g, '\n').split('\n');
  const first = lines[0]?.trim() || '';
  const taskMatch = TASK_LINE_RE.exec(first);
  if (taskMatch) {
    const title = (taskMatch[1] || taskMatch[3] || '').trim();
    const id = taskMatch[2] ? taskMatch[2].trim() : undefined;
    const body = lines.slice(1).join('\n').trim();
    if (title) {
      return id
        ? { quoted: body || title, task: { title, id } }
        : { quoted: body || title, task: { title } };
    }
  }
  const sourceMatch = SOURCE_LINK_RE.exec(first);
  if (sourceMatch) {
    const title = sourceMatch[1].trim();
    const url = sourceMatch[2].trim();
    const body = lines.slice(1).join('\n').trim();
    if (title && url) {
      return { quoted: body || title, source: { title, url } };
    }
  }
  return { quoted: rawQuote };
}

/** Splits leading `> ` quote block(s) from the typed reply words below them. */
export function splitSentQuotes(text: string): SentQuotesSplit {
  if (!text || !text.startsWith('>')) {
    return { hasQuotes: false, onlyQuotes: false, quotes: [], rest: text };
  }
  const first = splitSingleLeadingQuote(text);
  if (!first) {
    return { hasQuotes: false, onlyQuotes: false, quotes: [], rest: text };
  }
  const rawQuotes: string[] = [first.quote];
  let rest = first.rest;
  while (rest.startsWith('>')) {
    const next = splitSingleLeadingQuote(rest);
    if (!next) break;
    const firstHead = next.quote.split('\n')[0]?.trim() || '';
    if (!COMMENT_HEAD_RE.test(firstHead) && !TASK_LINE_RE.test(firstHead)) break;
    rawQuotes.push(next.quote);
    rest = next.rest;
  }
  const quotes = rawQuotes.map((entry: string): SentQuoteBlock => parseSentQuote(entry));
  const cleanRest = rest.trimStart();
  return {
    hasQuotes: quotes.length > 0,
    onlyQuotes: quotes.length > 0 && cleanRest.trim().length === 0,
    quotes,
    rest: cleanRest
  };
}

/** Returns ONLY typed words outside leading quotes so `BubbleFold` measures typed words (#24874). */
export function sentQuoteTypedText(text: string): string {
  const split = splitSentQuotes(text);
  return split.hasQuotes ? split.rest : text;
}
