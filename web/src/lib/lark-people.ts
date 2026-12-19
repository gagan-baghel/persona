// @ someone on Feishu from a text box (the phone's LarkMentions): the `@name` being typed, the draft once a person is
// picked, and which of the picked people the text still @s when it is sent. The text holds each `@name`; `mentions`
// says who that is, as a Feishu chat message does. ui/LarkPeoplePicker.tsx is the menu; where the people come from is
// the caller's (a document's comments: documents/people; a chat: its members). No DOM here.

export interface LarkPerson {
  user_id: string;
  name: string;
  avatar?: string;
  avatar_url?: string;
}

export interface PersonToken {
  /** Offset of the `@`. */
  start: number;
  /** Offset just past the query (the caret). */
  end: number;
  query: string;
}

const MENTION_ASCII_EMAIL_LOCAL_RE = /^[A-Za-z0-9._%+-]$/;
const MENTION_CJK_CHAR_RE = /^[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}]$/u;
// Align strictly with Go unicode.IsLetter || unicode.IsDigit (Nd) || unicode.IsMark (M).
const MENTION_LEADING_WORD_CHAR_RE = /^[\p{L}\p{Nd}\p{M}]$/u;
const MENTION_TRAILING_WORD_CHAR_RE = /^[\p{L}\p{Nd}\p{M}_-]$/u;

export function isMentionLeadingBoundary(text: string, atIdx: number): boolean {
  if (atIdx <= 0) return true;
  let prevIdx = atIdx - 1;
  const codeUnit = text.charCodeAt(prevIdx);
  if (codeUnit >= 0xdc00 && codeUnit <= 0xdfff && prevIdx > 0) {
    const hi = text.charCodeAt(prevIdx - 1);
    if (hi >= 0xd800 && hi <= 0xdbff) prevIdx--;
  }
  const cp = text.codePointAt(prevIdx);
  if (cp === undefined) return true;
  const ch = String.fromCodePoint(cp);
  if (cp < 0x80) return !MENTION_ASCII_EMAIL_LOCAL_RE.test(ch);
  if (MENTION_CJK_CHAR_RE.test(ch)) return true;
  return !MENTION_LEADING_WORD_CHAR_RE.test(ch);
}

export function isMentionTrailingBoundary(text: string, afterIdx: number): boolean {
  if (afterIdx >= text.length) return true;
  const cp = text.codePointAt(afterIdx);
  if (cp === undefined) return true;
  const ch = String.fromCodePoint(cp);
  if (MENTION_CJK_CHAR_RE.test(ch)) return true;
  return !MENTION_TRAILING_WORD_CHAR_RE.test(ch);
}

function parseMentionFenceOpen(line: string): { ch: string; len: number } | null {
  let i = 0;
  while (i < line.length && (line[i] === " " || line[i] === "\t")) i++;
  if (i >= line.length || (line[i] !== "`" && line[i] !== "~")) return null;
  const ch = line[i];
  const start = i;
  while (i < line.length && line[i] === ch) i++;
  const len = i - start;
  if (len < 3) return null;
  if (ch === "`" && line.indexOf("`", i) >= 0) return null;
  return { ch, len };
}

function isMentionFenceClose(line: string, ch: string, len: number): boolean {
  let i = 0;
  while (i < line.length && (line[i] === " " || line[i] === "\t")) i++;
  const start = i;
  while (i < line.length && line[i] === ch) i++;
  if (i - start < len) return false;
  while (i < line.length && (line[i] === " " || line[i] === "\t")) i++;
  return i === line.length;
}

function matchHTTPSchemeLen(s: string, idx: number): number {
  const rem = s.length - idx;
  if (rem >= 8) {
    const p = s.slice(idx, idx + 8).toLowerCase();
    if (p === "https://") return 8;
  }
  if (rem >= 7) {
    const p = s.slice(idx, idx + 7).toLowerCase();
    if (p === "http://") return 7;
  }
  return 0;
}

