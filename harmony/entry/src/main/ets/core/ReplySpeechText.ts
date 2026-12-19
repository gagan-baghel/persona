/**
 * Pure-TS Markdown-to-speech sanitizer & multi-locale chunker for on-device Read Aloud (`@kit.SpeechKit` / `@kit.CoreSpeechKit`).
 */

export type SpeechLocaleCode = 'zh-CN' | 'en-US' | 'ja-JP';

export interface SpeechChunk {
  id: string;
  text: string;
  locale: SpeechLocaleCode;
}

const DEFAULT_CHUNK_MAX_CHARS: number = 480;
const DEFAULT_BODY_MAX_CHARS: number = 8000;

function stripMarkdownTableLine(line: string): string {
  const trimmed = line.trim();
  if (!trimmed.startsWith('|') && !trimmed.includes('|')) return line;
  if (/^\|?(\s*:?-{2,}:?\s*\|)+\s*:?-{0,}:?\s*\|?$/.test(trimmed)) {
    return '';
  }
  const cells = trimmed
    .replace(/^\|/, '')
    .replace(/\|$/, '')
    .split('|')
    .map((cell: string): string => cell.trim())
    .filter((cell: string): boolean => cell.length > 0);
  return cells.join(', ');
}

/**
 * Strips fenced code blocks, Markdown formatting, URLs, and table separators into clean speakable prose.
 */
