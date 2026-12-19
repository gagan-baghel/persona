import { chatCodeRuns } from './ChatCode.ts';
import type { MarkdownBlock, MarkdownInline } from './Markdown.ts';

// The source stays in the review. Retain only boundaries, never a document-wide syntax tree.
export const REVIEW_PAGE_CHARS: number = 8192;
export const REVIEW_PAGE_LINES: number = 48;
const RENDER_ITEMS: number = 256;

export interface ReviewMarkdownRange {
  start: number;
  end: number;
  rich: boolean;
  header: string; // A repeated table heading is presentation only; start..end is always original source.
}

function addRange(out: ReviewMarkdownRange[], start: number, end: number, rich: boolean, header: string = ''): void {
  out.push({ start, end, rich, header });
}

function literalPages(source: string, start: number, end: number, out: ReviewMarkdownRange[]): void {
  while (start < end) {
    let cut = Math.min(start + REVIEW_PAGE_CHARS, end);
    if (cut < end) {
      const left = source.charCodeAt(cut - 1), right = source.charCodeAt(cut);
      if ((left >= 0xd800 && left <= 0xdbff && right >= 0xdc00 && right <= 0xdfff) || (left === 13 && right === 10)) cut--;
    }
    const chunk = source.slice(start, cut), breaks = /\r\n?|\n/g;
    let count = 0, lastBreak = 0;
    while (count < REVIEW_PAGE_LINES && breaks.exec(chunk)) { count++; lastBreak = breaks.lastIndex; }
    if (count === REVIEW_PAGE_LINES || (cut < end && lastBreak > 0)) cut = start + lastBreak;
    addRange(out, start, cut, false);
    start = cut;
  }
}

// Simple tall tables can keep their native table and repeat its header. Anything ambiguous (a huge
// cell, uneven/escaped pipes, additional prose, etc.) keeps the exact source rather than losing cells.
function tablePages(source: string, start: number, end: number, out: ReviewMarkdownRange[]): boolean {
  if (source[start] !== '|') return false;
  const first = /^(\|[^\r\n]*\|)[ \t]*(?:\r\n?|\n)(\|[:| \t-]+\|)[ \t]*(?:\r\n?|\n)/.exec(source.slice(start, Math.min(end, start + 512)));
  if (!first || /[`\\]/.test(first[1])) return false;
  const head = first[0], columns = first[1].slice(1, -1).split('|').length;
  const alignments = first[2].slice(1, -1).split('|');
  if (columns > 12 || alignments.length !== columns || !alignments.every((a: string) => /^:?-+:?$/.test(a.trim()))) return false;
  const maxRows = Math.min(REVIEW_PAGE_LINES - 2, Math.floor(48 / columns) - 1);
  const before = out.length, breaks = /\r\n?|\n/g;
  let pageStart = start, header = '', rows = 0, pos = start + head.length, trailingBlank = false;
  breaks.lastIndex = pos;
  while (pos < end) {
    const eol = breaks.exec(source), lineEnd = eol ? eol.index : end, next = eol ? breaks.lastIndex : end;
    if (lineEnd - pos > REVIEW_PAGE_CHARS - head.length - 2) { out.length = before; return false; }
    const line = source.slice(pos, lineEnd).trim();
    if (!line) trailingBlank = true;
    else if (trailingBlank || !line.startsWith('|') || !line.endsWith('|') || /[`\\]/.test(line) ||
      line.slice(1, -1).split('|').length !== columns) { out.length = before; return false; }
    if (rows >= maxRows || next - pageStart + header.length > REVIEW_PAGE_CHARS) {
      addRange(out, pageStart, pos, true, header);
      pageStart = pos; header = head; rows = 0;
    }
    rows++; pos = next;
  }
  addRange(out, pageStart, end, true, header);
  return true;
}

/** One linear boundary scan per changed source. Rich pages begin at complete, independent Markdown
 * blocks. A block too big to parse as a unit is paged as selectable literal text, including its
 * markers. A fragment halfway through a code fence or inline link is never parsed as a new document. */