function isASCIIWhitespaceCode(c: number): boolean {
  return c === 0x20 || c === 0x09 || c === 0x0d || c === 0x0a;
}

function indexCaseFoldCloseAt(s: string, from: number): number {
  for (let i = from; i + 5 <= s.length; i++) {
    if (
      s.charCodeAt(i) === 0x3c && // '<'
      s.charCodeAt(i + 1) === 0x2f && // '/'
      (s.charCodeAt(i + 2) === 0x61 || s.charCodeAt(i + 2) === 0x41) && // 'a'/'A'
      (s.charCodeAt(i + 3) === 0x74 || s.charCodeAt(i + 3) === 0x54) && // 't'/'T'
      s.charCodeAt(i + 4) === 0x3e // '>'
    ) {
      return i;
    }
  }
  return -1;
}

function scanNonFencedMentionSpans(
  text: string,
  from: number,
  to: number,
  spans: Array<{ start: number; end: number }>,
): void {
  if (to <= from) return;
  const chunk = text.slice(from, to);
  const noBacktickClose = new Map<number, number>();
  let noGtFrom = -1;
  let noAtCloseFrom = -1;

  for (let i = 0; i < chunk.length; ) {
    const code = chunk.charCodeAt(i);
    if (code === 0x60) {
      // '`' inline code span (1+ backticks on one line)
      let ticks = 1;
      while (i + ticks < chunk.length && chunk.charCodeAt(i + ticks) === 0x60) ticks++;
      const failedLineEnd = noBacktickClose.get(ticks);
      if (failedLineEnd !== undefined && i < failedLineEnd) {
        i += ticks;
        continue;
      }
      let k = i + ticks;
      let found = -1;
      while (k < chunk.length && chunk.charCodeAt(k) !== 0x0d && chunk.charCodeAt(k) !== 0x0a) {
        if (chunk.charCodeAt(k) === 0x60) {
          let runLen = 1;
          while (k + runLen < chunk.length && chunk.charCodeAt(k + runLen) === 0x60) runLen++;
          if (runLen === ticks && k > i + ticks) {
            found = k + runLen;
            break;
          }
          k += runLen;
          continue;
        }
        k++;
      }
      if (found > 0) {
        spans.push({ start: from + i, end: from + found });
        i = found;
        continue;
      }
      noBacktickClose.set(ticks, k);
      i += ticks;
      continue;
    }

    if (code === 0x5b) {
      // '[' Markdown HTTP(S) link with single-level balanced [...] label and (...) URL
      let depth = 1;
      let k = i + 1;
      while (k < chunk.length && chunk.charCodeAt(k) !== 0x0d && chunk.charCodeAt(k) !== 0x0a) {
        const c = chunk.charCodeAt(k);
        if (c === 0x5b) {
          if (depth === 1) {
            depth = 2;
          } else {
            depth = -1;
            break;
          }
        } else if (c === 0x5d) {
          depth--;
          if (depth === 0) break;
        }
        k++;
      }
      if (depth === 0 && k > i + 1 && k + 1 < chunk.length && chunk.charCodeAt(k + 1) === 0x28) {
        const urlStart = k + 2;
        const schemeLen = matchHTTPSchemeLen(chunk, urlStart);
        if (schemeLen > 0) {
          const schemeEnd = urlStart + schemeLen;
          let u = schemeEnd;
          let parenDepth = 0;
          let linkEnd = -1;
          while (u < chunk.length) {
            const b = chunk.charCodeAt(u);
            if (b <= 0x20 || b === 0x7f || b === 0x3c || b === 0x3e) break;
            if (b === 0x28) {
              if (parenDepth === 0) parenDepth = 1;
              else break;
            } else if (b === 0x29) {
              if (parenDepth === 1) {
                parenDepth = 0;
              } else {
                if (u > schemeEnd) linkEnd = u + 1;
                break;
              }
            }
            u++;
          }
          if (linkEnd > 0) {
            spans.push({ start: from + i, end: from + linkEnd });
            i = linkEnd;
            continue;
          }
        }
      }
      i++;
      continue;
    }

    if (code === 0x68 || code === 0x48) {
      // 'h'/'H' bare HTTP(S) URL
      const schemeLen = matchHTTPSchemeLen(chunk, i);
      if (schemeLen > 0) {
        const schemeEnd = i + schemeLen;
        let u = schemeEnd;
        let parenDepth = 0;
        let openParen = -1;
        while (u < chunk.length) {
          const b = chunk.charCodeAt(u);
          if (
            b <= 0x20 || b >= 0x7f || b === 0x3c || b === 0x3e ||
            b === 0x22 || b === 0x27 || b === 0x2c || b === 0x3b || b === 0x21
          ) {
            break;
          }
          if (b === 0x28) {
            if (parenDepth === 0) {
              parenDepth = 1;
              openParen = u;
            } else {
              break;
            }
          } else if (b === 0x29) {
            if (parenDepth === 1) {
              parenDepth = 0;
              openParen = -1;
            } else {
              break;
            }
          }
          u++;
        }
        if (parenDepth > 0 && openParen >= schemeEnd) u = openParen;
        while (u > schemeEnd) {
          const prev = chunk.charCodeAt(u - 1);
          if (prev === 0x2e || prev === 0x3f || prev === 0x3a) u--;
          else break;
        }
        if (u > schemeEnd) {
          spans.push({ start: from + i, end: from + u });
          i = u;
          continue;
        }
      }
      i++;
      continue;
    }

    if (code === 0x3c) {
      // '<' exact <at(?:\s[^>]*)?>...</at> tag (never matches <at-foo>)
      if (
        i + 3 < chunk.length &&
        (chunk.charCodeAt(i + 1) === 0x61 || chunk.charCodeAt(i + 1) === 0x41) &&
        (chunk.charCodeAt(i + 2) === 0x74 || chunk.charCodeAt(i + 2) === 0x54) &&
        (chunk.charCodeAt(i + 3) === 0x3e || isASCIIWhitespaceCode(chunk.charCodeAt(i + 3)))
      ) {
        let openEnd = -1;
        if (noGtFrom < 0 || i + 3 < noGtFrom) {
          openEnd = chunk.indexOf(">", i + 3);
          if (openEnd < 0) noGtFrom = i + 3;
        }
        if (openEnd >= 0) {
          let closeIdx = -1;
          if (noAtCloseFrom < 0 || openEnd + 1 < noAtCloseFrom) {
            closeIdx = indexCaseFoldCloseAt(chunk, openEnd + 1);
            if (closeIdx < 0) noAtCloseFrom = openEnd + 1;
          }
          if (closeIdx >= 0) {
            const end = closeIdx + 5;
            spans.push({ start: from + i, end: from + end });
            i = end;
            continue;
          }
        }
      }
      i++;
      continue;
    }

    i++;
  }
}