export function sanitizeMarkdownForSpeech(markdown: string): string {
  if (!markdown || typeof markdown !== 'string') return '';
  let text = markdown.replace(/\r\n?/g, '\n');

  // Remove fenced code blocks (```...``` or ~~~...~~~) so raw syntax is not spelled aloud.
  text = text.replace(/```[\s\S]*?```/g, '\n');
  text = text.replace(/~~~[\s\S]*?~~~/g, '\n');
  // Handle unclosed trailing fence cleanly.
  text = text.replace(/(^|\n)```[\s\S]*$/g, '\n');
  text = text.replace(/(^|\n)~~~[\s\S]*$/g, '\n');

  // Remove HTML tags/comments.
  text = text.replace(/<!--[\s\S]*?-->/g, '');
  text = text.replace(/<\/?[a-zA-Z][^>]*>/g, '');

  // Convert Markdown images ![alt](url) -> alt, links [label](url) -> label.
  text = text.replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1');
  text = text.replace(/\[([^\]]+)\]\([^)]*\)/g, '$1');

  // Remove bare http(s) URLs so they are not spelled letter-by-letter.
  text = text.replace(/https?:\/\/[^\s)>\]]+/gi, '');

  const rawLines = text.split('\n');
  const outLines: string[] = [];
  for (let i = 0; i < rawLines.length; i++) {
    let line = rawLines[i];
    if (/^\s*([-*_])(\s*\1){2,}\s*$/.test(line)) {
      continue;
    }
    line = stripMarkdownTableLine(line);
    if (!line.trim()) {
      outLines.push('');
      continue;
    }
    // Strip heading markers, blockquote markers, and list bullets/numbers.
    line = line.replace(/^\s{0,3}#{1,6}\s+/, '');
    line = line.replace(/^\s*(?:>\s*)+/, '');
    line = line.replace(/^\s*(?:[-*+]\s+|\d{1,3}[.)]\s+)/, '');

    // Strip inline code backticks and emphasis markers while keeping inner text.
    line = line.replace(/`([^`]*)`/g, '$1');
    line = line.replace(/\*\*([^*]+)\*\*/g, '$1');
    line = line.replace(/__([^_]+)__/g, '$1');
    line = line.replace(/~~([^~]+)~~/g, '$1');
    line = line.replace(/(^|[\s(])\*([^*\n]+)\*(?=[\s).,!?;:]|$)/g, '$1$2');
    line = line.replace(/(^|[\s(])_([^_\n]+)_(?=[\s).,!?;:]|$)/g, '$1$2');

    const cleaned = line.replace(/[ \t]+/g, ' ').trim();
    if (cleaned) {
      outLines.push(cleaned);
    }
  }

  return outLines
    .join('\n')
    .replace(/\n{3,}/g, '\n\n')
    .trim();
}

export function detectSpeechLocale(text: string): SpeechLocaleCode {
  if (/[\u3040-\u30ff]/.test(text)) return 'ja-JP';
  if (/[\u4e00-\u9fff]/.test(text)) return 'zh-CN';
  return 'en-US';
}

function splitLongSentence(sentence: string, maxChars: number): string[] {
  const parts: string[] = [];
  let remaining = sentence.trim();
  while (remaining.length > maxChars) {
    const window = remaining.slice(0, maxChars);
    let cut = -1;
    for (let i = window.length - 1; i >= Math.floor(maxChars * 0.4); i--) {
      const ch = window.charAt(i);
      if (ch === ' ' || ch === ',' || ch === '，' || ch === '、' || ch === ';' || ch === '；') {
        cut = i + 1;
        break;
      }
    }
    if (cut <= 0) {
      cut = maxChars;
      // Avoid splitting a surrogate pair.
      const code = remaining.charCodeAt(cut - 1);
      if (code >= 0xd800 && code <= 0xdbff && cut > 1) {
        cut--;
      }
    }
    const piece = remaining.slice(0, cut).trim();
    if (piece) parts.push(piece);
    remaining = remaining.slice(cut).trim();
  }
  if (remaining) parts.push(remaining);
  return parts;
}

export function normalizeSpeechLocale(preferred: string | undefined, fallbackText: string = ''): SpeechLocaleCode {
  if (preferred) {
    const family = preferred.trim().toLowerCase().split(/[-_]/)[0];
    if (family === 'zh') return 'zh-CN';
    if (family === 'ja') return 'ja-JP';
    if (family === 'en') return 'en-US';
  }
  return detectSpeechLocale(fallbackText);
}

/**
 * Splits Markdown into bounded, locale-tagged speakable chunks along paragraph and sentence boundaries.
 */
export function splitSpeechChunks(
  markdown: string,
  maxChars: number = DEFAULT_CHUNK_MAX_CHARS,
  preferredLocale?: string
): SpeechChunk[] {
  const clean = sanitizeMarkdownForSpeech(markdown);
  if (!clean) return [];
  const limit = Math.max(40, Math.floor(maxChars));
  const paragraphs = clean.split(/\n+/).map((p: string): string => p.trim()).filter((p: string): boolean => p.length > 0);
  const sentences: string[] = [];

  for (let i = 0; i < paragraphs.length; i++) {
    const para = paragraphs[i];
    const segmented = para.match(/[^。！？.!?]+[。！？.!?]*["”’)\]]*/g) || [para];
    for (let j = 0; j < segmented.length; j++) {
      const s = segmented[j].trim();
      if (!s) continue;
      if (s.length > limit) {
        const split = splitLongSentence(s, limit);
        for (let k = 0; k < split.length; k++) sentences.push(split[k]);
      } else {
        sentences.push(s);
      }
    }
  }

  const chunks: SpeechChunk[] = [];
  let current = '';
  for (let i = 0; i < sentences.length; i++) {
    const next = sentences[i];
    if (!current) {
      current = next;
    } else if (current.length + 1 + next.length <= limit) {
      current = current + ' ' + next;
    } else {
      chunks.push({
        id: 'chunk-' + String(chunks.length),
        text: current,
        locale: preferredLocale ? normalizeSpeechLocale(preferredLocale, current) : detectSpeechLocale(current)
      });
      current = next;
    }
  }
  if (current) {
    chunks.push({
      id: 'chunk-' + String(chunks.length),
      text: current,
      locale: preferredLocale ? normalizeSpeechLocale(preferredLocale, current) : detectSpeechLocale(current)
    });
  }
  return chunks;
}

export function buildReadAloudBody(markdown: string, maxTotalChars: number = DEFAULT_BODY_MAX_CHARS): string {
  const clean = sanitizeMarkdownForSpeech(markdown);
  if (!clean) return '';
  if (clean.length <= maxTotalChars) return clean;
  let cut = maxTotalChars;
  const code = clean.charCodeAt(cut - 1);
  if (code >= 0xd800 && code <= 0xdbff && cut > 1) cut--;
  return clean.slice(0, cut).trimEnd();
}