export function indexReviewMarkdown(source: string): ReviewMarkdownRange[] {
  const out: ReviewMarkdownRange[] = [], breaks = /\r\n?|\n/g;
  let block = 0, lines = 0, lastRichLines = 0, blank = false, fence = '', mathEnd = '', listIndent = 0;
  const finish = (end: number): void => {
    if (end === block) return;
    if (end - block <= REVIEW_PAGE_CHARS && lines <= REVIEW_PAGE_LINES) {
      const last = out[out.length - 1];
      if (lastRichLines && last && end - last.start <= REVIEW_PAGE_CHARS && lastRichLines + lines <= REVIEW_PAGE_LINES) {
        last.end = end; lastRichLines += lines;
      } else {
        addRange(out, block, end, true); lastRichLines = lines;
      }
    } else {
      if (!tablePages(source, block, end, out)) literalPages(source, block, end, out);
      lastRichLines = 0;
    }
    block = end; lines = 0;
  };
  let pos = 0;
  while (pos < source.length) {
    const eol = breaks.exec(source), next = eol ? breaks.lastIndex : source.length;
    const line = source.slice(pos, eol ? eol.index : next), empty = !line.trim();
    // Keep an outer list item and all of its indented continuations together. In particular a
    // nested closing fence must never be misread as the opening of a later top-level code block.
    if (listIndent && (empty || /^ *\t/.test(line) || line.search(/[^ ]/) >= listIndent)) {
      lines++; pos = next; continue;
    }
    if (listIndent) { finish(pos); listIndent = 0; blank = false; }
    const marker = /^ {0,3}(`{3,}|~{3,})/.exec(line);
    if (fence || mathEnd) {
      if (fence && marker && marker[1][0] === fence[0] && marker[1].length >= fence.length && !line.slice(marker[0].length).trim()) {
        fence = '';
      } else if (mathEnd && line.trim() === mathEnd) mathEnd = '';
      lines++;
      if (!fence && !mathEnd) finish(next);
      blank = false;
    } else {
      const list = /^ {0,3}(?:[-+*]|[0-9]{1,9}[.)])(?:[ \t]+|$)/.exec(line);
      if (!empty && ((blank && !/^[ \t>]/.test(line)) || list || /^#{1,6}(?:[ \t]|$)/.test(line))) finish(pos);
      if (list) listIndent = Math.max(1, list[0].length);
      else if (marker && (marker[1][0] === '~' || !line.slice(marker[0].length).includes('`'))) {
        if (line[0] === marker[1][0]) finish(pos);
        fence = marker[1];
      } else if (line === '$$' || line === '\\[') { finish(pos); mathEnd = line === '$$' ? '$$' : '\\]'; }
      lines++; blank = empty;
    }
    pos = next;
  }
  finish(source.length);
  if (!out.length) addRange(out, 0, 0, true);
  return out;
}

/** Limit the input *before* Markdown parsing, especially a wide header followed by many short rows
 * (the parser pads each row to the full header width), and pathological runs of inline delimiters. */
export function reviewParseFits(text: string): boolean {
  if (text.length > REVIEW_PAGE_CHARS) return false;
  const lines = text.split(/\r\n?|\n/);
  if (lines.length > REVIEW_PAGE_LINES + 1) return false;
  let delimiters = 0;
  for (const line of lines) {
    if (line.split('|').length > 33) return false;
    delimiters += (line.match(/[[\]`*_<>$~\\]/g) || []).length;
    if (delimiters > RENDER_ITEMS) return false;
  }
  return true;
}

/** The native renderer also iterates inlines, nested list items, padded cells and syntax runs.
 * Count the selected cached projection, not just top-level paragraphs or source characters. */
export function reviewTreeFits(blocks: MarkdownBlock[]): boolean {
  let left = RENDER_ITEMS;
  const inlinesFit = (nodes: MarkdownInline[]): boolean => {
    for (const node of nodes) if (--left < 0 || !inlinesFit(node.children)) return false;
    return true;
  };
  const blocksFit = (items: MarkdownBlock[]): boolean => {
    for (const block of items) {
      left -= 2;
      if (block.kind === 'code') left -= 16 + chatCodeRuns(block.text.replace(/[\r\n]+$/, ''), block.language).length;
      if (left < 0 || !inlinesFit(block.inlines) || !blocksFit(block.children) || !blocksFit(block.items)) return false;
      for (const row of block.rows) {
        left -= 2 + 2 * row.cells.length;
        if (left < 0) return false;
        for (const cell of row.cells) if (!inlinesFit(cell)) return false;
      }
    }
    return true;
  };
  return blocksFit(blocks);
}