function findProtectedMentionSpans(text: string): Array<{ start: number; end: number }> {
  const lines: Array<{ start: number; end: number; body: string }> = [];
  for (let start = 0; start < text.length; ) {
    let i = start;
    while (i < text.length && text[i] !== "\n" && text[i] !== "\r") i++;
    const body = text.slice(start, i);
    let end = i;
    if (i < text.length) {
      end = i + 1;
      if (text[i] === "\r" && end < text.length && text[end] === "\n") end++;
    }
    lines.push({ start, end, body });
    start = end;
  }

  const spans: Array<{ start: number; end: number }> = [];
  let chunkStart = 0;
  for (let i = 0; i < lines.length; ) {
    const fence = parseMentionFenceOpen(lines[i].body);
    if (fence) {
      let j = i + 1;
      while (j < lines.length && !isMentionFenceClose(lines[j].body, fence.ch, fence.len)) j++;
      if (j < lines.length) {
        scanNonFencedMentionSpans(text, chunkStart, lines[i].start, spans);
        spans.push({ start: lines[i].start, end: lines[j].end });
        chunkStart = lines[j].end;
        i = j + 1;
        continue;
      }
    }
    i++;
  }
  scanNonFencedMentionSpans(text, chunkStart, text.length, spans);
  return spans;
}

/**
 * Counts prose occurrences of `@<name>` in `text`, aligned with server
 * `findProseMentionHits`: skips fenced code, inline code, Markdown HTTP(S)
 * links, bare HTTP(S) URLs, and `<at>` tags, enforces unified leading and
 * trailing mention boundaries, and matches longer names first in a single pass.
 */
export function countProseMentionNames(text: string, names: readonly string[]): Map<string, number> {
  const counts = new Map<string, number>();
  if (!text || !names.length || !text.includes("@")) return counts;
  const sorted = [...new Set(names.filter(Boolean))].sort((a, b) => b.length - a.length);
  if (!sorted.length) return counts;

  const scanGap = (segStart: number, segEnd: number) => {
    if (segEnd <= segStart) return;
    const seg = text.slice(segStart, segEnd);
    if (!seg.includes("@")) return;
    for (let i = 0; i < seg.length; ) {
      if (seg[i] === "@" && isMentionLeadingBoundary(text, segStart + i)) {
        let matched = false;
        for (const name of sorted) {
          if (seg.startsWith(name, i + 1) && isMentionTrailingBoundary(text, segStart + i + 1 + name.length)) {
            counts.set(name, (counts.get(name) ?? 0) + 1);
            i += 1 + name.length;
            matched = true;
            break;
          }
        }
        if (matched) continue;
      }
      i++;
    }
  };

  const spans = findProtectedMentionSpans(text);
  let pos = 0;
  for (const sp of spans) {
    scanGap(pos, sp.start);
    pos = sp.end;
  }
  scanGap(pos, text.length);
  return counts;
}

/**
 * The `@name` being typed just before the caret. Chinese runs straight up to an @ (no space before it in Chinese text), so anything
 * at a valid leading mention boundary may stand before it; the name runs to the caret without spaces.
 */
export function personAt(text: string, caret: number): PersonToken | null {
  const before = text.slice(0, caret);
  const m = /@([^\s@]{0,24})$/.exec(before);
  if (!m) return null;
  const start = before.length - m[1].length - 1;
  if (!isMentionLeadingBoundary(before, start)) return null;
  return { start, end: caret, query: m[1] };
}

/** The draft with the token replaced by `@name ` and where the caret goes (no second space when one follows). */
export function insertPerson(text: string, token: PersonToken, p: Pick<LarkPerson, "name">): { text: string; caret: number } {
  const before = text.slice(0, token.start);
  const after = text.slice(token.end);
  const ins = `@${p.name}${after.startsWith(" ") ? "" : " "}`;
  return { text: before + ins + after, caret: before.length + ins.length + (after.startsWith(" ") ? 1 : 0) };
}

/**
 * The people a message @s: of those picked, the ones whose `@name` the text still holds at valid prose boundaries,
 * each `@name` standing for one (LarkMentions.mentions). Longer names are counted first, so a two-character name is
 * not also matched as its one-character prefix.
 */
export function mentionsIn(text: string, picked: LarkPerson[]): LarkPerson[] {
  const seen = new Set<string>();
  const unique = picked.filter((p) => !seen.has(p.user_id) && Boolean(seen.add(p.user_id)));
  const left = countProseMentionNames(text, unique.map((p) => p.name));
  return unique.filter((p) => {
    const n = left.get(p.name) ?? 0;
    if (n <= 0) return false;
    left.set(p.name, n - 1);
    return true;
  });
}
